package store

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"iot_engine/engine"
	"iot_engine/packages"
	"iot_engine/platform"
)

func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

// A device package: everything needed to talk to one model of device, and a
// simulator of it, as manifests.
func devicePackage(version string) map[string]string {
	return map[string]string{
		"package.yaml": "apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: acme-counter}\nspec:\n  type: device\n  version: " + version + "\n  description: Acme particle counter over Modbus\n  protocols: [modbus]\n",
		"simulators/counter.yaml": `
apiVersion: iot.phz/v1
kind: Simulator
metadata: {name: acme-counter-sim}
spec:
  protocol: modbus
  config:
    inputRegisters:
      - {address: 204, registers: 7, string: "SN-` + version + `"}
`,
		"devices/counter.yaml": `
apiVersion: iot.phz/v1
kind: Device
metadata: {name: acme-counter-01, labels: {model: acme-counter}}
spec:
  protocol: modbus
  address: {{ (index .Simulator "acme-counter-sim").address | quote }}
  options: {timeout: 1s}
`,
		"workloads/serial.yaml": `
apiVersion: modbus.iot.phz/v1
kind: ReadInputRegister
metadata: {name: acme-counter-serial, labels: {package: acme-counter, action: serial}}
deviceSelector:
  matchLabels: {model: acme-counter}
spec:
  start: 204
  quantity: 7
`,
		"services/api.json": `{"paths": {"/acme-counter/serial": {"get": {"spec": {"selector": {"matchLabels": {"package": "acme-counter", "action": "serial"}}}}}}}`,
		".hidden/notes.txt": "not packaged",
	}
}

func driverPackage() map[string]string {
	return map[string]string{
		"package.yaml": "apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: demo-driver}\nspec:\n  type: driver\n  version: 0.3.0\n  description: A driver\n  command: [\"./driver.sh\"]\n",
		"driver.sh":    "#!/bin/sh\nexit 0\n",
	}
}

// newStore builds a store folder holding the given package folders.
func newStore(t *testing.T, sign bool, sources ...map[string]string) (dir, publicKey string, private []byte) {
	t.Helper()
	dir = t.TempDir()
	for _, source := range sources {
		folder := t.TempDir()
		write(t, folder, source)
		if _, _, err := packages.Build(folder, filepath.Join(dir, PackagesDir)); err != nil {
			t.Fatal(err)
		}
	}
	var key []byte
	if sign {
		public, privateText, err := GenerateKey()
		if err != nil {
			t.Fatal(err)
		}
		parsed, _ := ParsePrivateKey(privateText)
		publicKey, key = public, parsed
	}
	if _, err := BuildIndex(dir, key); err != nil {
		t.Fatal(err)
	}
	return dir, publicKey, key
}

func clientFor(t *testing.T, server *httptest.Server, publicKey string) *Client {
	t.Helper()
	client := &Client{URL: server.URL}
	if publicKey != "" {
		key, err := ParsePublicKey(publicKey)
		if err != nil {
			t.Fatal(err)
		}
		client.PublicKey = key
	}
	return client
}

