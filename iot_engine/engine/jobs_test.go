package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"iot_engine/pistons"
	"iot_engine/simulators"
)

// sink collects what a job posts to it.
type sink struct {
	*httptest.Server
	lock   sync.Mutex
	bodies []map[string]interface{}
}

func newSink() *sink {
	collected := &sink{}
	collected.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		json.Unmarshal(raw, &body)
		collected.lock.Lock()
		collected.bodies = append(collected.bodies, body)
		collected.lock.Unlock()
	}))
	return collected
}

func (s *sink) wait(t *testing.T, count int) []map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s.lock.Lock()
		if len(s.bodies) >= count {
			bodies := append([]map[string]interface{}{}, s.bodies...)
			s.lock.Unlock()
			return bodies
		}
		s.lock.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the sink received fewer than %d posts", count)
	return nil
}

func webhookManifests(files map[string]string, address string) {
	files["devices/webhook.yaml"] = `
apiVersion: iot.phz/v1
kind: Device
metadata:
  name: webhook
  labels: {role: sink}
spec:
  protocol: http
  address: "` + address + `"
`
	files["workloads/post.yaml"] = `
apiVersion: http.iot.phz/v1
kind: Post
metadata:
  name: post-reading
  labels: {action: post-reading}
deviceSelector:
  matchLabels: {role: sink}
spec:
  path: /readings
  body:
    from: {{ .Data.device | toJson }}
    value: {{ .Data.output | toJson }}
`
}

// A scheduled job reads every matching device and posts each result on.
func TestScheduledJob(t *testing.T) {
	first, _ := simulators.NewModbus("127.0.0.1:0")
	second, _ := simulators.NewModbus("127.0.0.1:0")
	defer first.Close()
	defer second.Close()
	first.SetInput(0, 11)
	second.SetInput(0, 22)
	collected := newSink()
	defer collected.Close()

	files := manifests(first.Addr())
	files["devices/second.yaml"] = strings.NewReplacer("counter-01", "counter-02", first.Addr(), second.Addr()).Replace(files["devices/counter.yaml"])
	webhookManifests(files, strings.TrimPrefix(collected.URL, "http://"))
	files["jobs/poll.yaml"] = `
apiVersion: iot.phz/v1
kind: Job
metadata:
  name: poll
spec:
  trigger:
    every: 50ms
  pipeline:
    - selector: {matchLabels: {action: read}}
    - selector: {matchLabels: {action: post-reading}}
`
	agent, err := load(files)
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	agent.StartJobs()

	seen := map[string]float64{}
	for _, body := range collected.wait(t, 4) {
		seen[body["from"].(string)] = body["value"].(float64)
	}
	if seen["counter-01"] != 11 || seen["counter-02"] != 22 {
		t.Errorf("posted readings: %v", seen)
	}
	status := agent.Jobs[0].Status()
	if status.Runs < 4 || status.Failures != 0 || status.Trigger != "every 50ms" {
		t.Errorf("job status: %+v", status)
	}
	for _, device := range agent.Devices {
		if state := device.Status().State; state != "up" {
			t.Errorf("device %s: state %q, want up", device.Name, state)
		}
	}
}

// A failing step is counted and reported, and the job keeps running.
func TestJobSurvivesFailures(t *testing.T) {
	device, _ := simulators.NewModbus("127.0.0.1:0")
	address := device.Addr()
	device.Close() // the device is down
	collected := newSink()
	defer collected.Close()

	files := manifests(address)
	webhookManifests(files, strings.TrimPrefix(collected.URL, "http://"))
	files["jobs/poll.yaml"] = `
apiVersion: iot.phz/v1
kind: Job
metadata: {name: poll}
spec:
  trigger: {every: 30ms}
  pipeline:
    - selector: {matchLabels: {action: read}}
    - selector: {matchLabels: {action: post-reading}}
`
	agent, err := load(files)
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	agent.StartJobs()

	deadline := time.Now().Add(5 * time.Second)
	for agent.Jobs[0].Status().Failures < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	status := agent.Jobs[0].Status()
	if status.Failures < 2 || !strings.Contains(status.LastError, "step 1 (read)") {
		t.Errorf("job status: %+v", status)
	}
	if state := agent.Devices[0].Status().State; state != "down" {
		t.Errorf("device state %q, want down", state)
	}
	if len(collected.bodies) != 0 {
		t.Error("nothing should be posted when the read fails")
	}
}

// ticker is a driver whose devices push messages: the smallest possible
// stream driver.
type ticker struct{ feed chan map[string]interface{} }

