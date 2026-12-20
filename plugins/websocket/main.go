// WebSocket driver for the IoT agent.
//
// Device: a WebSocket server.
//
//	address: host:port
//	options:
//	  scheme:  ws (default) or wss
//	  path:    default "/"
//	  headers: sent when connecting
//	  token:   sent as "Authorization: Bearer <token>"; take it from a Secret
//	  timeout: for connecting, sending and for a reply (default 10s)
//
// Kinds:
//
//	Send     spec: message              sends and does not wait
//	Request  spec: message              sends, and answers with the next
//	                                    message the device sends
//	Listen   a stream: every message the device sends, as {message}
//
// A message that is a map or list is sent as JSON; received messages are
// parsed when they are JSON.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/parthakonda/k8s-iot-helm/plugins/internal/payload"
	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type driver struct{}

func (driver) Describe() iotsdk.Description {
	message := map[string]interface{}{
		"required": []string{"message"}, "additionalProperties": false,
		"properties": map[string]interface{}{"message": map[string]interface{}{"description": "Text is sent as it is; maps and lists as JSON."}},
	}
	return iotsdk.Description{
		Protocol: "websocket",
		Kinds: []iotsdk.Kind{
			{Name: "Send", Description: "Sends one message.", Spec: message},
			{Name: "Request", Description: "Sends one message and returns the next one received.", Spec: message},
			{Name: "Listen", Stream: true, Description: "Delivers every message the device sends.", Spec: map[string]interface{}{"additionalProperties": false}},
		},
	}
}

func (driver) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	if err := iotsdk.HostPort(device.Address); err != nil {
		return nil, err
	}
	options := iotsdk.Read(device.Options)
	scheme := options.OneOf("scheme", "ws", "ws", "wss")
	path := options.String("path", "/")
	token := options.String("token", "")
	conn := &conn{device: device, timeout: options.Duration("timeout", 10*time.Second), header: http.Header{}, listeners: map[int]func(interface{}){}}
	for name, value := range options.Map("headers") {
		conn.header.Set(name, fmt.Sprint(value))
	}
	if err := options.Err(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("path must start with \"/\"")
	}
	if token != "" {
		conn.header.Set("Authorization", "Bearer "+token)
	}
	conn.target = (&url.URL{Scheme: scheme, Host: device.Address, Path: path}).String()
	return conn, nil
}

type conn struct {
	device  iotsdk.Device
	target  string
	header  http.Header
	timeout time.Duration

	lock      sync.Mutex
	socket    *websocket.Conn
	closed    chan struct{}    // closed when the current socket is gone
	waiting   chan interface{} // a Request waiting for the next message
	listeners map[int]func(interface{})
	nextID    int
}

// connect dials on first use, and again after the socket was lost.
func (c *conn) connect(ctx context.Context) (*websocket.Conn, chan struct{}, error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.socket != nil {
		return c.socket, c.closed, nil
	}
	dialing, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	socket, _, err := websocket.Dial(dialing, c.target, &websocket.DialOptions{HTTPHeader: c.header})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, iotsdk.DeviceTimeout(err)
		}
		return nil, nil, iotsdk.DeviceError(err)
	}
	socket.SetReadLimit(4 << 20)
	c.socket, c.closed = socket, make(chan struct{})
	go c.read(socket, c.closed)
	return socket, c.closed, nil
}

// read hands every incoming message to whoever wants it: a waiting Request
// first, otherwise the listeners.
func (c *conn) read(socket *websocket.Conn, closed chan struct{}) {
	for {
		_, raw, err := socket.Read(context.Background())
		if err != nil {
			c.lock.Lock()
			if c.socket == socket {
				c.socket = nil
			}
			c.lock.Unlock()
			socket.Close(websocket.StatusNormalClosure, "")
			close(closed)
			return
		}
		message := payload.Decode(raw)
		c.lock.Lock()
		waiting := c.waiting
		c.waiting = nil
		listeners := make([]func(interface{}), 0, len(c.listeners))
		for _, listener := range c.listeners {
			listeners = append(listeners, listener)
		}
		c.lock.Unlock()
		if waiting != nil {
			waiting <- message
			continue
		}
		for _, listener := range listeners {
			listener(message)
		}
	}
}

func (c *conn) send(ctx context.Context, socket *websocket.Conn, message interface{}) error {
	body, err := payload.Encode(message)
	if err != nil {
		return iotsdk.CallErrorf("the message cannot be sent: %v", err)
	}
	writing, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := socket.Write(writing, websocket.MessageText, body); err != nil {
		return iotsdk.DeviceError(err)
	}
	return nil
}

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	if call.Kind != "Send" && call.Kind != "Request" {
		return nil, iotsdk.CallErrorf("websocket does not support kind %q", call.Kind)
	}
	spec := iotsdk.Read(call.Spec)
	message := spec.Any("message")
	if err := spec.CallErr(); err != nil {
		return nil, err
	}
	socket, closed, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	if call.Kind == "Send" {
		return nil, c.send(ctx, socket, message)
	}

	reply := make(chan interface{}, 1)
	c.lock.Lock()
	c.waiting = reply
	c.lock.Unlock()
	clear := func() {
		c.lock.Lock()
		if c.waiting == reply {
			c.waiting = nil
		}
		c.lock.Unlock()
	}
	if err := c.send(ctx, socket, message); err != nil {
		clear()
		return nil, err
	}
	select {
	case answer := <-reply:
		return answer, nil
	case <-closed:
		clear()
		return nil, iotsdk.DeviceError(errors.New("the device closed the connection before answering"))
	case <-time.After(c.timeout):
		clear()
		return nil, iotsdk.DeviceTimeout(fmt.Errorf("no answer within %s", c.timeout))
	case <-ctx.Done():
		clear()
		return nil, ctx.Err()
	}
}

func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error {
	_, closed, err := c.connect(ctx)
	if err != nil {
		return err
	}
	c.lock.Lock()
	c.nextID++
	id := c.nextID
	c.listeners[id] = func(message interface{}) { deliver(map[string]interface{}{"message": message}) }
	c.lock.Unlock()
	defer func() {
		c.lock.Lock()
		delete(c.listeners, id)
		c.lock.Unlock()
	}()
	select {
	case <-ctx.Done():
		return nil
	case <-closed:
		// The agent subscribes again, with a pause in between.
		return iotsdk.DeviceError(errors.New("the device closed the connection"))
	}
}

func (c *conn) Close() error {
	c.lock.Lock()
	socket := c.socket
	c.lock.Unlock()
	if socket != nil {
		return socket.Close(websocket.StatusNormalClosure, "")
	}
	return nil
}

func main() { iotsdk.Serve(driver{}) }