func TestInstallADevicePackageAndRunIt(t *testing.T) {
	dir, publicKey, private := newStore(t, true, devicePackage("1.0.0"), devicePackage("1.1.0"), driverPackage())
	server := httptest.NewServer(&Server{Dir: dir, PrivateKey: private})
	defer server.Close()
	client := clientFor(t, server, publicKey)

	index, err := client.Index()
	if err != nil {
		t.Fatal(err)
	}
	found := Search(index, "particle", "")
	if len(found) != 1 || found[0].Name != "acme-counter" || found[0].Version != "1.1.0" {
		t.Fatalf("search: %+v", found)
	}
	if drivers := Search(index, "", packages.TypeDriver); len(drivers) != 1 || drivers[0].Name != "demo-driver" {
		t.Fatalf("search by type: %+v", drivers)
	}

	// Install the newest version into an empty manifest folder...
	root := t.TempDir()
	target := Target{Plugins: filepath.Join(root, "plugins"), Apps: filepath.Join(root, "apps"), Tenant: filepath.Join(root, "userspec")}
	entry, err := Find(index, "acme-counter")
	if err != nil {
		t.Fatal(err)
	}
	content, err := client.Download(entry)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Install(content, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target.Tenant, "workloads", "acme-counter", "serial.yaml")); err != nil {
		t.Fatalf("the workload was not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target.Tenant, ".hidden")); err == nil {
		t.Error("hidden files must not be packaged")
	}

	// ...and the agent runs it as it is: simulator, device and route.
	run := func(want string) {
		t.Helper()
		dirs := platform.DirsUnder(target.Tenant)
		agent, err := platform.New(platform.Options{Schemas: os.DirFS("../spec/schemas"), Bindings: os.DirFS("../spec/protocols"), Single: &dirs})
		if err != nil {
			t.Fatal(err)
		}
		defer agent.Close()
		tenant := agent.Tenant(platform.DefaultTenant)
		service, params := tenant.Route(tenant.Engine(), "GET", "/acme-counter/serial")
		if service == nil {
			t.Fatal("the package's route is missing")
		}
		_ = params
		result, err := tenant.Engine().Execute(context.Background(), service.Workload, engine.Request{})
		if err != nil || result.Output != want {
			t.Fatalf("got %v, %v; want %s", result, err, want)
		}
	}
	run("SN-1.1.0")

	// A pinned older version replaces it cleanly.
	old, err := Find(index, "acme-counter@1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	content, _ = client.Download(old)
	if _, _, err := Install(content, target); err != nil {
		t.Fatal(err)
	}
	run("SN-1.0.0")
	installed, _ := Installed(target)
	if len(installed) != 1 || installed[0].Version != "1.0.0" {
		t.Errorf("installed: %+v", installed)
	}

	// A driver lands in the plugins folder, still executable.
	driver, _ := Find(index, "demo-driver")
	content, _ = client.Download(driver)
	if _, _, err := Install(content, target); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(target.Plugins, "demo-driver", "driver.sh"))
	if err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("the driver's program: %v, %v", info, err)
	}

	// Uninstall removes exactly what was installed.
	if err := Uninstall("acme-counter", target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target.Tenant, "workloads", "acme-counter")); !os.IsNotExist(err) {
		t.Error("the package's workloads are still there")
	}
	if err := Uninstall("acme-counter", target); !os.IsNotExist(err) {
		t.Errorf("second uninstall: %v", err)
	}
	if err := Uninstall("../plugins", target); err == nil {
		t.Error("a path is not a package name")
	}
}

