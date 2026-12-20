package main

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

// startCluster runs a fake Kafka cluster inside the test, unless
// IOT_TEST_KAFKA_ADDR points at a real broker.
func startCluster(t *testing.T) string {
	t.Helper()
	if address := os.Getenv("IOT_TEST_KAFKA_ADDR"); address != "" {
		return address
	}
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.AllowAutoTopicCreation())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	return cluster.ListenAddrs()[0]
}

func TestProduceAndConsume(t *testing.T) {
	address := startCluster(t)
	conn, err := driver{}.Open(iotsdk.Device{Name: "cluster", Protocol: "kafka", Address: address, Options: map[string]interface{}{"timeout": "5s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	topic := "readings-" + time.Now().Format("150405.000000")
	produce := func(spec map[string]interface{}) map[string]interface{} {
		t.Helper()
		spec["topic"] = topic
		result, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "Produce", Spec: spec})
		if err != nil {
			t.Fatal(err)
		}
		return result.(map[string]interface{})
	}

	// Records produced before anyone listens. They share a key, so they
	// land in one partition and keep their order.
	first := produce(map[string]interface{}{"key": "balance-01", "value": map[string]interface{}{"weight": 12.5}})
	second := produce(map[string]interface{}{"key": "balance-01", "value": "plain text"})
	if first["partition"] != second["partition"] || second["offset"].(int64) != first["offset"].(int64)+1 {
		t.Errorf("records with one key: %v, then %v", first, second)
	}

	// ...are delivered to a consumer that starts from the earliest record.
	ctx, cancel := context.WithCancel(context.Background())
	records := make(chan map[string]interface{}, 16)
	finished := make(chan error, 1)
	go func() {
		finished <- conn.(iotsdk.Subscriber).Subscribe(ctx, iotsdk.Call{Kind: "Consume", Spec: map[string]interface{}{"topic": topic, "startFrom": "earliest"}},
			func(message map[string]interface{}) { records <- message })
	}()
	receive := func() map[string]interface{} {
		t.Helper()
		select {
		case record := <-records:
			return record
		case <-time.After(15 * time.Second):
			t.Fatal("no record arrived")
			return nil
		}
	}
	one := receive()
	if one["key"] != "balance-01" || !reflect.DeepEqual(one["value"], map[string]interface{}{"weight": 12.5}) || one["offset"] != first["offset"] {
		t.Errorf("first record: %v", one)
	}
	if two := receive(); two["value"] != "plain text" || two["topic"] != topic {
		t.Errorf("second record: %v", two)
	}
	// And so is one produced while the consumer runs.
	produce(map[string]interface{}{"key": "balance-01", "value": map[string]interface{}{"weight": 13.0}})
	if three := receive(); !reflect.DeepEqual(three["value"], map[string]interface{}{"weight": 13.0}) {
		t.Errorf("third record: %v", three)
	}

	cancel()
	select {
	case err := <-finished:
		if err != nil {
			t.Errorf("cancelled consumer: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the consumer did not stop")
	}
}

func TestNoCluster(t *testing.T) {
	conn, err := driver{}.Open(iotsdk.Device{Name: "gone", Address: "127.0.0.1:1", Options: map[string]interface{}{"timeout": "1s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var typed *iotsdk.Error
	_, err = conn.Execute(context.Background(), iotsdk.Call{Kind: "Produce", Spec: map[string]interface{}{"topic": "t", "value": "x"}})
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice {
		t.Errorf("produce without a cluster: want a device error, got %v", err)
	}
	err = conn.(iotsdk.Subscriber).Subscribe(context.Background(), iotsdk.Call{Kind: "Consume", Spec: map[string]interface{}{"topic": "t"}}, func(map[string]interface{}) {})
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice {
		t.Errorf("consume without a cluster: want a device error, got %v", err)
	}
	if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "127.0.0.1:9092", Options: map[string]interface{}{"brokers": []interface{}{"no-port"}}}); err == nil {
		t.Error("a broker without a port should be rejected")
	}
}
