package pistons

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"iot_engine/packages"
)

// buildEchoPlugin compiles the test driver into a package folder.
func buildEchoPlugin(t *testing.T) *packages.Package {
	t.Helper()
	dir := t.TempDir()
	build := exec.Command("go", "build", "-o", filepath.Join(dir, "echo-driver"), "./testdata/echoplugin")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the test plugin: %v\n%s", err, output)
	}
	manifest := "apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: echo-driver}\nspec:\n  type: driver\n  version: 1.0.0\n  command: [\"./echo-driver\"]\n"
	if err := os.WriteFile(filepath.Join(dir, packages.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	pkg, err := packages.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func TestPluginDriver(t *testing.T) {
	plugin, err := StartPlugin(buildEchoPlugin(t))
	if err != nil {
		t.Fatal(err)
	}
	defer plugin.Stop()
	if plugin.Protocol() != "echo" || len(plugin.Kinds()) != 2 || len(plugin.StreamKinds()) != 1 {
		t.Fatalf("description: %+v", plugin.Description)
	}

	// Bad options are refused when the device is opened.
	if _, err := plugin.Open(Device{Name: "bad", Protocol: "echo", Options: map[string]interface{}{"prefx": "x"}}); err == nil {
		t.Error("a misspelled option should be rejected")
	}
	conn, err := plugin.Open(Device{Name: "parrot", Protocol: "echo", Options: map[string]interface{}{"prefix": "> "}})
	if err != nil {
		t.Fatal(err)
	}
	say := func(text string) (interface{}, error) {
		return conn.Execute(context.Background(), Call{Kind: "Say", Spec: map[string]interface{}{"text": text}})
	}
	if got, err := say("hello"); err != nil || got != "> hello" {
		t.Fatalf("Say: %v, %v", got, err)
	}

	// The plugin's errors arrive as the agent's own error types.
	fail := func(how string) error {
		_, err := conn.Execute(context.Background(), Call{Kind: "Fail", Spec: map[string]interface{}{"how": how, "what": "that"}})
		return err
	}
	var deviceErr *DeviceError
	if err := fail("device"); !errors.As(err, &deviceErr) || deviceErr.Device != "parrot" || deviceErr.Timeout {
		t.Errorf("device error: %#v", err)
	}
	if err := fail("timeout"); !errors.As(err, &deviceErr) || !deviceErr.Timeout {
		t.Errorf("timeout: %#v", err)
	}
	var callErr *CallError
	if err := fail("call"); !errors.As(err, &callErr) || callErr.Message != "cannot do that" {
		t.Errorf("call error: %#v", err)
	}
	var notFound *NotFoundError
	if err := fail("notfound"); !errors.As(err, &notFound) {
		t.Errorf("not found: %#v", err)
	}
	if err := fail("plain"); err == nil || errors.As(err, &deviceErr) || errors.As(err, &callErr) {
		t.Errorf("plain error: %#v", err)
	}
	// A panic inside the driver is an error for that call only.
	if err := fail("panic"); err == nil {
		t.Error("a panic should be reported")
	}
	if got, err := say("still here"); err != nil || got != "> still here" {
		t.Fatalf("after a panic: %v, %v", got, err)
	}

	// A stream delivers until it is cancelled.
	ctx, cancel := context.WithCancel(context.Background())
	messages := make(chan map[string]interface{}, 64)
	finished := make(chan error, 1)
	go func() {
		finished <- conn.(Subscriber).Subscribe(ctx, Call{Kind: "Tick"}, func(message map[string]interface{}) { messages <- message })
	}()
	for want := 1.0; want <= 3; want++ {
		select {
		case message := <-messages:
			if message["count"] != want || message["from"] != "parrot" {
				t.Fatalf("message %v: %v", want, message)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no message from the stream")
		}
	}
	// Calls keep working while the stream runs.
	if got, err := say("meanwhile"); err != nil || got != "> meanwhile" {
		t.Fatalf("during a stream: %v, %v", got, err)
	}
	cancel()
	if err := <-finished; err != nil {
		t.Errorf("cancelled stream: %v", err)
	}

	// The plugin crashes: that call fails as a device error, and the next
	// one finds the plugin restarted and the device opened again.
	if err := fail("crash"); !errors.As(err, &deviceErr) {
		t.Errorf("crash: want a DeviceError, got %#v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for plugin.Running() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got, err := say("back again"); err != nil || got != "> back again" {
		t.Fatalf("after a crash: %v, %v", got, err)
	}
}

func TestPluginThatCannotStart(t *testing.T) {
	dir := t.TempDir()
	manifest := "apiVersion: iot.phz/v1\nkind: Package\nmetadata: {name: ghost}\nspec:\n  type: driver\n  version: 1.0.0\n  command: [\"./not-there\"]\n"
	os.WriteFile(filepath.Join(dir, packages.ManifestFile), []byte(manifest), 0o644)
	pkg, err := packages.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartPlugin(pkg); err == nil {
		t.Fatal("a plugin whose program is missing should not start")
	}
}
