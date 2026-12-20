// OPC UA driver for the IoT agent.
//
// Device: an OPC UA server.
//
//	address: host:port            (the usual port is 4840)
//	options:
//	  path:     endpoint path after the port, e.g. /server (default none)
//	  username, password          (default: anonymous)
//	  timeout:  connecting and each request (default 10s)
//
// This version uses security policy None: messages are neither signed nor
// encrypted. Use it on a trusted network.
//
// Kinds:
//
//	ReadNode   spec: node  or  nodes: [..]     one value, or a map of node to value
//	WriteNode  spec: node, value, type         type is optional: the node's
//	                                           current type is used when it is left out
//	Subscribe  spec: node or nodes, interval   a stream: {node, value, sourceTimestamp}
//	                                           for every change
//
// Nodes are written as OPC UA node ids: "ns=2;s=Line1.Temperature", "ns=3;i=1001".
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sync"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type driver struct{}

var valueTypes = []string{"boolean", "sbyte", "byte", "int16", "uint16", "int32", "uint32", "int64", "uint64", "float", "double", "string"}

func (driver) Describe() iotsdk.Description {
	node := map[string]interface{}{"type": "string", "minLength": 3, "description": "An OPC UA node id, e.g. ns=2;s=Line1.Temperature"}
	nodes := map[string]interface{}{"type": "array", "minItems": 1, "maxItems": 500, "items": node}
	return iotsdk.Description{
		Protocol: "opcua",
		Kinds: []iotsdk.Kind{
			{Name: "ReadNode", Description: "Reads the value of one node (node) or several (nodes).", Spec: map[string]interface{}{
				"additionalProperties": false, "minProperties": 1, "maxProperties": 1,
				"properties": map[string]interface{}{"node": node, "nodes": nodes},
			}},
			{Name: "WriteNode", Description: "Writes the value of one node.", Spec: map[string]interface{}{
				"required": []string{"node", "value"}, "additionalProperties": false,
				"properties": map[string]interface{}{
					"node": node, "value": map[string]interface{}{"type": []string{"boolean", "number", "string"}},
					"type": map[string]interface{}{"enum": valueTypes, "description": "Left out, the node's current type is used."},
				}}},
			{Name: "Subscribe", Stream: true, Description: "Delivers every change of the nodes' values.", Spec: map[string]interface{}{
				"additionalProperties": false,
				"properties": map[string]interface{}{"node": node, "nodes": nodes,
					"interval": map[string]interface{}{"type": "string", "description": "How often the server looks for changes (default 1s)."}},
			}},
		},
	}
}

func (driver) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	if err := iotsdk.HostPort(device.Address); err != nil {
		return nil, err
	}
	options := iotsdk.Read(device.Options)
	conn := &conn{device: device}
	conn.endpoint = "opc.tcp://" + device.Address + options.String("path", "")
	conn.username, conn.password = options.String("username", ""), options.String("password", "")
	conn.timeout = options.Duration("timeout", 10*time.Second)
	if err := options.Err(); err != nil {
		return nil, err
	}
	return conn, nil
}

type conn struct {
	device   iotsdk.Device
	endpoint string
	username string
	password string
	timeout  time.Duration

	lock   sync.Mutex
	client *opcua.Client
}

