package main

import (
	"database/sql"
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

// The examples in ../examples are documentation that people copy from, so
// they are run here: every one must load, and the calls shown in their
// pages must give the answers shown.

func examplesDir(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat("../examples/README.md"); err != nil {
		t.Skip("the examples folder is not next to iot_engine")
	}
	return "../examples"
}

type exampleCall struct {
	method, path, key, body string
	status                  int
	want                    string // must appear in the answer
}

func runExample(t *testing.T, options platform.Options, calls []exampleCall) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	options.Schemas, options.Bindings = folder("", "spec/schemas"), folder("", "spec/protocols")
	agent, err := platform.New(options)
	if err != nil {
		t.Fatalf("the example does not load: %v", err)
	}
	defer agent.Close()
	handler := api.NewRouter(agent, adminToken)
	for _, call := range calls {
		request := httptest.NewRequest(call.method, call.path, strings.NewReader(call.body))
		if call.key != "" {
			request.Header.Set("Authorization", "Bearer "+call.key)
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != call.status || !strings.Contains(recorder.Body.String(), call.want) {
			t.Errorf("%s %s %s: got %d %s; want %d containing %s", call.method, call.path, call.body, recorder.Code, recorder.Body.String(), call.status, call.want)
		}
	}
}

func TestExamplesWithSimulators(t *testing.T) {
	root := examplesDir(t)
	single := func(name string) platform.Options {
		return platform.Options{Single: singleDirs(filepath.Join(root, name))}
	}
	t.Run("01-first-device", func(t *testing.T) {
		runExample(t, single("01-first-device"), []exampleCall{
			{"GET", "/thermostat/identify", "", "", 200, `"output":"THERMO-200 v1.4"`},
			{"GET", "/thermostat/temperature", "", "", 200, `"output":"21.5"`},
			{"POST", "/thermostat/setpoint", "", `{"celsius": 22.5}`, 200, `"output":"OK 22.5"`},
			{"POST", "/thermostat/setpoint", "", `{"celsius": 99}`, 400, "data.celsius: Must be less than or equal to 30"},
			{"POST", "/thermostat/setpoint", "", "", 400, "data: celsius is required"},
			{"GET", "/thermostat/nothing", "", "", 404, "no such route"},
		})
	})
	t.Run("02-modbus", func(t *testing.T) {
		runExample(t, single("02-modbus"), []exampleCall{
			{"GET", "/pump/status", "", "", 200, `{"flowLitresPerMinute":12.75,"name":"PUMP-A7","pressureBar":3.45,"running":false,"speedRpm":1500}`},
			{"GET", "/pump/registers?address=20&count=2&type=float32", "", "", 200, `"output":12.75`},
			{"GET", "/pump/registers?address=0&count=8&type=string", "", "", 200, `"output":"PUMP-A7"`},
			{"GET", "/pump/registers?address=20&count=3&type=float32", "", "", 422, "must be a multiple of 2 for type float32"},
			{"POST", "/pump/start", "", `{"rpm": 1800}`, 200, `"output":"started","steps":[{"name":"Set the speed","kind":"WriteRegister","output":1800},{"name":"Switch on","kind":"WriteCoil","output":true}]`},
			{"GET", "/pump/status", "", "", 200, `"running":true,"speedRpm":1800`},
			{"POST", "/pump/speed", "", `{"rpm": 5000}`, 400, "data.rpm: Must be less than or equal to 3000"},
			{"POST", "/pump/stop", "", "", 200, `"output":false`},
		})
	})
	t.Run("03-jobs", func(t *testing.T) {
		runExample(t, single("03-jobs"), []exampleCall{
			{"GET", "/tanks/tank-north/level", "", "", 200, `"output":73`},
			{"GET", "/tanks/tank-south/level", "", "", 200, `"output":41`},
			{"GET", "/tanks/tank-west/level", "", "", 404, `has no device named \"tank-west\"`},
			{"GET", "/-/status", adminToken, "", 200, `"name":"collect-levels","trigger":"every 5s"`},
			{"GET", "/-/status", adminToken, "", 200, `"name":"north-every-minute","trigger":"cron * * * * *"`},
		})
	})
	t.Run("04-tenants", func(t *testing.T) {
		runExample(t, platform.Options{TenantsDir: filepath.Join(root, "04-tenants", "tenants")}, []exampleCall{
			{"GET", "/t/acme/thermostat/identify", "acme-demo-key", "", 200, `"output":"ACME-THERMO-1"`},
			{"GET", "/t/globex/thermostat/identify", "globex-demo-key", "", 200, `"output":"GLOBEX-THERMO-9"`},
			{"GET", "/t/globex/thermostat/identify", "acme-demo-key", "", 401, "a valid API key for this tenant is required"},
			{"GET", "/t/acme/thermostat/identify", "", "", 401, "a valid API key for this tenant is required"},
			{"GET", "/t/acme/-/status", "acme-demo-key", "", 200, `"displayName":"Acme Labs"`},
			{"POST", "/-/tenants/acme/reload", adminToken, "", 200, `"healthy":true`},
		})
	})
	t.Run("05-http", func(t *testing.T) {
		runExample(t, single("05-http"), []exampleCall{
			{"GET", "/gateway/status", "", "", 200, `{"relays":[false,true],"state":"idle","uptimeSeconds":86400}`},
			{"GET", "/gateway/version", "", "", 200, `"output":"2.4.1"`},
			{"POST", "/gateway/relay", "", `{"on": true}`, 200, `{"accepted":true,"relay":1}`},
			{"POST", "/gateway/relay", "", `{"on": "yes"}`, 400, "data.on: Invalid type. Expected: boolean, given: string"},
			// The gateway's token must not show up anywhere.
			{"GET", "/-/status", adminToken, "", 200, `"name":"gateway-01"`},
		})
	})
	t.Run("06-scpi", func(t *testing.T) {
		runExample(t, single("06-scpi"), []exampleCall{
			{"GET", "/dmm/identify", "", "", 200, `"output":"ACME,DMM-6500,04310001,1.7.12"`},
			{"GET", "/dmm/measure", "", "", 200, `"output":{"milliamps":2.5,"volts":1.23456789}`},
		})
	})
	t.Run("07-database", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "inventory.db")
		schema, err := os.ReadFile(filepath.Join(root, "07-database", "schema.sql"))
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(schema)); err != nil {
			t.Fatal(err)
		}
		db.Close()
		t.Setenv("INVENTORY_DB", file)
		runExample(t, single("07-database"), []exampleCall{
			{"POST", "/parts", "", `{"name": "M4 screw", "quantity": 500, "location": "A-12"}`, 200, `{"id":1,"location":"A-12","name":"M4 screw","quantity":500}`},
			{"POST", "/parts", "", `{"name": "Bearing 608", "quantity": 40}`, 200, `{"id":2,"location":null,"name":"Bearing 608","quantity":40}`},
			{"GET", "/parts", "", "", 200, `"total":2`},
			{"GET", "/parts/1", "", "", 200, `"name":"M4 screw"`},
			{"PUT", "/parts/1", "", `{"quantity": 480}`, 200, `"quantity":480`},
			{"GET", "/parts?orderBy=-quantity&limit=1", "", "", 200, `"count":1,"currentPage":1,"data":[{"id":1`},
			{"DELETE", "/parts/2", "", "", 200, `{"deleted":1}`},
			{"GET", "/parts/2", "", "", 404, "no row with id = 2"},
			{"POST", "/parts", "", `{"name": "Nut", "colour": "blue"}`, 400, `"details":["Additional property colour is not allowed"]`},
			{"POST", "/parts", "", `{"quantity": 3}`, 422, "NOT NULL constraint failed: parts.name"},
		})
	})
}

