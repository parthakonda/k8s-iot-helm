// MQTT driver for the IoT agent.
//
// Device: the broker.
//
//	address: host:port
//	options:
//	  scheme:    tcp (default), ssl, ws or wss
//	  clientId:  default "iot-agent-<device name>"
//	  username, password
//	  keepAlive: default 30s
//	  timeout:   for connecting and for each publish (default 10s)
//
// Kinds:
//
//	Publish    spec: topic, payload, qos (0-2), retain
//	Subscribe  spec: topic (wildcards + and # allowed), qos
//	           a stream: each message is {topic, payload, qos, retained}
//
// A payload that is a map or list is sent as JSON; received payloads are
// parsed when they are JSON.
package main

import (
	"context"
	"fmt"
	"sync"
	"time"

	paho "github.com/eclipse/paho.mqtt.golang"

	"github.com/parthakonda/k8s-iot-helm/plugins/internal/payload"
	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type driver struct{}

func (driver) Describe() iotsdk.Description {
	topic := map[string]interface{}{"type": "string", "minLength": 1}
	qos := map[string]interface{}{"type": "integer", "minimum": 0, "maximum": 2, "default": 0}
	return iotsdk.Description{
		Protocol: "mqtt",
		Kinds: []iotsdk.Kind{
			{Name: "Publish", Description: "Publishes one message to a topic.", Spec: map[string]interface{}{
				"required": []string{"topic"}, "additionalProperties": false,
				"properties": map[string]interface{}{
					"topic": topic, "qos": qos,
					"payload": map[string]interface{}{"description": "Text is sent as it is; maps and lists as JSON."},
					"retain":  map[string]interface{}{"type": "boolean", "default": false},
				}}},
			{Name: "Subscribe", Stream: true, Description: "Delivers every message published to the topic.", Spec: map[string]interface{}{
				"required": []string{"topic"}, "additionalProperties": false,
				"properties": map[string]interface{}{"topic": topic, "qos": qos},
			}},
		},
	}
}

func (driver) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	if err := iotsdk.HostPort(device.Address); err != nil {
		return nil, err
	}
	options := iotsdk.Read(device.Options)
	conn := &conn{device: device, subscriptions: map[string]subscription{}}
	scheme := options.OneOf("scheme", "tcp", "tcp", "ssl", "ws", "wss")
	clientID := options.String("clientId", "iot-agent-"+device.Name)
	username, password := options.String("username", ""), options.String("password", "")
	keepAlive := options.Duration("keepAlive", 30*time.Second)
	conn.timeout = options.Duration("timeout", 10*time.Second)
	if err := options.Err(); err != nil {
		return nil, err
	}

	settings := paho.NewClientOptions().
		AddBroker(fmt.Sprintf("%s://%s", scheme, device.Address)).
		SetClientID(clientID).
		SetKeepAlive(keepAlive).
		SetConnectTimeout(conn.timeout).
		SetAutoReconnect(true).
		SetMaxReconnectInterval(30 * time.Second).
		SetCleanSession(true).
		// A clean session forgets subscriptions, so put them back each time
		// the connection comes up.
		SetOnConnectHandler(conn.resubscribe)
	if username != "" {
		settings.SetUsername(username).SetPassword(password)
	}
	conn.client = paho.NewClient(settings)
	return conn, nil
}

type subscription struct {
	qos     byte
	handler paho.MessageHandler
}

type conn struct {
	device  iotsdk.Device
	timeout time.Duration
	client  paho.Client

	lock          sync.Mutex
	subscriptions map[string]subscription
}

// connect connects on first use. After that the client reconnects itself.
func (c *conn) connect() error {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.client.IsConnected() {
		return nil
	}
	return c.wait(c.client.Connect(), "connecting to the broker")
}

func (c *conn) wait(token paho.Token, doing string) error {
	if !token.WaitTimeout(c.timeout) {
		return iotsdk.DeviceTimeout(fmt.Errorf("%s took longer than %s", doing, c.timeout))
	}
	if err := token.Error(); err != nil {
		return iotsdk.DeviceError(fmt.Errorf("%s: %v", doing, err))
	}
	return nil
}

func (c *conn) resubscribe(client paho.Client) {
	c.lock.Lock()
	defer c.lock.Unlock()
	for topic, entry := range c.subscriptions {
		client.Subscribe(topic, entry.qos, entry.handler)
	}
}

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	if call.Kind != "Publish" {
		return nil, iotsdk.CallErrorf("mqtt does not support kind %q", call.Kind)
	}
	spec := iotsdk.Read(call.Spec)
	topic := spec.Required("topic")
	qos := spec.Int("qos", 0, 0, 2)
	retain := spec.Bool("retain", false)
	body, encodeErr := payload.Encode(spec.Any("payload"))
	if err := spec.CallErr(); err != nil {
		return nil, err
	}
	if encodeErr != nil {
		return nil, iotsdk.CallErrorf("the payload cannot be sent: %v", encodeErr)
	}
	if err := c.connect(); err != nil {
		return nil, err
	}
	if err := c.wait(c.client.Publish(topic, byte(qos), retain, body), "publishing to "+topic); err != nil {
		return nil, err
	}
	return nil, nil
}

func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error {
	spec := iotsdk.Read(call.Spec)
	topic := spec.Required("topic")
	qos := byte(spec.Int("qos", 0, 0, 2))
	if err := spec.CallErr(); err != nil {
		return err
	}
	if err := c.connect(); err != nil {
		return err
	}
	handler := func(_ paho.Client, message paho.Message) {
		deliver(map[string]interface{}{
			"topic":    message.Topic(),
			"payload":  payload.Decode(message.Payload()),
			"qos":      int(message.Qos()),
			"retained": message.Retained(),
		})
	}
	c.lock.Lock()
	if _, taken := c.subscriptions[topic]; taken {
		c.lock.Unlock()
		return iotsdk.CallErrorf("this device already has a subscription to %q; one per topic", topic)
	}
	c.subscriptions[topic] = subscription{qos: qos, handler: handler}
	c.lock.Unlock()
	defer func() {
		c.lock.Lock()
		delete(c.subscriptions, topic)
		c.lock.Unlock()
		c.client.Unsubscribe(topic).WaitTimeout(2 * time.Second)
	}()

	if err := c.wait(c.client.Subscribe(topic, qos, handler), "subscribing to "+topic); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (c *conn) Close() error {
	c.client.Disconnect(250)
	return nil
}

func main() { iotsdk.Serve(driver{}) }
