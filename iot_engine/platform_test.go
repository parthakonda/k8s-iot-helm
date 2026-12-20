package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"iot_engine/api"
	"iot_engine/platform"
)

// These tests run a multi-tenant agent whose devices are simulators
// declared in the tenants' own manifests.

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func keyHash(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])
}

// tenantFiles is one tenant: a simulated counter whose serial number is
// the tenant's own, a route to read it, and a job that polls it.
func tenantFiles(name, key, serial string) map[string]string {
	access := "  apiKeys:\n    - {name: test, sha256: " + keyHash(key) + "}\n"
	if key == "" {
		access = "  public: true\n"
	}
	prefix := name + "/"
	return map[string]string{
		prefix + "tenant.yaml":    "apiVersion: iot.phz/v1\nkind: Tenant\nmetadata: {name: " + name + "}\nspec:\n  displayName: " + strings.ToUpper(name) + "\n" + access,
		prefix + "secrets/s.yaml": "apiVersion: v1\nkind: Secret\nmetadata: {name: vault}\nstringData: {token: secret-of-" + name + "}\n",
		prefix + "simulators/counter.yaml": `
apiVersion: iot.phz/v1
kind: Simulator
metadata: {name: counter-sim}
spec:
  protocol: modbus
  config:
    inputRegisters:
      - {address: 204, registers: 7, string: "` + serial + `"}
`,
		prefix + "devices/counter.yaml": `
apiVersion: iot.phz/v1
kind: Device
metadata: {name: counter-01, labels: {model: counter}}
spec:
  protocol: modbus
  address: {{ (index .Simulator "counter-sim").address | quote }}
  options: {timeout: 1s}
`,
		prefix + "workloads/serial.yaml": `
apiVersion: modbus.iot.phz/v1
kind: ReadInputRegister
metadata: {name: serial, labels: {action: serial}}
spec:
  start: 204
  quantity: 7
`,
		prefix + "workloads/whoami.yaml": `
apiVersion: iot.phz/v1
kind: Action
metadata: {name: whoami, labels: {action: whoami}}
spec:
  return:
    secrets: {{ keys .Secret | toJson }}
    token: {{ .Secret.vault.token | toJson }}
`,
		prefix + "services/api.json": `{"paths": {
  "/serial": {"get": {"spec": {"selector": {"matchLabels": {"action": "serial"}}}}},
  "/whoami": {"get": {"spec": {"selector": {"matchLabels": {"action": "whoami"}}}}}}}`,
	}
}

type fleet struct {
	t       *testing.T
	root    string
	agent   *platform.Platform
	handler http.Handler
}

const adminToken = "test-admin-token"

