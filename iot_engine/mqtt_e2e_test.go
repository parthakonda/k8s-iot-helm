package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"iot_engine/simulators"
)

// The whole chain with a real broker: a scheduled job reads a simulated
// counter and publishes the reading over MQTT; a second job is subscribed
// to that topic and posts every message to an HTTP endpoint.
//
//	counter --read--> job --publish--> mosquitto --subscribe--> job --POST--> collector
//
// It needs the mosquitto broker and the plugins folder next to iot_engine,
// and is skipped without them.
func TestJobsOverMQTT(t *testing.T) {
	mosquitto, err := exec.LookPath("mosquitto")
	if err != nil {
		for _, candidate := range []string{"/usr/sbin/mosquitto", "/usr/local/sbin/mosquitto"} {
			if _, statErr := os.Stat(candidate); statErr == nil {
				mosquitto, err = candidate, nil
			}
		}
	}
	if err != nil {
		t.Skip("mosquitto is not installed")
	}
	if _, err := os.Stat("../plugins/mqtt/main.go"); err != nil {
		t.Skip("the plugins folder is not next to iot_engine")
	}

	// A broker on a free port.
	probe, _ := net.Listen("tcp", "127.0.0.1:0")
	brokerAddress := probe.Addr().String()
	probe.Close()
	_, brokerPort, _ := net.SplitHostPort(brokerAddress)
	broker := exec.Command(mosquitto, "-p", brokerPort)
	if err := broker.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { broker.Process.Kill(); broker.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if conn, err := net.Dial("tcp", brokerAddress); err == nil {
			conn.Close()
			break
		}
	}

	// The MQTT driver, built and installed as a plugin.
	plugins := t.TempDir()
	pluginDir := filepath.Join(plugins, "mqtt-driver")
	os.MkdirAll(pluginDir, 0o755)
	build := exec.Command("go", "build", "-o", filepath.Join(pluginDir, "mqtt-driver"), "./mqtt")
	build.Dir = "../plugins"
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building the MQTT driver: %v\n%s", err, output)
	}
	manifest, _ := os.ReadFile("../plugins/mqtt/package.yaml")
	os.WriteFile(filepath.Join(pluginDir, "package.yaml"), manifest, 0o644)

	collector, err := simulators.Start("http", "127.0.0.1:0", map[string]interface{}{
		"routes": []interface{}{map[string]interface{}{"method": "POST", "path": "/readings", "status": 201.0}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()

	files := tenantFiles("lab", "lab-key", "SN-MQTT-1")
	files["lab/devices/more.yaml"] = fmt.Sprintf(`
apiVersion: iot.phz/v1
kind: Device
metadata: {name: broker, labels: {role: broker}}
spec:
  protocol: mqtt
  address: %q
  options: {clientId: agent-publisher, timeout: 3s}
---
apiVersion: iot.phz/v1
kind: Device
metadata: {name: broker-in, labels: {role: broker-in}}
spec:
  protocol: mqtt
  address: %q
  options: {clientId: agent-subscriber, timeout: 3s}
---
apiVersion: iot.phz/v1
kind: Device
metadata: {name: collector, labels: {role: collector}}
spec:
  protocol: http
  address: %q
`, brokerAddress, brokerAddress, collector.Addr())
	files["lab/workloads/publish.yaml"] = `
apiVersion: mqtt.iot.phz/v1
kind: Publish
metadata: {name: publish-reading, labels: {action: publish-reading}}
deviceSelector:
  matchLabels: {role: broker}
spec:
  topic: lab/{{ .Data.device }}/serial
  qos: 1
  payload:
    device: {{ .Data.device | toJson }}
    serial: {{ .Data.output | toJson }}
`
	files["lab/workloads/listen.yaml"] = `
apiVersion: mqtt.iot.phz/v1
kind: Subscribe
metadata: {name: listen-readings, labels: {action: listen-readings}}
deviceSelector:
  matchLabels: {role: broker-in}
spec:
  topic: lab/+/serial
  qos: 1
`
	files["lab/workloads/forward.yaml"] = `
apiVersion: http.iot.phz/v1
kind: Post
metadata: {name: forward, labels: {action: forward}}
deviceSelector:
  matchLabels: {role: collector}
spec:
  path: /readings
  body:
    topic: {{ .Data.output.topic | toJson }}
    reading: {{ .Data.output.payload | toJson }}
`
	files["lab/jobs/jobs.yaml"] = `
apiVersion: iot.phz/v1
kind: Job
metadata: {name: publish-serial}
spec:
  trigger: {every: 100ms}
  pipeline:
    - selector: {matchLabels: {action: serial}}
    - selector: {matchLabels: {action: publish-reading}}
---
apiVersion: iot.phz/v1
kind: Job
metadata: {name: forward-readings}
spec:
  trigger:
    subscribe:
      selector: {matchLabels: {action: listen-readings}}
  pipeline:
    - selector: {matchLabels: {action: forward}}
`
	f := newFleet(t, files, plugins)

	received := collector.(*simulators.HTTP)
	deadline := time.Now().Add(15 * time.Second)
	for len(received.Requests()) < 2 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	requests := received.Requests()
	if len(requests) < 2 {
		_, status, raw := f.do("GET", "/-/status", adminToken)
		_ = status
		t.Fatalf("the collector received %d readings; status: %s", len(requests), raw)
	}
	body := requests[0].Body
	for _, want := range []string{`"topic":"lab/counter-01/serial"`, `"serial":"SN-MQTT-1"`, `"device":"counter-01"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the forwarded reading %s lacks %s", body, want)
		}
	}

	// Both jobs show up healthy in the tenant's status.
	_, status, raw := f.do("GET", "/t/lab/-/status", "lab-key")
	jobs := status["jobs"].([]interface{})
	if len(jobs) != 2 {
		t.Fatalf("jobs: %s", raw)
	}
	for _, entry := range jobs {
		job := entry.(map[string]interface{})
		if job["runs"].(float64) < 1 || job["failures"].(float64) != 0 {
			t.Errorf("job %v: %v", job["name"], job)
		}
	}
	if !strings.Contains(raw, `"trigger":"subscribe listen-readings"`) {
		t.Errorf("the subscription job's trigger is missing from %s", raw)
	}
}