// connect opens the session on first use, and again after a failure.
func (c *conn) connect(ctx context.Context) (*opcua.Client, error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	if c.client != nil {
		return c.client, nil
	}
	dialing, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	settings := []opcua.Option{
		opcua.SecurityPolicy("None"), opcua.SecurityMode(ua.MessageSecurityModeNone),
		opcua.DialTimeout(c.timeout), opcua.RequestTimeout(c.timeout), opcua.AutoReconnect(true),
	}
	if c.username != "" {
		// The user token's policy id comes from the server's endpoint list.
		endpoints, err := opcua.GetEndpoints(dialing, c.endpoint)
		if err != nil {
			return nil, c.failed(err)
		}
		endpoint, err := opcua.SelectEndpoint(endpoints, "None", ua.MessageSecurityModeNone)
		if err != nil || endpoint == nil {
			return nil, iotsdk.DeviceError(fmt.Errorf("the server offers no endpoint without message security: %v", err))
		}
		endpoint.EndpointURL = c.endpoint // servers often advertise a name we cannot resolve
		settings = append(settings, opcua.AuthUsername(c.username, c.password), opcua.SecurityFromEndpoint(endpoint, ua.UserTokenTypeUserName))
	} else {
		settings = append(settings, opcua.AuthAnonymous())
	}
	client, err := opcua.NewClient(c.endpoint, settings...)
	if err != nil {
		return nil, iotsdk.DeviceError(err)
	}
	if err := client.Connect(dialing); err != nil {
		return nil, c.failed(err)
	}
	c.client = client
	return client, nil
}

// drop forgets a session that failed, so that the next call starts a new one.
func (c *conn) drop(client *opcua.Client) {
	c.lock.Lock()
	if c.client == client {
		c.client = nil
	}
	c.lock.Unlock()
	closing, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	client.Close(closing)
}

func (c *conn) failed(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return iotsdk.DeviceTimeout(err)
	}
	return iotsdk.DeviceError(err)
}

func (c *conn) Close() error {
	c.lock.Lock()
	client := c.client
	c.client = nil
	c.lock.Unlock()
	if client == nil {
		return nil
	}
	closing, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return client.Close(closing)
}

// A node id names its type: i= (number), s= (text), g= (GUID) or b= (bytes),
// optionally after a namespace. The library would accept any text as an
// s= id in namespace 0; being strict catches typos.
var nodeIDForm = regexp.MustCompile(`^(ns=[0-9]+;)?[isgb]=.+$`)

func parseNodeID(name string) (*ua.NodeID, error) {
	if !nodeIDForm.MatchString(name) {
		return nil, iotsdk.CallErrorf("%q is not a node id (expected something like ns=2;s=Line1.Temperature or ns=3;i=1001)", name)
	}
	id, err := ua.ParseNodeID(name)
	if err != nil {
		return nil, iotsdk.CallErrorf("%q is not a node id: %v", name, err)
	}
	return id, nil
}

// nodeIDs reads "node" or "nodes" from a spec.
func nodeIDs(spec *iotsdk.Settings) (names []string, ids []*ua.NodeID, single bool, err error) {
	if one := spec.String("node", ""); one != "" {
		names, single = []string{one}, true
	}
	if list, isList := spec.Any("nodes").([]interface{}); isList {
		if single {
			return nil, nil, false, iotsdk.CallErrorf("give node or nodes, not both")
		}
		for _, item := range list {
			names = append(names, fmt.Sprint(item))
		}
	}
	if len(names) == 0 {
		return nil, nil, false, iotsdk.CallErrorf("give node or nodes")
	}
	for _, name := range names {
		id, parseErr := parseNodeID(name)
		if parseErr != nil {
			return nil, nil, false, parseErr
		}
		ids = append(ids, id)
	}
	return names, ids, single, nil
}