func newFleet(t *testing.T, files map[string]string, pluginsDir string) *fleet {
	t.Helper()
	gin.SetMode(gin.TestMode)
	root := t.TempDir()
	writeTree(t, root, files)
	agent, err := platform.New(platform.Options{
		Schemas: folder("", "spec/schemas"), Bindings: folder("", "spec/protocols"),
		TenantsDir: root, PluginsDir: pluginsDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Close)
	agent.Start()
	return &fleet{t: t, root: root, agent: agent, handler: api.NewRouter(agent, adminToken)}
}

// singleAgent runs a single-tenant agent over one manifest folder.
func singleAgent(t *testing.T, root string) (*platform.Platform, http.Handler) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	agent, err := platform.New(platform.Options{
		Schemas: folder("", "spec/schemas"), Bindings: folder("", "spec/protocols"), Single: singleDirs(root),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(agent.Close)
	return agent, api.NewRouter(agent, adminToken)
}

func (f *fleet) do(method, path, key string) (int, map[string]interface{}, string) {
	f.t.Helper()
	request := httptest.NewRequest(method, path, nil)
	if key != "" {
		request.Header.Set("Authorization", "Bearer "+key)
	}
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	var body map[string]interface{}
	json.Unmarshal(recorder.Body.Bytes(), &body)
	return recorder.Code, body, recorder.Body.String()
}

func twoTenants() map[string]string {
	files := tenantFiles("acme", "acme-key", "ACME-001")
	for name, content := range tenantFiles("globex", "globex-key", "GLOBEX-9") {
		files[name] = content
	}
	return files
}

func TestTenantsAreIsolated(t *testing.T) {
	f := newFleet(t, twoTenants(), "")

	// The same route in two tenants reaches two different devices.
	if code, body, raw := f.do("GET", "/t/acme/serial", "acme-key"); code != 200 || body["output"] != "ACME-001" {
		t.Errorf("acme: %d %s", code, raw)
	}
	if code, body, raw := f.do("GET", "/t/globex/serial", "globex-key"); code != 200 || body["output"] != "GLOBEX-9" {
		t.Errorf("globex: %d %s", code, raw)
	}
	// "X-API-Key" works as well as "Authorization: Bearer".
	request := httptest.NewRequest("GET", "/t/acme/serial", nil)
	request.Header.Set("X-API-Key", "acme-key")
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, request)
	if recorder.Code != 200 {
		t.Errorf("X-API-Key: %d", recorder.Code)
	}

	// A key opens only its own tenant; an unknown tenant looks the same as
	// a wrong key.
	for _, attempt := range []struct{ path, key string }{
		{"/t/acme/serial", ""}, {"/t/acme/serial", "globex-key"}, {"/t/acme/serial", "nonsense"},
		{"/t/nobody/serial", "acme-key"}, {"/t/acme/-/status", "globex-key"},
	} {
		code, _, raw := f.do("GET", attempt.path, attempt.key)
		if code != http.StatusUnauthorized || strings.Contains(raw, "ACME") {
			t.Errorf("%s with key %q: %d %s", attempt.path, attempt.key, code, raw)
		}
	}
	// Routes do not exist outside /t/<tenant>/.
	if code, _, _ := f.do("GET", "/serial", "acme-key"); code != http.StatusNotFound {
		t.Errorf("/serial outside a tenant: %d", code)
	}

	// Each tenant sees its own secrets and nobody else's.
	_, body, raw := f.do("GET", "/t/acme/whoami", "acme-key")
	output, _ := body["output"].(map[string]interface{})
	if output["token"] != "secret-of-acme" || strings.Contains(raw, "globex") {
		t.Errorf("acme whoami: %s", raw)
	}

	// The operator's token opens every tenant.
	if code, body, _ := f.do("GET", "/t/globex/serial", adminToken); code != 200 || body["output"] != "GLOBEX-9" {
		t.Errorf("admin on a tenant route: %d", code)
	}
}

func TestTenantsCannotReadTheHostEnvironment(t *testing.T) {
	t.Setenv("HOST_ONLY_SETTING", "leaked")
	files := tenantFiles("acme", "acme-key", "ACME-001")
	files["acme/workloads/whoami.yaml"] = strings.Replace(files["acme/workloads/whoami.yaml"], "{{ keys .Secret | toJson }}", `{{ env "HOST_ONLY_SETTING" | toJson }}`, 1)
	root := t.TempDir()
	writeTree(t, root, files)
	agent, err := platform.New(platform.Options{Schemas: folder("", "spec/schemas"), Bindings: folder("", "spec/protocols"), TenantsDir: root})
	if err == nil {
		agent.Close()
		t.Fatal("a tenant manifest that reads the environment should not load")
	}
	if !strings.Contains(err.Error(), `function "env" not defined`) {
		t.Errorf("error: %v", err)
	}
}

func TestTenantProtocolsCanBeLimited(t *testing.T) {
	files := tenantFiles("acme", "acme-key", "ACME-001")
	files["acme/tenant.yaml"] += "  allowedProtocols: [telnet]\n"
	root := t.TempDir()
	writeTree(t, root, files)
	agent, err := platform.New(platform.Options{Schemas: folder("", "spec/schemas"), Bindings: folder("", "spec/protocols"), TenantsDir: root})
	if err == nil {
		agent.Close()
		t.Fatal("a modbus device should be refused for a tenant limited to telnet")
	}
	if !strings.Contains(err.Error(), `no driver for protocol "modbus" (available: telnet)`) {
		t.Errorf("error: %v", err)
	}
}

func TestMonitoringAndSimulatorControl(t *testing.T) {
	files := twoTenants()
	for name, content := range tenantFiles("open", "", "OPEN-7") {
		files[name] = content
	}
	files["acme/jobs/poll.yaml"] = "apiVersion: iot.phz/v1\nkind: Job\nmetadata: {name: poll}\nspec:\n  trigger: {every: 20ms}\n  pipeline: [{selector: {matchLabels: {action: serial}}}]\n"
	f := newFleet(t, files, "")

	// A public tenant needs no key.
	if code, body, _ := f.do("GET", "/t/open/serial", ""); code != 200 || body["output"] != "OPEN-7" {
		t.Errorf("public tenant: %d %v", code, body)
	}
	if code, body, _ := f.do("GET", "/-/healthz", ""); code != 200 || body["status"] != "ok" {
		t.Errorf("healthz: %d %v", code, body)
	}

	// Operator endpoints need the admin token; a tenant key is not enough.
	for _, path := range []string{"/-/status", "/-/metrics"} {
		for _, key := range []string{"", "acme-key"} {
			if code, _, _ := f.do("GET", path, key); code != http.StatusUnauthorized {
				t.Errorf("%s with key %q: %d", path, key, code)
			}
		}
	}
	f.do("GET", "/t/acme/serial", "acme-key")
	f.do("GET", "/t/acme/nothing-here", "acme-key")
	code, status, raw := f.do("GET", "/-/status", adminToken)
	if code != 200 || len(status["tenants"].([]interface{})) != 3 || status["multiTenant"] != true {
		t.Fatalf("status: %d %s", code, raw)
	}
	if strings.Contains(raw, "secret-of-") || strings.Contains(raw, keyHash("acme-key")) {
		t.Error("the status must not contain secrets or key hashes")
	}

	// A tenant sees its own status, and only its own.
	code, own, raw := f.do("GET", "/t/acme/-/status", "acme-key")
	if code != 200 || own["name"] != "acme" || strings.Contains(raw, "GLOBEX") {
		t.Errorf("tenant status: %d %s", code, raw)
	}
	device := own["devices"].([]interface{})[0].(map[string]interface{})
	if device["state"] != "up" || device["calls"].(float64) < 1 {
		t.Errorf("device status: %v", device)
	}

	_, _, metrics := f.do("GET", "/-/metrics", adminToken)
	for _, want := range []string{
		`iot_device_up{tenant="acme",device="counter-01",protocol="modbus"} 1`,
		`iot_http_requests_total{tenant="acme",status="200"}`,
		`iot_http_requests_total{tenant="acme",status="404"} 1`,
		`iot_simulator_running{tenant="globex",simulator="counter-sim",protocol="modbus"} 1`,
		`iot_job_runs_total{tenant="acme",job="poll"}`,
		`iot_tenant_healthy{tenant="open"} 1`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("metrics lack %s", want)
		}
	}

	// Switching a simulator off shows up as a device that is down.
	if code, body, _ := f.do("POST", "/t/acme/-/simulators/counter-sim/stop", "acme-key"); code != 200 || body["running"] != false {
		t.Errorf("stop simulator: %d %v", code, body)
	}
	if code, _, _ := f.do("POST", "/t/acme/-/simulators/counter-sim/stop", "globex-key"); code != http.StatusUnauthorized {
		t.Errorf("another tenant's simulator: %d", code)
	}
	if code, _, raw := f.do("GET", "/t/acme/serial", "acme-key"); code != http.StatusBadGateway {
		t.Errorf("simulator off: %d %s", code, raw)
	}
	_, _, metrics = f.do("GET", "/-/metrics", adminToken)
	if !strings.Contains(metrics, `iot_device_up{tenant="acme",device="counter-01",protocol="modbus"} 0`) {
		t.Error("metrics should show the device down")
	}
	if code, body, _ := f.do("POST", "/-/tenants/acme/simulators/counter-sim/start", adminToken); code != 200 || body["running"] != true {
		t.Errorf("start simulator: %d %v", code, body)
	}
	if code, _, raw := f.do("GET", "/t/acme/serial", "acme-key"); code != 200 {
		t.Errorf("simulator back on: %d %s", code, raw)
	}

	// The dashboard is served with a policy that lets it load only itself.
	recorder := httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/-/ui/", nil))
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), "<title>IoT agent</title>") ||
		!strings.Contains(recorder.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Errorf("dashboard: %d, policy %q", recorder.Code, recorder.Header().Get("Content-Security-Policy"))
	}
	recorder = httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/-/ui/app.js", nil))
	if recorder.Code != 200 || strings.Contains(recorder.Body.String(), "innerHTML") {
		t.Errorf("dashboard script: %d", recorder.Code)
	}
	// The page hides its sign-in form with the "hidden" attribute, which
	// only works if the style sheet lets that attribute win.
	recorder = httptest.NewRecorder()
	f.handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/-/ui/app.css", nil))
	if recorder.Code != 200 || !strings.Contains(recorder.Body.String(), "[hidden] { display: none !important; }") {
		t.Errorf("dashboard style sheet: %d", recorder.Code)
	}
}

