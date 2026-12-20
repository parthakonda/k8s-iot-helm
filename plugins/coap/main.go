// CoAP driver for the IoT agent (CoAP over UDP, without DTLS).
//
// Device: a CoAP server.
//
//	address: host:port            (the usual port is 5683)
//	options:
//	  timeout: for each request (default 5s)
//
// Kinds:
//
//	Get, Delete   spec: path
//	Post, Put     spec: path, payload
//	Observe       spec: path     a stream: {path, payload} each time the
//	                             resource changes
//
// A payload that is a map or list is sent as JSON; received payloads are
// parsed when they are JSON.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/plgd-dev/go-coap/v3/message"
	"github.com/plgd-dev/go-coap/v3/message/codes"
	"github.com/plgd-dev/go-coap/v3/message/pool"
	"github.com/plgd-dev/go-coap/v3/udp"
	"github.com/plgd-dev/go-coap/v3/udp/client"

	"github.com/parthakonda/k8s-iot-helm/plugins/internal/payload"
	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type driver struct{}

func (driver) Describe() iotsdk.Description {
	path := map[string]interface{}{"type": "string", "pattern": "^/"}
	read := map[string]interface{}{"required": []string{"path"}, "additionalProperties": false, "properties": map[string]interface{}{"path": path}}
	write := map[string]interface{}{"required": []string{"path"}, "additionalProperties": false, "properties": map[string]interface{}{
		"path": path, "payload": map[string]interface{}{"description": "Text is sent as it is; maps and lists as JSON."}}}
	return iotsdk.Description{
		Protocol: "coap",
		Kinds: []iotsdk.Kind{
			{Name: "Get", Description: "Reads a resource.", Spec: read},
			{Name: "Post", Description: "Posts to a resource.", Spec: write},
			{Name: "Put", Description: "Replaces a resource.", Spec: write},
			{Name: "Delete", Description: "Deletes a resource.", Spec: read},
			{Name: "Observe", Stream: true, Description: "Delivers the resource each time it changes.", Spec: read},
		},
	}
}

func (driver) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	if err := iotsdk.HostPort(device.Address); err != nil {
		return nil, err
	}
	options := iotsdk.Read(device.Options)
	conn := &conn{device: device, timeout: options.Duration("timeout", 5*time.Second)}
	if err := options.Err(); err != nil {
		return nil, err
	}
	return conn, nil
}

type conn struct {
	device  iotsdk.Device
	timeout time.Duration

	lock   sync.Mutex
	socket *client.Conn
}

func (c *conn) connect() (*client.Conn, error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.socket != nil {
		select {
		case <-c.socket.Done():
			c.socket = nil
		default:
			return c.socket, nil
		}
	}
	socket, err := udp.Dial(c.device.Address)
	if err != nil {
		return nil, iotsdk.DeviceError(err)
	}
	c.socket = socket
	return socket, nil
}

func (c *conn) drop(socket *client.Conn) {
	c.lock.Lock()
	if c.socket == socket {
		c.socket = nil
	}
	c.lock.Unlock()
	socket.Close()
}

func (c *conn) Close() error {
	c.lock.Lock()
	socket := c.socket
	c.socket = nil
	c.lock.Unlock()
	if socket != nil {
		return socket.Close()
	}
	return nil
}

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	spec := iotsdk.Read(call.Spec)
	path := spec.Required("path")
	body, encodeErr := payload.Encode(spec.Any("payload"))
	if err := spec.CallErr(); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(path, "/") {
		return nil, iotsdk.CallErrorf("spec.path must start with \"/\"")
	}
	if encodeErr != nil {
		return nil, iotsdk.CallErrorf("the payload cannot be sent: %v", encodeErr)
	}
	format := message.TextPlain
	if _, isText := call.Spec["payload"].(string); !isText && call.Spec["payload"] != nil {
		format = message.AppJSON
	}
	socket, err := c.connect()
	if err != nil {
		return nil, err
	}
	calling, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	var response *pool.Message
	switch call.Kind {
	case "Get":
		response, err = socket.Get(calling, path)
	case "Delete":
		response, err = socket.Delete(calling, path)
	case "Post":
		response, err = socket.Post(calling, path, format, bytes.NewReader(body))
	case "Put":
		response, err = socket.Put(calling, path, format, bytes.NewReader(body))
	default:
		return nil, iotsdk.CallErrorf("coap does not support kind %q", call.Kind)
	}
	if err != nil {
		c.drop(socket)
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, iotsdk.DeviceTimeout(fmt.Errorf("no answer within %s", c.timeout))
		}
		return nil, iotsdk.DeviceError(err)
	}
	return answer(call.Kind, path, response)
}

// answer turns a CoAP response into a value or an error. CoAP codes are
// written class.detail, like HTTP's: 2.05 is Content, 4.04 is Not Found.
func answer(kind, path string, response *pool.Message) (interface{}, error) {
	code := response.Code()
	class := uint8(code) >> 5
	switch {
	case code == codes.NotFound:
		return nil, iotsdk.NotFoundf("the device has no resource %s", path)
	case class == 4:
		return nil, iotsdk.CallErrorf("the device refused %s %s: %v", kind, path, code)
	case class != 2:
		return nil, iotsdk.DeviceError(fmt.Errorf("the device answered %v to %s %s", code, kind, path))
	}
	raw, err := response.ReadBody()
	if err != nil {
		return nil, iotsdk.DeviceError(err)
	}
	if len(raw) == 0 {
		return nil, nil
	}
	return payload.Decode(raw), nil
}

func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error {
	spec := iotsdk.Read(call.Spec)
	path := spec.Required("path")
	if err := spec.CallErr(); err != nil {
		return err
	}
	socket, err := c.connect()
	if err != nil {
		return err
	}
	starting, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	observation, err := socket.Observe(starting, path, func(notification *pool.Message) {
		value, err := answer("Observe", path, notification)
		if err == nil {
			deliver(map[string]interface{}{"path": path, "payload": value})
		}
	})
	if err != nil {
		c.drop(socket)
		if errors.Is(err, context.DeadlineExceeded) {
			return iotsdk.DeviceTimeout(fmt.Errorf("no answer within %s", c.timeout))
		}
		return iotsdk.DeviceError(err)
	}
	select {
	case <-ctx.Done():
		stopping, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		observation.Cancel(stopping)
		return nil
	case <-socket.Done():
		return iotsdk.DeviceError(errors.New("the connection to the device was lost"))
	}
}

func main() { iotsdk.Serve(driver{}) }
