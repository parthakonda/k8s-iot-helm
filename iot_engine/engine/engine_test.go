package engine

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"iot_engine/simulators"
)

// A small, valid set of manifests. Each test changes one thing.
func manifests(address string) map[string]string {
	return map[string]string{
		"devices/counter.yaml": `
apiVersion: iot.phz/v1
kind: Device
metadata:
  name: counter-01
  labels: {model: counter}
spec:
  protocol: modbus
  address: "` + address + `"
  options: {timeout: 1s}
`,
		"workloads/read.yaml": `
apiVersion: modbus.iot.phz/v1
kind: ReadInputRegister
metadata:
  name: read
  labels: {action: read}
deviceSelector:
  matchLabels: {model: counter}
inputs:
  params:
    address: {type: integer, minimum: 0, default: 0}
spec:
  start: {{ .Params.address }}
  quantity: 1
  type: uint16
`,
		"services/api.json": `{"paths": {"/read": {"get": {"spec": {"selector": {"matchLabels": {"action": "read"}}}}}}}`,
	}
}

func load(files map[string]string) (*Engine, error) {
	return loadWith(files, nil)
}

func loadWith(files map[string]string, adjust func(*Options)) (*Engine, error) {
	tree := fstest.MapFS{}
	for name, content := range files {
		tree[name] = &fstest.MapFile{Data: []byte(content)}
	}
	sub := func(folder string) fstest.MapFS {
		part := fstest.MapFS{}
		for name, file := range tree {
			if strings.HasPrefix(name, folder+"/") {
				part[strings.TrimPrefix(name, folder+"/")] = file
			}
		}
		return part
	}
	options := Options{
		Schemas:    os.DirFS("../spec/schemas"),
		Bindings:   os.DirFS("../spec/protocols"),
		Values:     sub("values"),
		ConfigMaps: sub("configmap"),
		Secrets:    sub("secrets"),
		Devices:    sub("devices"),
		Workloads:  sub("workloads"),
		Services:   sub("services"),
		Jobs:       sub("jobs"),
		Simulators: sub("simulators"),
	}
	if adjust != nil {
		adjust(&options)
	}
	return Load(options)
}