func TestReload(t *testing.T) {
	f := newFleet(t, twoTenants(), "")
	path := filepath.Join(f.root, "acme", "simulators", "counter.yaml")
	original, _ := os.ReadFile(path)

	// Change what the simulated device holds, then reload.
	os.WriteFile(path, []byte(strings.Replace(string(original), "ACME-001", "ACME-002", 1)), 0o644)
	if code, _, _ := f.do("POST", "/-/tenants/acme/reload", "acme-key"); code != http.StatusUnauthorized {
		t.Errorf("reload with a tenant key: %d", code)
	}
	if code, _, raw := f.do("POST", "/-/tenants/acme/reload", adminToken); code != 200 {
		t.Fatalf("reload: %d %s", code, raw)
	}
	if _, body, raw := f.do("GET", "/t/acme/serial", "acme-key"); body["output"] != "ACME-002" {
		t.Errorf("after reload: %s", raw)
	}

	// A broken manifest is refused and the tenant keeps running as it was.
	os.WriteFile(filepath.Join(f.root, "acme", "workloads", "serial.yaml"), []byte("apiVersion: modbus.iot.phz/v1\nkind: Nonsense\nmetadata: {name: serial}\nspec: {}\n"), 0o644)
	code, body, raw := f.do("POST", "/-/tenants/acme/reload", adminToken)
	if code != http.StatusUnprocessableEntity || !strings.Contains(raw, "Nonsense") {
		t.Errorf("reload of a broken tenant: %d %s", code, raw)
	}
	_ = body
	if code, body, raw := f.do("GET", "/t/acme/serial", "acme-key"); code != 200 || body["output"] != "ACME-002" {
		t.Errorf("after a refused reload: %d %s", code, raw)
	}
	_, status, _ := f.do("GET", "/t/acme/-/status", "acme-key")
	if status["healthy"] != true || !strings.Contains(status["reloadError"].(string), "Nonsense") {
		t.Errorf("status after a refused reload: %v", status)
	}
	// The other tenant never noticed.
	if code, body, _ := f.do("GET", "/t/globex/serial", "globex-key"); code != 200 || body["output"] != "GLOBEX-9" {
		t.Errorf("globex: %d %v", code, body)
	}
}

