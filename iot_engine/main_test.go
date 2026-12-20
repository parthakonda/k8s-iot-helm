package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"

	"iot_engine/api/router"
	"iot_engine/engine"
	"iot_engine/simulators"
)

// These tests run the real sample manifests (userspec/) against simulated
// devices, through the HTTP API.

type bench struct {
	t       *testing.T
	lasair  *simulators.Modbus
	balance *simulators.Telnet
	handler http.Handler
}

// slowBalance makes the simulated balance take this long (in nanoseconds)
// to answer.
var slowBalance atomic.Int64

func balanceReplies(command string) (string, bool) {
	time.Sleep(time.Duration(slowBalance.Load()))
	switch command {
	case "@":
		return `I4 A "B123456789"`, true
	case "I1":
		return `I1 A "01" "2.30" "2.22" "2.33" "2.20"`, true
	case "I2":
		return `I2 A "XS204 220.0090 g"`, true
	case "SI":
		return "S D      12.3456 g", true
	}
	if strings.HasPrefix(command, "D ") {
		return "D A", true
	}
	return "ES", true
}

func newBench(t *testing.T) *bench {
	t.Helper()
	gin.SetMode(gin.TestMode)
	lasair, err := simulators.NewModbus("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lasair.Close)
	lasair.SetInputString(204, 7, "SN12345")
	lasair.SetInputString(2, 8, "Lasair III 310C")
	lasair.SetInputString(248, 23, "Clean room: A #1")
	lasair.SetInput(200, 14, 11, 2025)
	lasair.SetInput(222, 0x0000, 0x011B)

	balance, err := simulators.NewTelnet("127.0.0.1:0", balanceReplies)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(balance.Close)

	setAddress := func(hostVar, portVar, address string) {
		host, port, _ := net.SplitHostPort(address)
		t.Setenv(hostVar, host)
		t.Setenv(portVar, port)
	}
	setAddress("ModbusIp", "ModbusPort", lasair.Addr())
	setAddress("TelnetIp", "TelnetPort", balance.Addr())
	if address := os.Getenv("IOT_TEST_DB_ADDR"); address != "" {
		setAddress("DBHost", "DBPort", address)
		t.Setenv("DBName", os.Getenv("IOT_TEST_DB_NAME"))
		t.Setenv("DBUser", os.Getenv("IOT_TEST_DB_USER"))
		t.Setenv("DBPassword", os.Getenv("IOT_TEST_DB_PASSWORD"))
	} else {
		setAddress("DBHost", "DBPort", "127.0.0.1:1") // nothing listens here
	}

	agent, err := engine.Load(engine.Options{
		Schemas:    folder("", "spec/schemas"),
		Bindings:   folder("", "spec/protocols"),
		Services:   os.DirFS("userspec/services"),
		Workloads:  os.DirFS("userspec/workloads"),
		Devices:    os.DirFS("userspec/devices"),
		ConfigMaps: os.DirFS("userspec/configmap"),
		Secrets:    os.DirFS("userspec/secrets"),
		Values:     os.DirFS("userspec/values"),
	})
	if err != nil {
		t.Fatalf("the sample manifests do not load: %v", err)
	}
	t.Cleanup(agent.Close)
	return &bench{t: t, lasair: lasair, balance: balance, handler: router.ExtendedRouter(agent)}
}

type reply struct {
	Status int
	Header http.Header
	Body   struct {
		Device string        `json:"device"`
		Output interface{}   `json:"output"`
		Steps  []interface{} `json:"steps"`
		Error  *struct {
			Message string   `json:"message"`
			Details []string `json:"details"`
		} `json:"error"`
	}
	Raw string
}

func (b *bench) call(method, path string, body interface{}) reply {
	b.t.Helper()
	var payload bytes.Buffer
	if body != nil {
		if text, isText := body.(string); isText {
			payload.WriteString(text)
		} else if err := json.NewEncoder(&payload).Encode(body); err != nil {
			b.t.Fatal(err)
		}
	}
	recorder := httptest.NewRecorder()
	b.handler.ServeHTTP(recorder, httptest.NewRequest(method, path, &payload))
	result := reply{Status: recorder.Code, Header: recorder.Header(), Raw: recorder.Body.String()}
	if err := json.Unmarshal(recorder.Body.Bytes(), &result.Body); err != nil {
		b.t.Fatalf("%s %s: response is not JSON: %q", method, path, result.Raw)
	}
	return result
}

// ok calls a route and fails the test unless it answers 200.
func (b *bench) ok(method, path string, body interface{}) reply {
	b.t.Helper()
	result := b.call(method, path, body)
	if result.Status != http.StatusOK {
		b.t.Fatalf("%s %s: status %d, body %s", method, path, result.Status, result.Raw)
	}
	return result
}

// fails calls a route and fails the test unless it answers with the status.
func (b *bench) fails(status int, method, path string, body interface{}) reply {
	b.t.Helper()
	result := b.call(method, path, body)
	if result.Status != status || result.Body.Error == nil || result.Body.Error.Message == "" {
		b.t.Fatalf("%s %s: want status %d with an error message, got %d, body %s", method, path, status, result.Status, result.Raw)
	}
	return result
}

func TestModbusRoutes(t *testing.T) {
	b := newBench(t)

	result := b.ok("GET", "/v1/sample-data", nil)
	want := map[string]interface{}{"deviceInfo": map[string]interface{}{
		"serialnumber":    "SN12345",
		"productname":     "Lasair III 310C",
		"locationname":    "Clean room: A #1", // ": " and "#" would break unquoted YAML
		"calibrationdate": "2025-11-14",
		"flowrate":        float64(283),
	}}
	if !reflect.DeepEqual(result.Body.Output, want) {
		t.Errorf("sample-data: got %#v", result.Body.Output)
	}
	if result.Body.Device != "lasair-01" {
		t.Errorf("device: got %q", result.Body.Device)
	}
	if result.Header.Get("X-Request-Id") == "" {
		t.Error("X-Request-Id header is missing")
	}

	// The same workload, with the device named in the path.
	named := b.ok("GET", "/api/v1/devices/lasair-01/sample-data", nil)
	if !reflect.DeepEqual(named.Body.Output, want) {
		t.Errorf("sample-data by device: got %#v", named.Body.Output)
	}
	b.fails(http.StatusNotFound, "GET", "/api/v1/devices/lasair-99/sample-data", nil)

	// Typed reads, with defaults and validation of the query string.
	if got := b.ok("GET", "/v1/read-input-register?address=222&count=2&type=uint32", nil).Body.Output; got != float64(283) {
		t.Errorf("uint32 read: got %#v", got)
	}
	if got := b.ok("GET", "/v1/read-input-register?address=204&count=7", nil).Body.Output; got != "SN12345" {
		t.Errorf("string read: got %#v", got)
	}
	b.fails(http.StatusBadRequest, "GET", "/v1/read-input-register?address=abc", nil)
	b.fails(http.StatusBadRequest, "GET", "/v1/read-input-register?address=70000", nil)
	b.fails(http.StatusBadRequest, "GET", "/v1/read-input-register?type=decimal", nil)
	b.fails(http.StatusUnprocessableEntity, "GET", "/v1/read-input-register?count=3&type=uint32", nil)

	// Writes reach the device and can be read back.
	b.ok("POST", "/v1/write-holding-register", map[string]interface{}{"address": 2, "value": 1234})
	if b.lasair.Holding(2) != 1234 {
		t.Errorf("holding register 2 = %d", b.lasair.Holding(2))
	}
	if got := b.ok("GET", "/v1/read-holding-register?address=2&type=uint16", nil).Body.Output; got != float64(1234) {
		t.Errorf("read back: got %#v", got)
	}
	b.ok("POST", "/v1/write-coil", map[string]interface{}{"address": 8, "value": 1})
	if got := b.ok("GET", "/v1/read-coil?address=8", nil).Body.Output; got != true {
		t.Errorf("coil 8: got %#v", got)
	}
	b.fails(http.StatusBadRequest, "POST", "/v1/write-coil", map[string]interface{}{"address": 8})
	b.fails(http.StatusBadRequest, "POST", "/v1/write-holding-register", map[string]interface{}{"address": 2, "value": 70000})
	b.fails(http.StatusBadRequest, "POST", "/v1/write-coil", `{"address": 8,`)
}

func TestStartAndStopSample(t *testing.T) {
	b := newBench(t)
	b.lasair.SetCoil(8, true)

	// By time: every step is written, in order.
	result := b.ok("POST", "/v1/start-sample", map[string]interface{}{
		"sampleperiod": "00:01:00", "holdtime": "00:00:05", "delaytime": "00:00:10", "repeatcount": 3,
	})
	if result.Body.Output != "Sample Started" || len(result.Body.Steps) != 6 {
		t.Fatalf("start-sample: %s", result.Raw)
	}
	for register, want := range map[uint16]uint16{2: 60, 3: 10, 4: 3, 5: 5} {
		if got := b.lasair.Holding(register); got != want {
			t.Errorf("holding register %d = %d, want %d", register, got, want)
		}
	}
	if b.lasair.Coil(8) || !b.lasair.Coil(0) {
		t.Errorf("coils: volume mode %v (want off), collecting %v (want on)", b.lasair.Coil(8), b.lasair.Coil(0))
	}

	// By volume: 28.3168 L is one cubic foot, stored as 100.
	b.ok("POST", "/v1/start-sample", map[string]interface{}{
		"sampleperiod": "00:01:00", "holdtime": "00:00:05", "delaytime": "00:00:10", "repeatcount": 1,
		"volume": 28.3168, "volumeunits": "L",
	})
	if got := b.lasair.Holding(2); got != 100 || !b.lasair.Coil(8) {
		t.Errorf("by volume: register 2 = %d (want 100), volume mode %v (want on)", got, b.lasair.Coil(8))
	}

	// Missing or malformed input is refused before anything is written.
	b.lasair.SetHolding(2, 7)
	bad := b.fails(http.StatusBadRequest, "POST", "/v1/start-sample", map[string]interface{}{"sampleperiod": "one minute", "volumeunits": "gallons"})
	if len(bad.Body.Error.Details) < 4 {
		t.Errorf("want one detail per problem, got %v", bad.Body.Error.Details)
	}
	if b.lasair.Holding(2) != 7 {
		t.Error("a refused request must not write to the device")
	}

	b.ok("GET", "/v1/stop-sample", nil)
	if b.lasair.Coil(0) {
		t.Error("stop-sample should switch coil 0 off")
	}
}

func TestTelnetRoutes(t *testing.T) {
	b := newBench(t)

	if got := b.ok("GET", "/api/v1/balance/level-and-capacity", nil).Body.Output; got != `I2 A "XS204 220.0090 g"` {
		t.Errorf("level-and-capacity: got %#v", got)
	}
	if got := b.ok("GET", "/api/v1/balance/sample", nil).Body.Output; got != "S D      12.3456 g" {
		t.Errorf("sample: got %#v", got)
	}
	b.ok("POST", "/api/v1/balance/write-text-to-display", map[string]interface{}{"message": "HELLO"})
	b.ok("GET", "/api/v1/balance/cancel", nil)
	// A Write returns as soon as the command is sent, so give the balance a
	// moment to take it in.
	want := []string{"@", "I2", "SI", `D "HELLO"`, "@"}
	deadline := time.Now().Add(2 * time.Second)
	for !reflect.DeepEqual(b.balance.Received(), want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := b.balance.Received(); !reflect.DeepEqual(got, want) {
		t.Errorf("the balance received %#v", got)
	}

	// Text that could end the command early is refused.
	b.fails(http.StatusBadRequest, "POST", "/api/v1/balance/write-text-to-display", map[string]interface{}{"message": "A\" \r\n@"})
	b.fails(http.StatusBadRequest, "POST", "/api/v1/balance/write-text-to-display", nil)
}

// Many requests at once must not mix up their replies on the one socket.
func TestConcurrentRequestsDoNotInterleave(t *testing.T) {
	b := newBench(t)
	routes := map[string]string{
		"/api/v1/balance/level-and-version":  `I1 A "01" "2.30" "2.22" "2.33" "2.20"`,
		"/api/v1/balance/level-and-capacity": `I2 A "XS204 220.0090 g"`,
		"/api/v1/balance/sample":             "S D      12.3456 g",
	}
	var wait sync.WaitGroup
	failures := make(chan string, 100)
	for i := 0; i < 10; i++ {
		for path, want := range routes {
			wait.Add(1)
			go func(path, want string) {
				defer wait.Done()
				recorder := httptest.NewRecorder()
				b.handler.ServeHTTP(recorder, httptest.NewRequest("GET", path, nil))
				var body struct {
					Output string `json:"output"`
				}
				json.Unmarshal(recorder.Body.Bytes(), &body)
				if recorder.Code != http.StatusOK || body.Output != want {
					failures <- fmt.Sprintf("%s: status %d, body %s", path, recorder.Code, recorder.Body.String())
				}
			}(path, want)
		}
	}
	wait.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
}

func TestStaticRouteNeedsNoDevice(t *testing.T) {
	b := newBench(t)
	b.lasair.Close()
	b.balance.Close()

	result := b.ok("GET", "/v1/static", nil)
	output := result.Body.Output.(map[string]interface{})
	if output["name"] != "sample" || output["doesSupportBoolean"] != true {
		t.Errorf("static: %s", result.Raw)
	}
	if !reflect.DeepEqual(output["secretNames"], []interface{}{"databasecreds", "mysecret"}) {
		t.Errorf("secretNames: got %#v", output["secretNames"])
	}
	if strings.Contains(result.Raw, "linuxhint") {
		t.Error("a secret value leaked into the response")
	}
}

func TestDeviceDown(t *testing.T) {
	b := newBench(t)
	b.ok("GET", "/v1/read-coil", nil)

	// The devices go away: requests fail cleanly with 502...
	b.lasair.Close()
	b.balance.Close()
	b.fails(http.StatusBadGateway, "GET", "/v1/read-coil", nil)
	b.fails(http.StatusBadGateway, "GET", "/v1/sample-data", nil)
	b.fails(http.StatusBadGateway, "GET", "/api/v1/balance/sample", nil)
	// ...and routes that need no device keep working.
	b.ok("GET", "/v1/static", nil)
}

func TestDatabaseRoutes(t *testing.T) {
	b := newBench(t)
	address := os.Getenv("IOT_TEST_DB_ADDR")
	if address == "" {
		// No database: the route answers 502 and the agent stays up.
		b.fails(http.StatusBadGateway, "GET", "/api/v1/device-model", nil)
		return
	}
	host, port, _ := net.SplitHostPort(address)
	db, err := sql.Open("postgres", fmt.Sprintf("host=%s port=%s dbname=%s user=%s password=%s sslmode=disable",
		host, port, os.Getenv("IOT_TEST_DB_NAME"), os.Getenv("IOT_TEST_DB_USER"), os.Getenv("IOT_TEST_DB_PASSWORD")))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`DROP TABLE IF EXISTS device_model`,
		`CREATE TABLE device_model (id SERIAL PRIMARY KEY, name TEXT, picture_id BIGINT, parameter TEXT, description TEXT, sample_sop TEXT, flush_sop TEXT)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	defer db.Exec(`DROP TABLE device_model`)

	created := b.ok("POST", "/api/v1/device-model", map[string]interface{}{"name": "Lasair III", "picture_id": 7}).Body.Output.(map[string]interface{})
	id := fmt.Sprintf("%v", created["id"])
	// The body is checked against the OpenAPI schema of the route.
	b.fails(http.StatusBadRequest, "POST", "/api/v1/device-model", map[string]interface{}{"name": "x", "colour": "red"})

	listed := b.ok("GET", "/api/v1/device-model", nil).Body.Output.(map[string]interface{})
	if listed["total"] != float64(1) {
		t.Errorf("list: %#v", listed)
	}
	one := b.ok("GET", "/api/v1/device-model/"+id, nil).Body.Output.(map[string]interface{})
	if one["name"] != "Lasair III" {
		t.Errorf("read one: %#v", one)
	}
	updated := b.ok("PUT", "/api/v1/device-model/"+id, map[string]interface{}{"description": "particle counter"}).Body.Output.(map[string]interface{})
	if updated["description"] != "particle counter" || updated["name"] != "Lasair III" {
		t.Errorf("update: %#v", updated)
	}
	b.ok("DELETE", "/api/v1/device-model/"+id, nil)
	b.fails(http.StatusNotFound, "GET", "/api/v1/device-model/"+id, nil)
}

// A request waiting for a busy device gives up when its caller does.
func TestWaitingRequestCanBeCancelled(t *testing.T) {
	b := newBench(t)
	b.ok("GET", "/api/v1/balance/sample", nil) // connect first

	slowBalance.Store(int64(400 * time.Millisecond))
	defer slowBalance.Store(0)
	first := make(chan int)
	go func() {
		recorder := httptest.NewRecorder()
		b.handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/balance/sample", nil))
		first <- recorder.Code
	}()
	time.Sleep(100 * time.Millisecond) // the first request now holds the balance

	impatient, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	recorder := httptest.NewRecorder()
	b.handler.ServeHTTP(recorder, httptest.NewRequest("GET", "/api/v1/balance/level-and-capacity", nil).WithContext(impatient))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Errorf("waiting request: status %d, body %s", recorder.Code, recorder.Body.String())
	}
	if code := <-first; code != http.StatusOK {
		t.Errorf("the request holding the device: status %d", code)
	}
	for _, received := range b.balance.Received() {
		if received == "I2" {
			t.Error("the cancelled request must not reach the device")
		}
	}
}