func (c *conn) read(ctx context.Context, client *opcua.Client, ids []*ua.NodeID) ([]*ua.DataValue, error) {
	request := &ua.ReadRequest{TimestampsToReturn: ua.TimestampsToReturnSource}
	for _, id := range ids {
		request.NodesToRead = append(request.NodesToRead, &ua.ReadValueID{NodeID: id, AttributeID: ua.AttributeIDValue})
	}
	calling, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	response, err := client.Read(calling, request)
	if err != nil {
		c.drop(client)
		return nil, c.failed(err)
	}
	if len(response.Results) != len(ids) {
		return nil, iotsdk.DeviceError(fmt.Errorf("the server answered %d values for %d nodes", len(response.Results), len(ids)))
	}
	return response.Results, nil
}

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	spec := iotsdk.Read(call.Spec)
	switch call.Kind {
	case "ReadNode":
		names, ids, single, err := nodeIDs(spec)
		if err != nil {
			return nil, err
		}
		if err := spec.CallErr(); err != nil {
			return nil, err
		}
		client, err := c.connect(ctx)
		if err != nil {
			return nil, err
		}
		results, err := c.read(ctx, client, ids)
		if err != nil {
			return nil, err
		}
		values := map[string]interface{}{}
		for index, result := range results {
			if result.Status == ua.StatusBadNodeIDUnknown || result.Status == ua.StatusBadNodeIDInvalid {
				if single {
					return nil, iotsdk.NotFoundf("the server has no node %s", names[index])
				}
				values[names[index]] = nil
				continue
			}
			if result.Status != ua.StatusOK {
				return nil, iotsdk.DeviceError(fmt.Errorf("reading %s: %v", names[index], result.Status))
			}
			values[names[index]] = plain(result.Value)
		}
		if single {
			return values[names[0]], nil
		}
		return values, nil

	case "WriteNode":
		name := spec.Required("node")
		raw, wanted := spec.Any("value"), spec.String("type", "")
		if err := spec.CallErr(); err != nil {
			return nil, err
		}
		id, err := parseNodeID(name)
		if err != nil {
			return nil, err
		}
		client, err := c.connect(ctx)
		if err != nil {
			return nil, err
		}
		if wanted == "" {
			// Ask the node what type it holds.
			current, err := c.read(ctx, client, []*ua.NodeID{id})
			if err != nil {
				return nil, err
			}
			if current[0].Status != ua.StatusOK || current[0].Value == nil {
				return nil, iotsdk.CallErrorf("the type of %s could not be read (%v); give spec.type", name, current[0].Status)
			}
			wanted = typeName(current[0].Value.Type())
			if wanted == "" {
				return nil, iotsdk.CallErrorf("%s holds a type this driver cannot write", name)
			}
		}
		typed, err := convert(raw, wanted)
		if err != nil {
			return nil, err
		}
		variant, err := ua.NewVariant(typed)
		if err != nil {
			return nil, iotsdk.CallErrorf("the value cannot be written: %v", err)
		}
		calling, cancel := context.WithTimeout(ctx, c.timeout)
		defer cancel()
		response, err := client.Write(calling, &ua.WriteRequest{NodesToWrite: []*ua.WriteValue{{
			NodeID: id, AttributeID: ua.AttributeIDValue,
			Value: &ua.DataValue{EncodingMask: ua.DataValueValue, Value: variant},
		}}})
		if err != nil {
			c.drop(client)
			return nil, c.failed(err)
		}
		if len(response.Results) != 1 || response.Results[0] != ua.StatusOK {
			return nil, iotsdk.CallErrorf("the server refused the write to %s: %v", name, response.Results)
		}
		return raw, nil
	}
	return nil, iotsdk.CallErrorf("opcua does not support kind %q", call.Kind)
}

func (c *conn) Subscribe(ctx context.Context, call iotsdk.Call, deliver func(map[string]interface{})) error {
	spec := iotsdk.Read(call.Spec)
	names, ids, _, err := nodeIDs(spec)
	if err != nil {
		return err
	}
	interval := spec.Duration("interval", time.Second)
	if err := spec.CallErr(); err != nil {
		return err
	}
	client, err := c.connect(ctx)
	if err != nil {
		return err
	}
	notifications := make(chan *opcua.PublishNotificationData, 64)
	subscription, err := client.Subscribe(ctx, &opcua.SubscriptionParameters{Interval: interval}, notifications)
	if err != nil {
		c.drop(client)
		return c.failed(err)
	}
	defer func() {
		closing, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		subscription.Cancel(closing)
	}()
	requests := make([]*ua.MonitoredItemCreateRequest, len(ids))
	for index, id := range ids {
		requests[index] = opcua.NewMonitoredItemCreateRequestWithDefaults(id, ua.AttributeIDValue, uint32(index))
	}
	created, err := subscription.Monitor(ctx, ua.TimestampsToReturnSource, requests...)
	if err != nil {
		return c.failed(err)
	}
	for index, result := range created.Results {
		if result.StatusCode != ua.StatusOK {
			return iotsdk.CallErrorf("the server will not monitor %s: %v", names[index], result.StatusCode)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case notification := <-notifications:
			if notification.Error != nil {
				return c.failed(notification.Error)
			}
			changes, isChange := notification.Value.(*ua.DataChangeNotification)
			if !isChange {
				continue
			}
			for _, item := range changes.MonitoredItems {
				if int(item.ClientHandle) >= len(names) || item.Value == nil {
					continue
				}
				message := map[string]interface{}{"node": names[item.ClientHandle], "value": plain(item.Value.Value)}
				if !item.Value.SourceTimestamp.IsZero() {
					message["sourceTimestamp"] = item.Value.SourceTimestamp.UTC().Format(time.RFC3339Nano)
				}
				deliver(message)
			}
		}
	}
}