// A driver installed as a plugin is available to tenants like a built-in one.
func TestPluginDriverInATenant(t *testing.T) {
	plugins := t.TempDir()
	dir := filepath.Join(plugins, "echo-driver")
	os.MkdirAll(dir, 0o755)
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "echo-driver"), "./pistons/testdata/echoplugin")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the test plugin: %v\n%s", err, output)
	}
	os.WriteFile(filepath.Join(dir, "package.yaml"), []byte("apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: echo-driver}\nspec:\n  type: driver\n  version: 1.2.3\n  command: [\"./echo-driver\"]\n"), 0o644)

	files := tenantFiles("acme", "acme-key", "ACME-001")
	files["acme/devices/parrot.yaml"] = "apiVersion: iot.phz/v1\nkind: Device\nmetadata: {name: parrot}\nspec:\n  protocol: echo\n  address: none\n  options: {prefix: \"> \"}\n"
	files["acme/workloads/say.yaml"] = "apiVersion: echo.iot.phz/v1\nkind: Say\nmetadata: {name: say, labels: {action: say}}\ninputs:\n  params:\n    text: {type: string, required: true}\nspec:\n  text: {{ .Params.text | toJson }}\n"
	files["acme/workloads/bad.yaml"] = "apiVersion: echo.iot.phz/v1\nkind: Say\nmetadata: {name: bad, labels: {action: bad}}\nspec:\n  txt: oops\n"
	files["acme/services/api.json"] = `{"paths": {
  "/say": {"get": {"spec": {"selector": {"matchLabels": {"action": "say"}}}}},
  "/bad": {"get": {"spec": {"selector": {"matchLabels": {"action": "bad"}}}}}}}`
	f := newFleet(t, files, plugins)

	if code, body, raw := f.do("GET", "/t/acme/say?text=hello", "acme-key"); code != 200 || body["output"] != "> hello" {
		t.Errorf("plugin route: %d %s", code, raw)
	}
	// The schema the plugin supplied is enforced by the agent.
	if code, _, raw := f.do("GET", "/t/acme/bad", "acme-key"); code != 500 || !strings.Contains(raw, "text is required") {
		t.Errorf("invalid spec for a plugin kind: %d %s", code, raw)
	}
	_, status, _ := f.do("GET", "/-/status", adminToken)
	plugin := status["plugins"].([]interface{})[0].(map[string]interface{})
	if plugin["name"] != "echo-driver" || plugin["version"] != "1.2.3" || plugin["protocol"] != "echo" || plugin["running"] != true {
		t.Errorf("plugin status: %v", plugin)
	}
}

// A driver package without its program (for example a source folder that
// was never built) is skipped; it must not stop the agent.
func TestUnbuiltPluginIsSkipped(t *testing.T) {
	plugins := t.TempDir()
	dir := filepath.Join(plugins, "ghost-driver")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "package.yaml"), []byte("apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: ghost-driver}\nspec:\n  type: driver\n  version: 1.0.0\n  command: [\"./ghost-driver\"]\n"), 0o644)
	f := newFleet(t, tenantFiles("acme", "acme-key", "ACME-001"), plugins)
	if code, body, raw := f.do("GET", "/t/acme/serial", "acme-key"); code != 200 || body["output"] != "ACME-001" {
		t.Errorf("the agent should run without the unbuilt plugin: %d %s", code, raw)
	}
	_, status, _ := f.do("GET", "/-/status", adminToken)
	if plugins := status["plugins"].([]interface{}); len(plugins) != 0 {
		t.Errorf("plugins: %v", plugins)
	}
}
