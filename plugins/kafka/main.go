// Kafka driver for the IoT agent.
//
// Device: a Kafka cluster.
//
//	address: host:port of one broker; the client finds the others
//	options:
//	  brokers:  more "host:port" brokers to try first, as a list
//	  clientId: default "iot-agent-<device name>"
//	  username, password    SASL/PLAIN; take the password from a Secret
//	  tls:      true to connect with TLS
//	  timeout:  for producing (default 10s)
//
// Kinds:
//
//	Produce  spec: topic, value, key, headers     returns {partition, offset}
//	Consume  spec: topic, group, startFrom        a stream: {topic, partition,
//	                                              offset, key, value, timestamp}
//
// With a group, Kafka remembers how far the group has read, and several
// agents in one group share the work. Without one, reading starts at
// startFrom ("latest", the default, or "earliest") every time.
//
// A value that is a map or list is sent as JSON; received values are parsed
// when they are JSON.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"

	"github.com/parthakonda/k8s-iot-helm/plugins/internal/payload"
	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type driver struct{}

func (driver) Describe() iotsdk.Description {
	topic := map[string]interface{}{"type": "string", "minLength": 1}
	return iotsdk.Description{
		Protocol: "kafka",
		Kinds: []iotsdk.Kind{
			{Name: "Produce", Description: "Appends one record to a topic.", Spec: map[string]interface{}{
				"required": []string{"topic"}, "additionalProperties": false,
				"properties": map[string]interface{}{
					"topic":   topic,
					"value":   map[string]interface{}{"description": "Text is sent as it is; maps and lists as JSON."},
					"key":     map[string]interface{}{"type": "string", "description": "Records with the same key go to the same partition."},
					"headers": map[string]interface{}{"type": "object", "additionalProperties": map[string]interface{}{"type": "string"}},
				}}},
			{Name: "Consume", Stream: true, Description: "Delivers every record appended to a topic.", Spec: map[string]interface{}{
				"required": []string{"topic"}, "additionalProperties": false,
				"properties": map[string]interface{}{
					"topic":     topic,
					"group":     map[string]interface{}{"type": "string", "description": "Consumer group; Kafka then remembers the position."},
					"startFrom": map[string]interface{}{"enum": []string{"latest", "earliest"}, "default": "latest"},
				}}},
		},
	}
}

func (driver) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	if err := iotsdk.HostPort(device.Address); err != nil {
		return nil, err
	}
	options := iotsdk.Read(device.Options)
	conn := &conn{device: device}
	brokers := []string{}
	if list, isList := options.Any("brokers").([]interface{}); isList {
		for _, item := range list {
			broker := fmt.Sprint(item)
			if err := iotsdk.HostPort(broker); err != nil {
				return nil, fmt.Errorf("option brokers: %v", err)
			}
			brokers = append(brokers, broker)
		}
	}
	brokers = append(brokers, device.Address)
	conn.timeout = options.Duration("timeout", 10*time.Second)
	conn.settings = []kgo.Opt{
		kgo.SeedBrokers(brokers...),
		kgo.ClientID(options.String("clientId", "iot-agent-"+device.Name)),
		kgo.DialTimeout(conn.timeout),
		kgo.AllowAutoTopicCreation(),
	}
	username, password := options.String("username", ""), options.String("password", "")
	if username != "" {
		conn.settings = append(conn.settings, kgo.SASL(plain.Auth{User: username, Pass: password}.AsMechanism()))
	}
	if options.Bool("tls", false) {
		conn.settings = append(conn.settings, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	if err := options.Err(); err != nil {
		return nil, err
	}
	return conn, nil
}

type conn struct {
	device   iotsdk.Device
	timeout  time.Duration
	settings []kgo.Opt

	lock     sync.Mutex
	producer *kgo.Client
}

// producing returns the client used for Produce, made on first use.
func (c *conn) producing() (*kgo.Client, error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.producer != nil {
		return c.producer, nil
	}
	// Give up on a record after the timeout instead of retrying forever.
	client, err := kgo.NewClient(append(c.settings, kgo.RecordDeliveryTimeout(c.timeout), kgo.RequestRetries(2))...)
	if err != nil {
		return nil, iotsdk.DeviceError(err)
	}
	c.producer = client
	return client, nil
}

func (c *conn) Close() error {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.producer != nil {
		c.producer.Close()
		c.producer = nil
	}
	return nil
}

func (c *conn) failed(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, kgo.ErrRecordTimeout) {
		return iotsdk.DeviceTimeout(err)
	}
	return iotsdk.DeviceError(err)
}

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	if call.Kind != "Produce" {
		return nil, iotsdk.CallErrorf("kafka does not support kind %q", call.Kind)
	}
	spec := iotsdk.Read(call.Spec)
	record := &kgo.Record{Topic: spec.Required("topic")}
	if key := spec.String("key", ""); key != "" {
		record.Key = []byte(key)
	}
	for name, value := range spec.Map("headers") {
		record.Headers = append(record.Headers, kgo.RecordHeader{Key: name, Value: []byte(fmt.Sprint(value))})
	}
	value, encodeErr := payload.Encode(spec.Any("value"))
	if err := spec.CallErr(); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, iotsdk.CallErrorf("the value cannot be sent: %v", encodeErr)
	}
	record.Value = value
	client, err := c.producing()
	if err != nil {
		return nil, err
	}
	sending, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	results := client.ProduceSync(sending, record)
	if err := results.FirstErr(); err != nil {
		return nil, c.failed(err)
	}
	stored := results[0].Record
	return map[string]interface{}{"partition": stored.Partition, "offset": stored.Offset}, nil
}

func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error {
	spec := iotsdk.Read(call.Spec)
	topic := spec.Required("topic")
	group := spec.String("group", "")
	startFrom := spec.OneOf("startFrom", "latest", "latest", "earliest")
	if err := spec.CallErr(); err != nil {
		return err
	}
	offset := kgo.NewOffset().AtEnd()
	if startFrom == "earliest" {
		offset = kgo.NewOffset().AtStart()
	}
	settings := append([]kgo.Opt{}, c.settings...)
	settings = append(settings, kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(offset))
	if group != "" {
		settings = append(settings, kgo.ConsumerGroup(group))
	}
	// Each subscription reads with a client of its own.
	client, err := kgo.NewClient(settings...)
	if err != nil {
		return iotsdk.DeviceError(err)
	}
	defer client.Close()
	checking, cancel := context.WithTimeout(ctx, c.timeout)
	err = client.Ping(checking)
	cancel()
	if err != nil {
		return c.failed(err)
	}

	for {
		fetches := client.PollFetches(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if fetches.IsClientClosed() {
			return iotsdk.DeviceError(errors.New("the connection to the cluster was closed"))
		}
		for _, problem := range fetches.Errors() {
			if !errors.Is(problem.Err, context.Canceled) {
				return c.failed(fmt.Errorf("reading %s: %w", problem.Topic, problem.Err))
			}
		}
		fetches.EachRecord(func(record *kgo.Record) {
			message := map[string]interface{}{
				"topic": record.Topic, "partition": record.Partition, "offset": record.Offset,
				"value": payload.Decode(record.Value), "timestamp": record.Timestamp.UTC().Format(time.RFC3339Nano),
			}
			if len(record.Key) > 0 {
				message["key"] = string(record.Key)
			}
			deliver(message)
		})
	}
}

func main() { iotsdk.Serve(driver{}) }