// plain turns an OPC UA value into something JSON can carry.
func plain(variant *ua.Variant) interface{} {
	if variant == nil {
		return nil
	}
	switch typed := variant.Value().(type) {
	case nil, bool, string, int8, int16, int32, int64, uint8, uint16, uint32, uint64:
		return typed
	case float32:
		return finite(float64(typed))
	case float64:
		return finite(typed)
	case time.Time:
		return typed.UTC().Format(time.RFC3339Nano)
	case []byte:
		return base64.StdEncoding.EncodeToString(typed)
	case []bool, []string, []int16, []int32, []int64, []uint16, []uint32, []uint64, []float32, []float64:
		return typed
	default:
		return fmt.Sprint(typed)
	}
}

func finite(value float64) interface{} {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	return value
}

func typeName(id ua.TypeID) string {
	return map[ua.TypeID]string{
		ua.TypeIDBoolean: "boolean", ua.TypeIDSByte: "sbyte", ua.TypeIDByte: "byte", ua.TypeIDInt16: "int16", ua.TypeIDUint16: "uint16",
		ua.TypeIDInt32: "int32", ua.TypeIDUint32: "uint32", ua.TypeIDInt64: "int64", ua.TypeIDUint64: "uint64",
		ua.TypeIDFloat: "float", ua.TypeIDDouble: "double", ua.TypeIDString: "string",
	}[id]
}

// convert turns a manifest value into the Go type OPC UA needs.
func convert(raw interface{}, wanted string) (interface{}, error) {
	number, isNumber := raw.(float64)
	whole := func(min, max float64) error {
		if !isNumber || number != math.Trunc(number) || number < min || number > max {
			return iotsdk.CallErrorf("value %v is not a whole number that fits in %s", raw, wanted)
		}
		return nil
	}
	switch wanted {
	case "boolean":
		flag, isBool := raw.(bool)
		if !isBool {
			return nil, iotsdk.CallErrorf("value %v must be true or false for type boolean", raw)
		}
		return flag, nil
	case "string":
		text, isText := raw.(string)
		if !isText {
			text = fmt.Sprint(raw)
		}
		return text, nil
	case "float", "double":
		if !isNumber {
			return nil, iotsdk.CallErrorf("value %v must be a number for type %s", raw, wanted)
		}
		if wanted == "float" {
			return float32(number), nil
		}
		return number, nil
	case "sbyte":
		return int8(number), whole(math.MinInt8, math.MaxInt8)
	case "byte":
		return uint8(number), whole(0, math.MaxUint8)
	case "int16":
		return int16(number), whole(math.MinInt16, math.MaxInt16)
	case "uint16":
		return uint16(number), whole(0, math.MaxUint16)
	case "int32":
		return int32(number), whole(math.MinInt32, math.MaxInt32)
	case "uint32":
		return uint32(number), whole(0, math.MaxUint32)
	case "int64":
		return int64(number), whole(-(1 << 53), 1<<53)
	case "uint64":
		return uint64(number), whole(0, 1<<53)
	}
	return nil, iotsdk.CallErrorf("type %q is not one this driver can write", wanted)
}

func main() { iotsdk.Serve(driver{}) }
