package engine

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"iot_engine/pistons"
)

// Devices described entirely in manifests: a simulator, a Device that
// points at it, and workloads that talk to it.
func simulatedManifests() map[string]string {
	return map[string]string{
		"simulators/all.yaml": `
apiVersion: iot.phz/v1
kind: Simulator
metadata: {name: counter-sim}
spec:
  protocol: modbus
  config:
    inputRegisters:
      - {address: 204, registers: 7, string: "SN12345"}
      - {address: 222, type: uint32, value: 283}
      - {address: 10, values: [1, 2, 3]}
    coils:
      - {address: 5, value: true}
---
apiVersion: iot.phz/v1
kind: Simulator
metadata: {name: balance-sim}
spec:
  protocol: telnet
  config:
    replies:
      "@": 'I4 A "B123456789"'
      I2: 'I2 A "XS204 220.0090 g"'
    patterns:
      - {match: '^D "(.*)"$', reply: 'D A $1'}
    default: ES
---
apiVersion: iot.phz/v1
kind: Simulator
metadata: {name: gateway-sim}
spec:
  protocol: http
  config:
    routes:
      - {path: /status, json: {state: idle}}
`,
		"devices/all.yaml": `
apiVersion: iot.phz/v1
kind: Device
metadata: {name: counter, labels: {model: counter}}
spec:
  protocol: modbus
  address: {{ (index .Simulator "counter-sim").address | quote }}
  options: {timeout: 1s}
---
apiVersion: iot.phz/v1
kind: Device
metadata: {name: balance, labels: {model: balance}}
spec:
  protocol: telnet
  address: {{ (index .Simulator "balance-sim").address | quote }}
  options: {timeout: 1s}
---
apiVersion: iot.phz/v1
kind: Device
metadata: {name: gateway, labels: {model: gateway}}
spec:
  protocol: http
  address: {{ (index .Simulator "gateway-sim").address | quote }}
`,
		"workloads/info.yaml": `
apiVersion: modbus.iot.phz/v1
kind: Action
metadata: {name: info, labels: {action: info}}
spec:
  return:
    serial: {{ render "ReadInputRegister" (dict "start" 204 "quantity" 7) | toJson }}
    flow: {{ render "ReadInputRegister" (dict "start" 222 "quantity" 2 "type" "uint32") }}
    raw: {{ render "ReadInputRegister" (dict "start" 10 "quantity" 3 "type" "raw") | toJson }}
    coil: {{ render "ReadCoil" (dict "start" 5) }}
`,
		"workloads/show.yaml": `
apiVersion: telnet.iot.phz/v1
kind: Read
metadata: {name: show, labels: {action: show}}
spec:
  command:
    value: {{ .Params.command | toJson }}
`,
		"workloads/status.yaml": `
apiVersion: http.iot.phz/v1
kind: Get
metadata: {name: status, labels: {action: status}}
spec:
  path: /status
`,
		"services/api.json": `{"paths": {
  "/info":   {"get": {"spec": {"selector": {"matchLabels": {"action": "info"}}}}},
  "/show":   {"get": {"spec": {"selector": {"matchLabels": {"action": "show"}}}}},
  "/status": {"get": {"spec": {"selector": {"matchLabels": {"action": "status"}}}}}}}`,
	}
}

func TestDeclaredSimulators(t *testing.T) {
	agent, err := load(simulatedManifests())
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	call := func(path string, params map[string]interface{}) (interface{}, error) {
		for _, service := range agent.Services {
			if service.Path == path {
				result, err := agent.Execute(context.Background(), service.Workload, Request{Params: params})
				if err != nil {
					return nil, err
				}
				return result.Output, nil
			}
		}
		t.Fatalf("no route %s", path)
		return nil, nil
	}

	info, err := call("/info", nil)
	want := map[string]interface{}{"serial": "SN12345", "flow": float64(283), "raw": []interface{}{1.0, 2.0, 3.0}, "coil": true}
	if err != nil || !reflect.DeepEqual(info, want) {
		t.Errorf("modbus simulator: %#v, %v", info, err)
	}
	if got, err := call("/show", map[string]interface{}{"command": "I2"}); err != nil || got != `I2 A "XS204 220.0090 g"` {
		t.Errorf("text simulator, exact reply: %#v, %v", got, err)
	}
	if got, err := call("/show", map[string]interface{}{"command": `D "HELLO"`}); err != nil || got != "D A HELLO" {
		t.Errorf("text simulator, pattern: %#v, %v", got, err)
	}
	if got, err := call("/show", map[string]interface{}{"command": "XYZ"}); err != nil || got != "ES" {
		t.Errorf("text simulator, default: %#v, %v", got, err)
	}
	if got, err := call("/status", nil); err != nil || !reflect.DeepEqual(got, map[string]interface{}{"state": "idle"}) {
		t.Errorf("http simulator: %#v, %v", got, err)
	}

	// Switching a simulator off and on again behaves like a power cycle,
	// and it comes back on the same port.
	simulator := agent.Simulator("counter-sim")
	before := simulator.Status().Address
	simulator.Stop()
	var deviceErr *pistons.DeviceError
	if _, err := call("/info", nil); !errors.As(err, &deviceErr) {
		t.Errorf("simulator stopped: want a DeviceError, got %v", err)
	}
	if err := simulator.Start(); err != nil {
		t.Fatal(err)
	}
	if status := simulator.Status(); !status.Running || status.Address != before {
		t.Errorf("restarted simulator: %+v, was on %s", status, before)
	}
	if _, err := call("/info", nil); err != nil {
		t.Errorf("simulator restarted: %v", err)
	}
}

func TestBadSimulatorsFailAtStartup(t *testing.T) {
	cases := []struct{ name, old, new, want string }{
		{"unknown protocol", "protocol: http", "protocol: zigbee", `no simulator for protocol "zigbee"`},
		{"listening beyond this machine", "protocol: http", "protocol: http\n  listen: 0.0.0.0:0", "must be on 127.0.0.1"},
		{"misspelled setting", "inputRegisters:", "inputRegister:", "unknown setting(s) inputRegister"},
		{"bad register entry", `string: "SN12345"`, `text: "SN12345"`, "unknown setting(s) text"},
		{"bad pattern", `'^D "(.*)"$'`, `'^D "(.*"$'`, "not a valid regular expression"},
	}
	for _, test := range cases {
		files := simulatedManifests()
		if !strings.Contains(files["simulators/all.yaml"], test.old) {
			t.Fatalf("%s: test is out of date", test.name)
		}
		files["simulators/all.yaml"] = strings.Replace(files["simulators/all.yaml"], test.old, test.new, 1)
		agent, err := load(files)
		if err == nil {
			agent.Close()
			t.Errorf("%s: loaded, want an error containing %q", test.name, test.want)
		} else if !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error %q does not contain %q", test.name, err, test.want)
		}
	}
}
