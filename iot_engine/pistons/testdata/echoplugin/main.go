// A tiny driver built with the SDK, used by the plugin tests.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type echo struct{}

func (echo) Describe() iotsdk.Description {
	return iotsdk.Description{
		Protocol: "echo",
		Kinds: []iotsdk.Kind{
			{Name: "Say", Description: "Answers with the text it was given.", Spec: map[string]interface{}{
				"required":             []string{"text"},
				"additionalProperties": false,
				"properties":           map[string]interface{}{"text": map[string]interface{}{"type": "string"}},
			}},
			{Name: "Fail", Spec: map[string]interface{}{"properties": map[string]interface{}{"how": map[string]interface{}{"type": "string"}}}},
			{Name: "Tick", Stream: true, Description: "Delivers a counter every few milliseconds."},
		},
	}
}

func (echo) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	if _, misspelled := device.Options["prefx"]; misspelled {
		return nil, fmt.Errorf("unknown option prefx")
	}
	prefix, _ := device.Options["prefix"].(string)
	return &conn{prefix: prefix, name: device.Name}, nil
}

type conn struct{ prefix, name string }

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	switch call.Kind {
	case "Say":
		return c.prefix + call.Spec["text"].(string), nil
	case "Fail":
		switch call.Spec["how"] {
		case "device":
			return nil, iotsdk.DeviceError(errors.New("no answer"))
		case "timeout":
			return nil, iotsdk.DeviceTimeout(errors.New("too slow"))
		case "call":
			return nil, iotsdk.CallErrorf("cannot do %v", call.Spec["what"])
		case "notfound":
			return nil, iotsdk.NotFoundf("no such thing")
		case "panic":
			panic("driver bug")
		case "crash":
			os.Exit(3)
		}
		return nil, errors.New("plain failure")
	}
	return nil, iotsdk.CallErrorf("unknown kind %s", call.Kind)
}

func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error {
	for count := 1; ; count++ {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Millisecond):
			deliver(map[string]interface{}{"count": count, "from": c.name})
		}
	}
}

func (c *conn) Close() error { return nil }

func main() { iotsdk.Serve(echo{}) }