// The secret in example 05 must stay out of everything the agent reports.
func TestExampleSecretStaysSecret(t *testing.T) {
	root := examplesDir(t)
	gin.SetMode(gin.TestMode)
	agent, err := platform.New(platform.Options{
		Schemas: folder("", "spec/schemas"), Bindings: folder("", "spec/protocols"), Single: singleDirs(filepath.Join(root, "05-http")),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	handler := api.NewRouter(agent, adminToken)
	for _, path := range []string{"/gateway/status", "/-/status", "/-/metrics"} {
		request := httptest.NewRequest("GET", path, nil)
		request.Header.Set("Authorization", "Bearer "+adminToken)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if strings.Contains(recorder.Body.String(), "sample-token-not-a-real-one") {
			t.Errorf("%s shows the gateway's token", path)
		}
	}
}

// The examples for plugin protocols need a server to talk to, so here they
// are only loaded: with the drivers built, every manifest must be valid.
func TestExamplesForPluginProtocolsLoad(t *testing.T) {
	root := examplesDir(t)
	if _, err := os.Stat("../plugins/go.mod"); err != nil {
		t.Skip("the plugins folder is not next to iot_engine")
	}
	drivers := t.TempDir()
	for _, name := range []string{"mqtt", "snmp", "opcua", "coap", "kafka", "websocket"} {
		dir := filepath.Join(drivers, name+"-driver")
		os.MkdirAll(dir, 0o755)
		build := exec.Command("go", "build", "-o", filepath.Join(dir, name+"-driver"), "./"+name)
		build.Dir = "../plugins"
		if output, err := build.CombinedOutput(); err != nil {
			t.Fatalf("building the %s driver: %v\n%s", name, err, output)
		}
		manifest, _ := os.ReadFile(filepath.Join("../plugins", name, "package.yaml"))
		os.WriteFile(filepath.Join(dir, "package.yaml"), manifest, 0o644)
	}
	for _, name := range []string{"10-mqtt", "11-snmp", "12-opcua", "13-coap", "14-kafka", "15-websocket"} {
		agent, err := platform.New(platform.Options{
			Schemas: folder("", "spec/schemas"), Bindings: folder("", "spec/protocols"),
			PluginsDir: drivers, Single: singleDirs(filepath.Join(root, name)),
		})
		if err != nil {
			t.Errorf("%s does not load: %v", name, err)
			continue
		}
		status := agent.Tenant(platform.DefaultTenant).Status()
		if len(status.Devices) == 0 || len(status.Routes) == 0 {
			t.Errorf("%s: %d devices, %d routes", name, len(status.Devices), len(status.Routes))
		}
		agent.Close()
	}
}

// The agents file of the fleet example is valid JSON in the documented shape.
func TestFleetExampleFile(t *testing.T) {
	root := examplesDir(t)
	content, err := os.ReadFile(filepath.Join(root, "fleet", "agents.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	var agents []struct{ Name, URL, Token string }
	if err := json.Unmarshal(content, &agents); err != nil || len(agents) != 2 || agents[0].URL != "http://localhost:8790" {
		t.Errorf("agents.example.json: %v, %v", agents, err)
	}
	_ = http.StatusOK
}