func TestLoadAndExecute(t *testing.T) {
	device, err := simulators.NewModbus("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	device.SetInput(5, 77)

	agent, err := load(manifests(device.Addr()))
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	result, err := agent.Execute(context.Background(), agent.Services[0].Workload, Request{Method: "GET", Params: map[string]interface{}{"address": "5"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Output != uint16(77) || result.Device != "counter-01" {
		t.Errorf("got %#v", result)
	}
}

// Every one of these mistakes must stop the agent at startup, with a
// message that names the file and the problem.
func TestBadManifestsFailAtStartup(t *testing.T) {
	cases := []struct {
		name   string
		change func(files map[string]string)
		want   string // part of the error message
	}{
		{"old service format", func(f map[string]string) {
			f["services/api.json"] = `{"paths": {"/read": {"get": {"spec": {"matchLabel": "read.yaml"}}}}}`
		}, "spec.selector.matchLabels"},
		{"service selects nothing", func(f map[string]string) {
			f["services/api.json"] = strings.Replace(f["services/api.json"], `"read"`, `"reed"`, 1)
		}, "no workload has the labels action=reed"},
		{"service selects two workloads", func(f map[string]string) {
			f["workloads/again.yaml"] = strings.Replace(f["workloads/read.yaml"], "name: read", "name: again", 1)
		}, "a route needs exactly one"},
		{"old workload format", func(f map[string]string) {
			f["workloads/read.yaml"] = "apiVersion: v1\nprotocol: Modbus\nKind: ReadCoil\nspec:\n  start: 0\n"
		}, `unknown field "protocol"`},
		{"template above spec", func(f map[string]string) {
			f["workloads/read.yaml"] = strings.Replace(f["workloads/read.yaml"], "name: read", "name: {{ .Params.name }}", 1)
		}, "only allowed from \"spec:\" down"},
		{"unknown protocol", func(f map[string]string) {
			f["workloads/read.yaml"] = strings.Replace(f["workloads/read.yaml"], "modbus.iot.phz", "zigbee.iot.phz", 1)
		}, `no driver for protocol "zigbee"`},
		{"unknown kind", func(f map[string]string) {
			f["workloads/read.yaml"] = strings.Replace(f["workloads/read.yaml"], "kind: ReadInputRegister", "kind: ReadRegister", 1)
		}, `has no kind "ReadRegister"`},
		{"template syntax error", func(f map[string]string) {
			f["workloads/read.yaml"] = strings.Replace(f["workloads/read.yaml"], "{{ .Params.address }}", "{{ .Params.address", 1)
		}, "workload read.yaml"},
		{"no device for the workload", func(f map[string]string) {
			f["workloads/read.yaml"] = strings.Replace(f["workloads/read.yaml"], "{model: counter}", "{model: scale}", 1)
		}, "no modbus device matches deviceSelector {model=scale}"},
		{"default breaks its own rule", func(f map[string]string) {
			f["workloads/read.yaml"] = strings.Replace(f["workloads/read.yaml"], "default: 0", "default: -1", 1)
		}, "default value breaks its own rule"},
		{"misspelled device option", func(f map[string]string) {
			f["devices/counter.yaml"] = strings.Replace(f["devices/counter.yaml"], "timeout: 1s", "timeOut: 1s", 1)
		}, "unknown option(s) timeOut"},
		{"device without address", func(f map[string]string) {
			f["devices/counter.yaml"] = strings.Replace(f["devices/counter.yaml"], "address:", "adress:", 1)
		}, "address is required"},
		{"device uses a missing ConfigMap", func(f map[string]string) {
			f["devices/counter.yaml"] = strings.Replace(f["devices/counter.yaml"], "timeout: 1s", "timeout: {{ .ConfigMap.counter.timeout }}", 1)
		}, `map has no entry for key "counter"`},
		{"two devices with one name", func(f map[string]string) {
			f["devices/copy.yaml"] = f["devices/counter.yaml"]
		}, `Device "counter-01" is already defined`},
		{"secret that is not base64", func(f map[string]string) {
			f["secrets/s.yaml"] = "apiVersion: v1\nkind: Secret\nmetadata: {name: s}\ndata: {password: not base64!}\n"
		}, "is not valid base64"},
	}
	for _, test := range cases {
		files := manifests("127.0.0.1:1")
		test.change(files)
		agent, err := load(files)
		if err == nil {
			agent.Close()
			t.Errorf("%s: the manifests loaded, want an error containing %q", test.name, test.want)
			continue
		}
		if !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error %q does not contain %q", test.name, err, test.want)
		}
		if strings.Contains(err.Error(), "not base64!") {
			t.Errorf("%s: the error message repeats a secret value: %q", test.name, err)
		}
	}
}

func TestSeveralDevicesNeedAName(t *testing.T) {
	first, _ := simulators.NewModbus("127.0.0.1:0")
	second, _ := simulators.NewModbus("127.0.0.1:0")
	defer first.Close()
	defer second.Close()
	first.SetInput(0, 1)
	second.SetInput(0, 2)

	files := manifests(first.Addr())
	files["devices/second.yaml"] = strings.NewReplacer("counter-01", "counter-02", first.Addr(), second.Addr()).Replace(files["devices/counter.yaml"])
	agent, err := load(files)
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	workload := agent.Services[0].Workload

	_, err = agent.Execute(context.Background(), workload, Request{})
	var inputErr *InputError
	if !errors.As(err, &inputErr) || !strings.Contains(err.Error(), "counter-01, counter-02") {
		t.Errorf("without a device name: got %v", err)
	}
	for name, want := range map[string]uint16{"counter-01": 1, "counter-02": 2} {
		result, err := agent.Execute(context.Background(), workload, Request{Device: name})
		if err != nil || result.Output != want {
			t.Errorf("%s: got %#v, %v", name, result, err)
		}
	}
	_, err = agent.Execute(context.Background(), workload, Request{Device: "counter-03"})
	var notFound *NotFoundError
	if !errors.As(err, &notFound) {
		t.Errorf("unknown device: got %v", err)
	}
}

// A manifest that renders something its schema rejects is reported as the
// manifest's fault, and nothing is sent to the device.
func TestInvalidRenderIsCaught(t *testing.T) {
	files := manifests("127.0.0.1:1")
	files["workloads/read.yaml"] = strings.Replace(files["workloads/read.yaml"], "quantity: 1", "quantity: 1\n  colour: red", 1)
	agent, err := load(files)
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	_, err = agent.Execute(context.Background(), agent.Services[0].Workload, Request{})
	var manifestErr *ManifestError
	if !errors.As(err, &manifestErr) || !strings.Contains(strings.Join(manifestErr.Details, " "), "colour") {
		t.Errorf("got %v (%T)", err, err)
	}
}
