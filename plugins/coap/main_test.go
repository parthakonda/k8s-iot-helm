package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/plgd-dev/go-coap/v3/message"
	"github.com/plgd-dev/go-coap/v3/message/codes"
	"github.com/plgd-dev/go-coap/v3/mux"
	coapNet "github.com/plgd-dev/go-coap/v3/net"
	"github.com/plgd-dev/go-coap/v3/options"
	"github.com/plgd-dev/go-coap/v3/udp"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

// sensor is a CoAP server with a readable, writable and observable
// resource at /temperature.
type sensor struct {
	lock      sync.Mutex
	value     string
	observers []func(value string, sequence uint32)
	sequence  uint32
}

func (s *sensor) set(value string) {
	s.lock.Lock()
	s.value = value
	s.sequence++
	observers, sequence := append([]func(string, uint32){}, s.observers...), s.sequence
	s.lock.Unlock()
	for _, notify := range observers {
		notify(value, sequence)
	}
}

func startSensor(t *testing.T) (string, *sensor) {
	t.Helper()
	simulated := &sensor{value: `{"celsius": 21.5}`, sequence: 1}
	router := mux.NewRouter()
	router.Handle("/temperature", mux.HandlerFunc(func(w mux.ResponseWriter, r *mux.Message) {
		switch r.Code() {
		case codes.GET:
			simulated.lock.Lock()
			current := simulated.value
			if observe, err := r.Options().Observe(); err == nil && observe == 0 {
				conn, token := w.Conn(), append([]byte{}, r.Token()...)
				simulated.observers = append(simulated.observers, func(value string, sequence uint32) {
					notification := conn.AcquireMessage(conn.Context())
					defer conn.ReleaseMessage(notification)
					notification.SetCode(codes.Content)
					notification.SetToken(token)
					notification.SetContentFormat(message.AppJSON)
					notification.SetObserve(sequence)
					notification.SetBody(bytes.NewReader([]byte(value)))
					conn.WriteMessage(notification)
				})
				w.SetResponse(codes.Content, message.AppJSON, bytes.NewReader([]byte(current)), message.Option{ID: message.Observe, Value: []byte{1}})
				simulated.lock.Unlock()
				return
			}
			simulated.lock.Unlock()
			w.SetResponse(codes.Content, message.AppJSON, bytes.NewReader([]byte(current)))
		case codes.PUT:
			body, _ := io.ReadAll(r.Body())
			simulated.set(string(body))
			w.SetResponse(codes.Changed, message.TextPlain, nil)
		default:
			w.SetResponse(codes.MethodNotAllowed, message.TextPlain, nil)
		}
	}))
	router.Handle("/name", mux.HandlerFunc(func(w mux.ResponseWriter, r *mux.Message) {
		w.SetResponse(codes.Content, message.TextPlain, bytes.NewReader([]byte("sensor-7")))
	}))
	listener, err := coapNet.NewListenUDP("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := udp.NewServer(options.WithMux(router))
	go server.Serve(listener)
	t.Cleanup(func() { server.Stop(); listener.Close() })
	return listener.LocalAddr().String(), simulated
}

func TestGetPutObserve(t *testing.T) {
	address, simulated := startSensor(t)
	conn, err := driver{}.Open(iotsdk.Device{Name: "sensor", Protocol: "coap", Address: address, Options: map[string]interface{}{"timeout": "2s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	run := func(kind string, spec map[string]interface{}) (interface{}, error) {
		return conn.Execute(context.Background(), iotsdk.Call{Kind: kind, Spec: spec})
	}

	if got, err := run("Get", map[string]interface{}{"path": "/temperature"}); err != nil || !reflect.DeepEqual(got, map[string]interface{}{"celsius": 21.5}) {
		t.Fatalf("Get: %#v, %v", got, err)
	}
	if got, err := run("Get", map[string]interface{}{"path": "/name"}); err != nil || got != "sensor-7" {
		t.Errorf("Get text: %#v, %v", got, err)
	}
	var typed *iotsdk.Error
	if _, err := run("Get", map[string]interface{}{"path": "/nothing"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorNotFound {
		t.Errorf("Get of a missing resource: want not found, got %v", err)
	}
	if _, err := run("Delete", map[string]interface{}{"path": "/temperature"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("a method the resource refuses: want a call error, got %v", err)
	}
	if _, err := run("Get", map[string]interface{}{"path": "temperature"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("a path without a slash: want a call error, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	changes := make(chan map[string]interface{}, 16)
	finished := make(chan error, 1)
	go func() {
		finished <- conn.(iotsdk.Subscriber).Subscribe(ctx, iotsdk.Call{Kind: "Observe", Spec: map[string]interface{}{"path": "/temperature"}},
			func(message map[string]interface{}) { changes <- message })
	}()
	waitFor := func(celsius float64) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case change := <-changes:
				if value, _ := change["payload"].(map[string]interface{}); change["path"] == "/temperature" && value["celsius"] == celsius {
					return
				}
			case <-deadline:
				t.Fatalf("no change to %v arrived", celsius)
			}
		}
	}
	waitFor(21.5) // the current value comes first

	// A Put changes the resource, and the observer hears about it.
	if _, err := run("Put", map[string]interface{}{"path": "/temperature", "payload": map[string]interface{}{"celsius": 23.0}}); err != nil {
		t.Fatal(err)
	}
	waitFor(23.0)
	if got, _ := run("Get", map[string]interface{}{"path": "/temperature"}); !reflect.DeepEqual(got, map[string]interface{}{"celsius": 23.0}) {
		t.Errorf("after Put: %#v", got)
	}
	simulated.set(`{"celsius": 30.25}`)
	waitFor(30.25)

	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Errorf("cancelled observation: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the observation did not stop")
	}
}

func TestSilentDevice(t *testing.T) {
	listener, err := coapNet.NewListenUDP("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := driver{}.Open(iotsdk.Device{Name: "silent", Address: listener.LocalAddr().String(), Options: map[string]interface{}{"timeout": "300ms"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = conn.Execute(context.Background(), iotsdk.Call{Kind: "Get", Spec: map[string]interface{}{"path": "/x"}})
	var typed *iotsdk.Error
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice || !typed.Timeout {
		t.Errorf("want a device timeout, got %v", err)
	}
}
