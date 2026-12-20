package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/gopcua/opcua/server"
	"github.com/gopcua/opcua/ua"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type quiet struct{}

func (quiet) Debug(string, ...any) {}
func (quiet) Info(string, ...any)  {}
func (quiet) Warn(string, ...any)  {}
func (quiet) Error(string, ...any) {}

// startServer runs an OPC UA server with a few nodes inside the test.
func startServer(t *testing.T) (address string, namespace *server.MapNamespace) {
	t.Helper()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portText, _ := net.SplitHostPort(probe.Addr().String())
	probe.Close()
	port, _ := strconv.Atoi(portText)
	simulated := server.New(
		server.EnableSecurity("None", ua.MessageSecurityModeNone),
		server.EnableAuthMode(ua.UserTokenTypeAnonymous),
		server.EndPoint("127.0.0.1", port),
		server.SetLogger(quiet{}),
	)
	namespace = server.NewMapNamespace(simulated, "Line1")
	namespace.Data["Temperature"] = 21.5
	namespace.Data["Count"] = int32(42)
	namespace.Data["Name"] = "press-7"
	namespace.Data["Running"] = true
	if err := simulated.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { simulated.Close() })
	return fmt.Sprintf("127.0.0.1:%d", port), namespace
}

func node(namespace *server.MapNamespace, name string) string {
	return fmt.Sprintf("ns=%d;s=%s", namespace.ID(), name)
}

func TestReadWriteSubscribe(t *testing.T) {
	address, namespace := startServer(t)
	conn, err := driver{}.Open(iotsdk.Device{Name: "press", Protocol: "opcua", Address: address, Options: map[string]interface{}{"timeout": "5s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	run := func(kind string, spec map[string]interface{}) (interface{}, error) {
		return conn.Execute(context.Background(), iotsdk.Call{Kind: kind, Spec: spec})
	}

	if got, err := run("ReadNode", map[string]interface{}{"node": node(namespace, "Temperature")}); err != nil || got != 21.5 {
		t.Fatalf("read one: %#v, %v", got, err)
	}
	got, err := run("ReadNode", map[string]interface{}{"nodes": []interface{}{node(namespace, "Name"), node(namespace, "Running"), node(namespace, "Count")}})
	want := map[string]interface{}{node(namespace, "Name"): "press-7", node(namespace, "Running"): true, node(namespace, "Count"): int32(42)}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("read several: %#v, %v", got, err)
	}
	var typed *iotsdk.Error
	if _, err := run("ReadNode", map[string]interface{}{"node": node(namespace, "NoSuchTag")}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorNotFound {
		t.Errorf("read of a missing node: want not found, got %v", err)
	}
	if _, err := run("ReadNode", map[string]interface{}{"node": "not a node id"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("bad node id: want a call error, got %v", err)
	}

	// A subscription reports changes, including the ones written below.
	ctx, cancel := context.WithCancel(context.Background())
	changes := make(chan map[string]interface{}, 32)
	finished := make(chan error, 1)
	go func() {
		finished <- conn.(iotsdk.Subscriber).Subscribe(ctx, iotsdk.Call{Kind: "Subscribe", Spec: map[string]interface{}{
			"nodes": []interface{}{node(namespace, "Temperature"), node(namespace, "Name")}, "interval": "100ms"}},
			func(message map[string]interface{}) { changes <- message })
	}()
	waitFor := func(nodeName string, value interface{}) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for {
			select {
			case change := <-changes:
				if change["node"] == node(namespace, nodeName) && change["value"] == value {
					return
				}
			case <-deadline:
				t.Fatalf("no change of %s to %v arrived", nodeName, value)
			}
		}
	}
	waitFor("Temperature", 21.5) // the first notification carries the current value

	// Write without a type: the node's own type (double) is used.
	if _, err := run("WriteNode", map[string]interface{}{"node": node(namespace, "Temperature"), "value": 23.0}); err != nil {
		t.Fatal(err)
	}
	if got, _ := run("ReadNode", map[string]interface{}{"node": node(namespace, "Temperature")}); got != 23.0 {
		t.Errorf("after write: %#v", got)
	}
	waitFor("Temperature", 23.0)
	if _, err := run("WriteNode", map[string]interface{}{"node": node(namespace, "Name"), "value": "press-8", "type": "string"}); err != nil {
		t.Fatal(err)
	}
	waitFor("Name", "press-8")
	// A change made on the server side arrives too.
	namespace.SetValue("Temperature", 30.25)
	waitFor("Temperature", 30.25)

	if _, err := run("WriteNode", map[string]interface{}{"node": node(namespace, "Count"), "value": 1.5, "type": "int32"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("a fraction into an int32: want a call error, got %v", err)
	}
	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Errorf("cancelled subscription: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the subscription did not stop")
	}
}

func TestNoServer(t *testing.T) {
	conn, err := driver{}.Open(iotsdk.Device{Name: "gone", Address: "127.0.0.1:1", Options: map[string]interface{}{"timeout": "1s"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Execute(context.Background(), iotsdk.Call{Kind: "ReadNode", Spec: map[string]interface{}{"node": "ns=2;s=x"}})
	var typed *iotsdk.Error
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice {
		t.Errorf("want a device error, got %v", err)
	}
	if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "127.0.0.1:4840", Options: map[string]interface{}{"securty": "None"}}); err == nil {
		t.Error("a misspelled option should be rejected")
	}
}

// Against another vendor's server, when one is given:
//
//	IOT_TEST_OPCUA_ADDR=127.0.0.1:4840 IOT_TEST_OPCUA_PATH=/freeopcua/server/ IOT_TEST_OPCUA_NODE="ns=2;i=2"
func TestOtherServer(t *testing.T) {
	address := os.Getenv("IOT_TEST_OPCUA_ADDR")
	if address == "" {
		t.Skip("IOT_TEST_OPCUA_ADDR is not set")
	}
	conn, err := driver{}.Open(iotsdk.Device{Name: "other", Address: address, Options: map[string]interface{}{"path": os.Getenv("IOT_TEST_OPCUA_PATH"), "timeout": "5s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	name := os.Getenv("IOT_TEST_OPCUA_NODE")
	before, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "ReadNode", Spec: map[string]interface{}{"node": name}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "WriteNode", Spec: map[string]interface{}{"node": name, "value": 99.5}}); err != nil {
		t.Fatal(err)
	}
	after, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "ReadNode", Spec: map[string]interface{}{"node": name}})
	if err != nil || after != 99.5 {
		t.Fatalf("read back: %v, %v", after, err)
	}
	t.Logf("node %s: %v -> %v", name, before, after)
}
