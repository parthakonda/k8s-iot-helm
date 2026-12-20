package pistons

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestHTTP(t *testing.T) {
	var seen *http.Request
	var seenBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r
		raw, _ := io.ReadAll(r.Body)
		seenBody = string(raw)
		switch r.URL.Path {
		case "/api/status":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]interface{}{"state": "idle", "count": 3})
		case "/api/text":
			io.WriteString(w, "ready\n")
		case "/api/readings":
			w.WriteHeader(http.StatusCreated)
		case "/api/missing":
			http.NotFound(w, r)
		case "/api/redirect":
			http.Redirect(w, r, "http://example.invalid/elsewhere", http.StatusFound)
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	driver, found := Lookup("http")
	if !found {
		t.Fatal("http driver is not registered")
	}
	conn, err := driver.Open(Device{Name: "gateway", Protocol: "http", Address: strings.TrimPrefix(server.URL, "http://"), Options: map[string]interface{}{
		"basePath": "/api/", "token": "s3cret", "headers": map[string]interface{}{"X-Site": "lab-1"}, "timeout": "2s",
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	// JSON answers come back parsed; query, headers and the token are sent.
	got := run(t, conn, "Get", map[string]interface{}{"path": "/status", "query": map[string]interface{}{"unit": "g", "n": 2.0}})
	if !reflect.DeepEqual(got, map[string]interface{}{"state": "idle", "count": 3.0}) {
		t.Errorf("GET /status: got %#v", got)
	}
	if seen.URL.Query().Get("unit") != "g" || seen.URL.Query().Get("n") != "2" {
		t.Errorf("query: %q", seen.URL.RawQuery)
	}
	if seen.Header.Get("Authorization") != "Bearer s3cret" || seen.Header.Get("X-Site") != "lab-1" {
		t.Errorf("headers: %v", seen.Header)
	}
	if got := run(t, conn, "Get", map[string]interface{}{"path": "/text"}); got != "ready\n" {
		t.Errorf("GET /text: got %#v", got)
	}

	// Maps are posted as JSON; an empty answer is nil.
	got = run(t, conn, "Post", map[string]interface{}{"path": "/readings", "body": map[string]interface{}{"weight": 12.5}})
	if got != nil || seen.Method != "POST" || seen.Header.Get("Content-Type") != "application/json" || seenBody != `{"weight":12.5}` {
		t.Errorf("POST: got %#v, method %s, type %q, body %q", got, seen.Method, seen.Header.Get("Content-Type"), seenBody)
	}

	execute := func(kind string, spec map[string]interface{}) error {
		_, err := conn.Execute(context.Background(), Call{Kind: kind, Spec: spec})
		return err
	}
	var notFound *NotFoundError
	if err := execute("Get", map[string]interface{}{"path": "/missing"}); !errors.As(err, &notFound) {
		t.Errorf("404: want NotFoundError, got %v", err)
	}
	var deviceErr *DeviceError
	if err := execute("Delete", map[string]interface{}{"path": "/broken"}); !errors.As(err, &deviceErr) || !strings.Contains(err.Error(), "500") {
		t.Errorf("500: want DeviceError naming the status, got %v", err)
	}
	// A redirect is not followed: it could lead away from the device.
	if err := execute("Get", map[string]interface{}{"path": "/redirect"}); !errors.As(err, &deviceErr) {
		t.Errorf("redirect: want DeviceError, got %v", err)
	}
	var callErr *CallError
	if err := execute("Get", map[string]interface{}{"path": "http://example.invalid/"}); !errors.As(err, &callErr) {
		t.Errorf("absolute URL as path: want CallError, got %v", err)
	}
}
