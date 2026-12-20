package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"iot_engine/packages"
	"iot_engine/pistons"
	"iot_engine/simulators"
	"iot_engine/store"
)

// What "new" generates must work as it is: build it, package it, install
// it, run it.

func goBuild(t *testing.T, dir, output string) {
	t.Helper()
	build := exec.Command("go", "build", "-o", output, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build in %s: %v\n%s", dir, err, out)
	}
}

func exerciseKeyValueDriver(t *testing.T, folder, protocol string) {
	t.Helper()
	// Package it and install it from the archive, as a user would.
	archive, _, err := packages.Build(folder, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(archive)
	plugins := t.TempDir()
	pkg, _, err := store.Install(content, store.Target{Plugins: plugins})
	if err != nil {
		t.Fatal(err)
	}
	installed, err := packages.Read(filepath.Join(plugins, pkg.Name))
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := pistons.StartPlugin(installed)
	if err != nil {
		t.Fatal(err)
	}
	defer plugin.Stop()
	if plugin.Protocol() != protocol {
		t.Fatalf("protocol %q, want %q", plugin.Protocol(), protocol)
	}
	if _, err := plugin.Open(pistons.Device{Name: "typo", Protocol: protocol, Options: map[string]interface{}{"timeuot": "1s"}}); err == nil {
		t.Error("a misspelled option should be rejected")
	}
	conn, err := plugin.Open(pistons.Device{Name: "thing", Protocol: protocol, Address: "nowhere:1", Options: map[string]interface{}{"timeout": "1s"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := conn.Execute(ctx, pistons.Call{Kind: "Write", Spec: map[string]interface{}{"key": "speed", "value": 42.0}}); err != nil {
		t.Fatal(err)
	}
	if got, err := conn.Execute(ctx, pistons.Call{Kind: "Read", Spec: map[string]interface{}{"key": "speed"}}); err != nil || got != 42.0 {
		t.Errorf("read back: %v, %v", got, err)
	}
	var notFound *pistons.NotFoundError
	if _, err := conn.Execute(ctx, pistons.Call{Kind: "Read", Spec: map[string]interface{}{"key": "nope"}}); !errors.As(err, &notFound) {
		t.Errorf("missing key: want NotFoundError, got %v", err)
	}
	var callErr *pistons.CallError
	if _, err := conn.Execute(ctx, pistons.Call{Kind: "Explode", Spec: map[string]interface{}{"key": "x"}}); !errors.As(err, &callErr) {
		t.Errorf("unknown kind: want CallError, got %v", err)
	}
}

func TestNewGoDriver(t *testing.T) {
	dir := t.TempDir()
	if err := newCommand([]string{"driver", "-dir", dir, "-sdk", "../sdk/go", "widget"}); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "widget-driver")
	goBuild(t, folder, "widget-driver")
	exerciseKeyValueDriver(t, folder, "widget")
}

func TestNewPythonDriver(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	dir := t.TempDir()
	if err := newCommand([]string{"driver", "-dir", dir, "-lang", "python", "gadget"}); err != nil {
		t.Fatal(err)
	}
	exerciseKeyValueDriver(t, filepath.Join(dir, "gadget-driver"), "gadget")
}

// The Python SDK the CLI hands out is the one in sdk/python.
func TestPythonSDKCopyIsCurrent(t *testing.T) {
	canonical, err := os.ReadFile("../sdk/python/iotsdk.py")
	if err != nil {
		t.Skip("sdk/python is not next to iot_engine here")
	}
	if string(canonical) != pythonSDK {
		t.Error("iot_engine/templates/iotsdk.py differs from sdk/python/iotsdk.py; copy the latter over the former")
	}
}

func TestNewSimulator(t *testing.T) {
	dir := t.TempDir()
	if err := newCommand([]string{"simulator", "-dir", dir, "-sdk", "../sdk/go", "widget"}); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "widget-simulator")
	goBuild(t, folder, "widget-simulator")
	pkg, err := packages.Read(folder)
	if err != nil {
		t.Fatal(err)
	}
	simulators.RegisterProgram(pkg)
	instance, err := simulators.Start("widget", "127.0.0.1:0", map[string]interface{}{"replies": map[string]interface{}{"PING": "PONG"}})
	if err != nil {
		t.Fatal(err)
	}

	// Talk to it with the telnet driver.
	driver, _ := pistons.Lookup("telnet")
	conn, err := driver.Open(pistons.Device{Name: "widget", Protocol: "telnet", Address: instance.Addr(), Options: map[string]interface{}{"timeout": "2s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ask := pistons.Call{Kind: "Read", Spec: map[string]interface{}{"command": map[string]interface{}{"value": "PING"}}}
	if got, err := conn.Execute(context.Background(), ask); err != nil || got != "PONG" {
		t.Fatalf("simulator answered %v, %v", got, err)
	}

	// Switching it off really stops the program.
	instance.Close()
	time.Sleep(50 * time.Millisecond)
	var deviceErr *pistons.DeviceError
	if _, err := conn.Execute(context.Background(), ask); !errors.As(err, &deviceErr) {
		t.Errorf("after closing the simulator: want a DeviceError, got %v", err)
	}
}

// A generated device package runs as soon as it is installed.
func TestNewDevicePackage(t *testing.T) {
	dir := t.TempDir()
	if err := newCommand([]string{"device", "-dir", dir, "thermo"}); err != nil {
		t.Fatal(err)
	}
	archive, _, err := packages.Build(filepath.Join(dir, "thermo"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(archive)
	root := filepath.Join(t.TempDir(), "userspec")
	if _, _, err := store.Install(content, store.Target{Tenant: root}); err != nil {
		t.Fatal(err)
	}
	f := &fleet{t: t}
	agent, handler := singleAgent(t, root)
	f.agent, f.handler = agent, handler
	if code, body, raw := f.do("GET", "/thermo/read", ""); code != 200 || body["output"] != "23.5 C" {
		t.Errorf("/thermo/read: %d %s", code, raw)
	}
	if code, body, raw := f.do("GET", "/thermo/identify", ""); code != 200 || body["output"] != "thermo v1.0" {
		t.Errorf("/thermo/identify: %d %s", code, raw)
	}
}

func TestNewRejectsBadNames(t *testing.T) {
	for _, name := range []string{"My-Driver", "9lives", "a", "../x"} {
		if err := newCommand([]string{"driver", "-dir", t.TempDir(), name}); err == nil {
			t.Errorf("name %q should be rejected", name)
		}
	}
}
