package main

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	broker "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

// startBroker runs an MQTT broker inside the test, unless IOT_TEST_MQTT_ADDR
// points at a real one (for example mosquitto).
func startBroker(t *testing.T) string {
	t.Helper()
	if address := os.Getenv("IOT_TEST_MQTT_ADDR"); address != "" {
		return address
	}
	server := broker.New(&broker.Options{InlineClient: false})
	if err := server.AddHook(new(auth.AllowHook), nil); err != nil {
		t.Fatal(err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "test", Address: "127.0.0.1:0"})
	if err := server.AddListener(tcp); err != nil {
		t.Fatal(err)
	}
	go server.Serve()
	t.Cleanup(func() { server.Close() })
	return tcp.Address()
}

func open(t *testing.T, name, address string) iotsdk.Conn {
	t.Helper()
	conn, err := driver{}.Open(iotsdk.Device{Name: name, Protocol: "mqtt", Address: address, Options: map[string]interface{}{"timeout": "3s"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestPublishAndSubscribe(t *testing.T) {
	address := startBroker(t)
	listener, publisher := open(t, "listener-"+t.Name(), address), open(t, "publisher-"+t.Name(), address)

	ctx, cancel := context.WithCancel(context.Background())
	messages := make(chan map[string]interface{}, 8)
	finished := make(chan error, 1)
	go func() {
		finished <- listener.(iotsdk.Subscriber).Subscribe(ctx, iotsdk.Call{Kind: "Subscribe", Spec: map[string]interface{}{"topic": "lab/+/reading", "qos": 1.0}},
			func(message map[string]interface{}) { messages <- message })
	}()
	time.Sleep(300 * time.Millisecond) // let the subscription reach the broker

	publish := func(spec map[string]interface{}) {
		t.Helper()
		if _, err := publisher.Execute(context.Background(), iotsdk.Call{Kind: "Publish", Spec: spec}); err != nil {
			t.Fatal(err)
		}
	}
	receive := func() map[string]interface{} {
		t.Helper()
		select {
		case message := <-messages:
			return message
		case <-time.After(5 * time.Second):
			t.Fatal("no message arrived")
			return nil
		}
	}
	// A map goes out as JSON and comes back parsed.
	publish(map[string]interface{}{"topic": "lab/balance/reading", "payload": map[string]interface{}{"weight": 12.5, "unit": "g"}, "qos": 1.0})
	first := receive()
	if first["topic"] != "lab/balance/reading" || !reflect.DeepEqual(first["payload"], map[string]interface{}{"weight": 12.5, "unit": "g"}) {
		t.Errorf("first message: %v", first)
	}
	// Text stays text.
	publish(map[string]interface{}{"topic": "lab/counter/reading", "payload": "ready"})
	if second := receive(); second["topic"] != "lab/counter/reading" || second["payload"] != "ready" {
		t.Errorf("second message: %v", second)
	}
	// Other topics do not match the filter.
	publish(map[string]interface{}{"topic": "lab/balance/status", "payload": "x"})
	select {
	case stray := <-messages:
		t.Errorf("a message for another topic arrived: %v", stray)
	case <-time.After(300 * time.Millisecond):
	}

	cancel()
	if err := <-finished; err != nil {
		t.Errorf("cancelled subscription: %v", err)
	}
}

func TestBadCallsAndBrokerDown(t *testing.T) {
	conn := open(t, "nobody", "127.0.0.1:1")
	var typed *iotsdk.Error
	_, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "Publish", Spec: map[string]interface{}{"payload": "x"}})
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("a publish without a topic: want a call error, got %v", err)
	}
	_, err = conn.Execute(context.Background(), iotsdk.Call{Kind: "Publish", Spec: map[string]interface{}{"topic": "a", "payload": "x"}})
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice {
		t.Errorf("no broker: want a device error, got %v", err)
	}
	if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "127.0.0.1:1883", Options: map[string]interface{}{"usrname": "me"}}); err == nil {
		t.Error("a misspelled option should be rejected")
	}
	if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "not-an-address"}); err == nil {
		t.Error("an address without a port should be rejected")
	}
}
