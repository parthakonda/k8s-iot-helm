package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

// gateway is a WebSocket server that answers {"ask": x} with {"answer": x}
// and can push messages to every client.
type gateway struct {
	*httptest.Server
	lock    sync.Mutex
	clients []*websocket.Conn
	headers http.Header
}

func startGateway(t *testing.T) *gateway {
	t.Helper()
	simulated := &gateway{}
	simulated.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		simulated.lock.Lock()
		simulated.clients = append(simulated.clients, socket)
		simulated.headers = r.Header.Clone()
		simulated.lock.Unlock()
		for {
			_, raw, err := socket.Read(context.Background())
			if err != nil {
				return
			}
			text := string(raw)
			switch {
			case strings.HasPrefix(text, `{"ask":`):
				socket.Write(context.Background(), websocket.MessageText, []byte(strings.Replace(text, `"ask"`, `"answer"`, 1)))
			case text == "version?":
				socket.Write(context.Background(), websocket.MessageText, []byte("v2.1"))
			}
		}
	}))
	t.Cleanup(simulated.Close)
	return simulated
}

func (g *gateway) push(text string) {
	g.lock.Lock()
	defer g.lock.Unlock()
	for _, client := range g.clients {
		client.Write(context.Background(), websocket.MessageText, []byte(text))
	}
}

func (g *gateway) drop() {
	g.lock.Lock()
	defer g.lock.Unlock()
	for _, client := range g.clients {
		client.CloseNow()
	}
	g.clients = nil
}

func TestSendRequestListen(t *testing.T) {
	simulated := startGateway(t)
	conn, err := driver{}.Open(iotsdk.Device{Name: "gw", Protocol: "websocket", Address: strings.TrimPrefix(simulated.URL, "http://"),
		Options: map[string]interface{}{"path": "/live", "token": "s3cret", "timeout": "2s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	run := func(kind string, message interface{}) (interface{}, error) {
		return conn.Execute(context.Background(), iotsdk.Call{Kind: kind, Spec: map[string]interface{}{"message": message}})
	}

	// Request: a map goes out as JSON, the answer comes back parsed.
	got, err := run("Request", map[string]interface{}{"ask": "temperature"})
	if err != nil || !reflect.DeepEqual(got, map[string]interface{}{"answer": "temperature"}) {
		t.Fatalf("Request: %#v, %v", got, err)
	}
	if got, err := run("Request", "version?"); err != nil || got != "v2.1" {
		t.Errorf("text Request: %#v, %v", got, err)
	}
	if simulated.headers.Get("Authorization") != "Bearer s3cret" {
		t.Errorf("the token was not sent: %v", simulated.headers)
	}
	if got, err := run("Send", "no answer expected"); err != nil || got != nil {
		t.Errorf("Send: %#v, %v", got, err)
	}
	// A request the device never answers times out.
	var typed *iotsdk.Error
	if _, err := run("Request", "silence"); !errors.As(err, &typed) || !typed.Timeout {
		t.Errorf("unanswered Request: want a timeout, got %v", err)
	}

	// Listen delivers what the device pushes.
	ctx, cancel := context.WithCancel(context.Background())
	messages := make(chan map[string]interface{}, 8)
	finished := make(chan error, 1)
	go func() {
		finished <- conn.(iotsdk.Subscriber).Subscribe(ctx, iotsdk.Call{Kind: "Listen"}, func(message map[string]interface{}) { messages <- message })
	}()
	time.Sleep(100 * time.Millisecond)
	simulated.push(`{"event": "door", "open": true}`)
	select {
	case message := <-messages:
		if !reflect.DeepEqual(message["message"], map[string]interface{}{"event": "door", "open": true}) {
			t.Errorf("pushed message: %v", message)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the pushed message did not arrive")
	}

	// When the device drops the connection the stream ends with an error,
	// and the next call connects again.
	simulated.drop()
	select {
	case err := <-finished:
		if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice {
			t.Errorf("dropped stream: want a device error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the stream did not notice the dropped connection")
	}
	cancel()
	if got, err := run("Request", "version?"); err != nil || got != "v2.1" {
		t.Errorf("after reconnect: %#v, %v", got, err)
	}
}

func TestNoServer(t *testing.T) {
	conn, err := driver{}.Open(iotsdk.Device{Name: "gone", Address: "127.0.0.1:1", Options: map[string]interface{}{"timeout": "1s"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Execute(context.Background(), iotsdk.Call{Kind: "Send", Spec: map[string]interface{}{"message": "x"}})
	var typed *iotsdk.Error
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice {
		t.Errorf("want a device error, got %v", err)
	}
	if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "127.0.0.1:80", Options: map[string]interface{}{"scheme": "http"}}); err == nil {
		t.Error("scheme http should be rejected")
	}
}