func (ticker) Protocol() string                            { return "ticker" }
func (ticker) Kinds() []string                             { return nil }
func (ticker) StreamKinds() []string                       { return []string{"Listen"} }
func (t ticker) Open(pistons.Device) (pistons.Conn, error) { return tickerConn{t.feed}, nil }

type tickerConn struct{ feed chan map[string]interface{} }

func (tickerConn) Execute(context.Context, pistons.Call) (interface{}, error) { return nil, nil }
func (tickerConn) Close() error                                               { return nil }
func (c tickerConn) Subscribe(ctx context.Context, call pistons.Call, deliver func(map[string]interface{})) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case message := <-c.feed:
			message["channel"] = call.Spec["channel"]
			deliver(message)
		}
	}
}

// A subscription triggers the pipeline once per message.
func TestSubscriptionJob(t *testing.T) {
	collected := newSink()
	defer collected.Close()
	feed := make(chan map[string]interface{}, 8)
	drivers := pistons.NewRegistry()
	drivers.Add(ticker{feed})

	files := map[string]string{
		"devices/feed.yaml": `
apiVersion: iot.phz/v1
kind: Device
metadata: {name: feed-01, labels: {role: feed}}
spec: {protocol: ticker, address: "nowhere:0"}
`,
		"workloads/listen.yaml": `
apiVersion: ticker.iot.phz/v1
kind: Listen
metadata:
  name: listen
  labels: {action: listen}
spec:
  channel: {{ .Params.channel }}
`,
		"jobs/forward.yaml": `
apiVersion: iot.phz/v1
kind: Job
metadata: {name: forward}
spec:
  trigger:
    subscribe:
      selector: {matchLabels: {action: listen}}
      params: {channel: alarms}
  pipeline:
    - selector: {matchLabels: {action: post-reading}}
`,
	}
	webhookManifests(files, strings.TrimPrefix(collected.URL, "http://"))
	agent, err := loadWith(files, func(options *Options) {
		options.Drivers = drivers
		options.KindSchemas = []KindSchema{{APIVersion: "ticker.iot.phz/v1", Kind: "Listen", Schema: map[string]interface{}{"type": "object"}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	agent.StartJobs()

	feed <- map[string]interface{}{"level": "high"}
	feed <- map[string]interface{}{"level": "low"}
	bodies := collected.wait(t, 2)
	first := bodies[0]["value"].(map[string]interface{})
	if bodies[0]["from"] != "feed-01" || first["level"] != "high" || first["channel"] != "alarms" {
		t.Errorf("first post: %v", bodies[0])
	}
	if second := bodies[1]["value"].(map[string]interface{}); second["level"] != "low" {
		t.Errorf("second post: %v", bodies[1])
	}
}

func TestBadJobsFailAtStartup(t *testing.T) {
	cases := []struct{ name, job, want string }{
		{"two triggers", "trigger: {every: 1s, cron: \"* * * * *\"}\n  pipeline: [{selector: {matchLabels: {action: read}}}]", "trigger"},
		{"bad interval", "trigger: {every: soon}\n  pipeline: [{selector: {matchLabels: {action: read}}}]", "is not a duration"},
		{"bad cron", "trigger: {cron: \"every day\"}\n  pipeline: [{selector: {matchLabels: {action: read}}}]", "spec.trigger.cron"},
		{"unknown workload", "trigger: {every: 1s}\n  pipeline: [{selector: {matchLabels: {action: nope}}}]", "match 0 workloads"},
		{"empty pipeline", "trigger: {every: 1s}\n  pipeline: []", "pipeline"},
		{"subscribe to a non-stream", "trigger: {subscribe: {selector: {matchLabels: {action: read}}}}\n  pipeline: [{selector: {matchLabels: {action: read}}}]", "is not a subscription"},
		{"unknown device", "trigger: {every: 1s}\n  pipeline: [{selector: {matchLabels: {action: read}}, device: nope}]", `no device named "nope"`},
	}
	for _, test := range cases {
		files := manifests("127.0.0.1:1")
		files["jobs/job.yaml"] = "apiVersion: iot.phz/v1\nkind: Job\nmetadata: {name: j}\nspec:\n  " + test.job + "\n"
		agent, err := load(files)
		if err == nil {
			agent.Close()
			t.Errorf("%s: the job loaded, want an error containing %q", test.name, test.want)
		} else if !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error %q does not contain %q", test.name, err, test.want)
		}
	}
}