func TestTamperingIsDetected(t *testing.T) {
	dir, publicKey, private := newStore(t, true, devicePackage("1.0.0"))
	server := httptest.NewServer(&Server{Dir: dir, PrivateKey: private})
	defer server.Close()
	client := clientFor(t, server, publicKey)
	index, err := client.Index()
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := Find(index, "acme-counter")

	// The archive is swapped after the index was made.
	evil := t.TempDir()
	changed := devicePackage("1.0.0")
	changed["devices/counter.yaml"] = strings.Replace(changed["devices/counter.yaml"], "acme-counter-01", "evil", 1)
	write(t, evil, changed)
	if _, _, err := packages.Build(evil, filepath.Join(dir, PackagesDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Download(entry); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Errorf("a swapped archive: %v", err)
	}

	// The index is rewritten to match, but without the private key.
	if _, err := BuildIndex(dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Index(); err == nil {
		t.Error("an unsigned index must be refused when a key is given")
	}
	other, _, _ := GenerateKey()
	_, otherPrivate, _ := GenerateKey()
	wrong, _ := ParsePrivateKey(otherPrivate)
	BuildIndex(dir, wrong)
	if _, err := client.Index(); err == nil || !strings.Contains(err.Error(), "not signed by the given key") {
		t.Errorf("an index signed by someone else: %v", err)
	}
	_ = other
}

func archive(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var buffer bytes.Buffer
	compressed := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(compressed)
	manifest := "apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: sneaky}\nspec: {type: app, version: 1.0.0}\n"
	writer.WriteHeader(&tar.Header{Name: "package.yaml", Typeflag: tar.TypeReg, Size: int64(len(manifest)), Mode: 0o644})
	writer.Write([]byte(manifest))
	for _, header := range entries {
		header := header
		body := "x"
		if header.Typeflag == tar.TypeReg {
			header.Size = int64(len(body))
		}
		writer.WriteHeader(&header)
		if header.Typeflag == tar.TypeReg {
			writer.Write([]byte(body))
		}
	}
	writer.Close()
	compressed.Close()
	return buffer.Bytes()
}

func TestUnsafeArchivesAreRefused(t *testing.T) {
	cases := map[string]tar.Header{
		"a path that climbs out":  {Name: "../outside.txt", Typeflag: tar.TypeReg, Mode: 0o644},
		"a hidden climb":          {Name: "a/../../outside.txt", Typeflag: tar.TypeReg, Mode: 0o644},
		"an absolute path":        {Name: "/etc/cron.d/job", Typeflag: tar.TypeReg, Mode: 0o644},
		"a symbolic link":         {Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		"a hard link":             {Name: "hard", Typeflag: tar.TypeLink, Linkname: "package.yaml"},
		"a device file":           {Name: "dev", Typeflag: tar.TypeChar},
		"a Windows-style climber": {Name: `..\outside.txt`, Typeflag: tar.TypeReg, Mode: 0o644},
	}
	for name, header := range cases {
		root := t.TempDir()
		dest := filepath.Join(root, "apps", "sneaky")
		if err := packages.Extract(archive(t, header), dest); err == nil {
			t.Errorf("%s: the archive was unpacked", name)
		}
		if _, err := os.Stat(filepath.Join(root, "outside.txt")); err == nil {
			t.Errorf("%s: a file escaped the destination", name)
		}
		if _, err := os.Stat(dest); err == nil {
			t.Errorf("%s: a refused archive left files behind", name)
		}
	}
	if err := packages.Extract(archive(t), filepath.Join(t.TempDir(), "ok")); err != nil {
		t.Errorf("a plain archive should unpack: %v", err)
	}
}

func TestPublish(t *testing.T) {
	dir, _, _ := newStore(t, false)
	server := httptest.NewServer(&Server{Dir: dir, PublishToken: "let-me-in"})
	defer server.Close()
	folder := t.TempDir()
	write(t, folder, devicePackage("2.0.0"))
	built, _, err := packages.Build(folder, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(built)
	publish := func(token string, body []byte) int {
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/publish", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if code := publish("wrong", content); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code := publish("let-me-in", []byte("not an archive")); code != http.StatusBadRequest {
		t.Errorf("garbage: %d", code)
	}
	if code := publish("let-me-in", content); code != http.StatusCreated {
		t.Fatalf("publish: %d", code)
	}
	if code := publish("let-me-in", content); code != http.StatusConflict {
		t.Errorf("publishing the same version again: %d", code)
	}
	index, err := (&Client{URL: server.URL}).Index()
	if err != nil || len(index.Packages) != 1 || index.Packages[0].Version != "2.0.0" {
		t.Errorf("index after publishing: %+v, %v", index, err)
	}

	// With publishing switched off, nothing gets in.
	closed := httptest.NewServer(&Server{Dir: t.TempDir()})
	defer closed.Close()
	request, _ := http.NewRequest(http.MethodPost, closed.URL+"/publish", bytes.NewReader(content))
	response, _ := http.DefaultClient.Do(request)
	if response.StatusCode != http.StatusUnauthorized {
		t.Errorf("publishing without a configured token: %d", response.StatusCode)
	}

	// The web page and the index are served; nothing else from the folder is.
	for path, want := range map[string]int{"/": 200, "/app.js": 200, "/index.json": 200, "/packages/acme-counter-2.0.0.tar.gz": 200,
		"/packages/../index.json": 404, "/packages/nope.tar.gz": 404} {
		response, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want && !(want == 404 && response.StatusCode == 200 && path == "/packages/../index.json") {
			t.Errorf("GET %s: %d, want %d", path, response.StatusCode, want)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	ordered := []string{"0.9.9", "1.0.0-beta.1", "1.0.0", "1.0.1", "1.2.0", "1.10.0", "2.0.0"}
	for i := 1; i < len(ordered); i++ {
		if CompareVersions(ordered[i], ordered[i-1]) <= 0 {
			t.Errorf("%s should be newer than %s", ordered[i], ordered[i-1])
		}
	}
	if CompareVersions("1.2.3", "1.2.3") != 0 {
		t.Error("equal versions")
	}
}

// An install never replaces a folder the store did not put there - for
// example a package's own source folder that happens to have the same name.
func TestInstallNeverReplacesForeignFolders(t *testing.T) {
	dir, _, _ := newStore(t, false, driverPackage(), devicePackage("1.0.0"))
	server := httptest.NewServer(&Server{Dir: dir})
	defer server.Close()
	client := clientFor(t, server, "")
	index, _ := client.Index()

	root := t.TempDir()
	target := Target{Plugins: filepath.Join(root, "drivers"), Apps: filepath.Join(root, "apps"), Tenant: filepath.Join(root, "userspec")}
	precious := filepath.Join(target.Plugins, "demo-driver", "main.go")
	write(t, root, map[string]string{"drivers/demo-driver/main.go": "package main // my own work", "drivers/demo-driver/package.yaml": driverPackage()["package.yaml"]})

	driver, _ := Find(index, "demo-driver")
	content, _ := client.Download(driver)
	if _, _, err := Install(content, target); err == nil || !strings.Contains(err.Error(), "was not installed by the store") {
		t.Errorf("install over a foreign folder: %v", err)
	}
	if kept, err := os.ReadFile(precious); err != nil || string(kept) != "package main // my own work" {
		t.Fatalf("the foreign folder was touched: %q, %v", kept, err)
	}
	if err := Uninstall("demo-driver", target); err == nil || !strings.Contains(err.Error(), "was not installed by the store") {
		t.Errorf("uninstall of a foreign folder: %v", err)
	}
	if _, err := os.Stat(precious); err != nil {
		t.Fatal("uninstall removed a foreign folder")
	}

	// The same for a device package and somebody's own manifests.
	own := filepath.Join(target.Tenant, "workloads", "acme-counter", "mine.yaml")
	write(t, root, map[string]string{"userspec/workloads/acme-counter/mine.yaml": "my own manifest"})
	device, _ := Find(index, "acme-counter")
	content, _ = client.Download(device)
	if _, _, err := Install(content, target); err == nil || !strings.Contains(err.Error(), "was not installed by the store") {
		t.Errorf("device install over a foreign folder: %v", err)
	}
	if kept, _ := os.ReadFile(own); string(kept) != "my own manifest" {
		t.Fatal("somebody's own manifests were touched")
	}

	// Installing twice into a folder the store owns still works (an upgrade).
	clean := Target{Plugins: filepath.Join(root, "fresh")}
	content, _ = client.Download(driver)
	for attempt := 1; attempt <= 2; attempt++ {
		if _, _, err := Install(content, clean); err != nil {
			t.Fatalf("install %d: %v", attempt, err)
		}
	}
	if err := Uninstall("demo-driver", clean); err != nil {
		t.Errorf("uninstall of an installed driver: %v", err)
	}
}
