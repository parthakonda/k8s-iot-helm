// SNMP driver for the IoT agent.
//
// Device: an SNMP agent.
//
//	address: host:port            (the usual port is 161)
//	options:
//	  version:   1, 2c (default) or 3
//	  community: for v1 / v2c (default "public"); take it from a Secret
//	  timeout:   per request (default 3s)
//	  retries:   default 1
//	  username, authProtocol (MD5, SHA, SHA256, SHA512), authPassword,
//	  privProtocol (DES, AES, AES256), privPassword       for v3
//
// Kinds:
//
//	Get   spec: oid  or  oids: [..]   one value, or a map of oid to value
//	Walk  spec: oid                   every value below it, as [{oid, value}]
//	Set   spec: oid, type, value      type: integer, string, oid, ipaddress,
//	                                  counter32, gauge32, timeticks
package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gosnmp/gosnmp"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

type driver struct{}

func (driver) Describe() iotsdk.Description {
	oid := map[string]interface{}{"type": "string", "pattern": `^\.?[0-9]+(\.[0-9]+)+$`}
	return iotsdk.Description{
		Protocol: "snmp",
		Kinds: []iotsdk.Kind{
			{Name: "Get", Description: "Reads one value (oid) or several (oids).", Spec: map[string]interface{}{
				"additionalProperties": false, "minProperties": 1, "maxProperties": 1,
				"properties": map[string]interface{}{
					"oid":  oid,
					"oids": map[string]interface{}{"type": "array", "minItems": 1, "maxItems": 60, "items": oid},
				}}},
			{Name: "Walk", Description: "Reads every value below an oid.", Spec: map[string]interface{}{
				"required": []string{"oid"}, "additionalProperties": false,
				"properties": map[string]interface{}{"oid": oid},
			}},
			{Name: "Set", Description: "Writes one value.", Spec: map[string]interface{}{
				"required": []string{"oid", "type", "value"}, "additionalProperties": false,
				"properties": map[string]interface{}{
					"oid":   oid,
					"type":  map[string]interface{}{"enum": []string{"integer", "string", "oid", "ipaddress", "counter32", "gauge32", "timeticks"}},
					"value": map[string]interface{}{"type": []string{"string", "number"}},
				}}},
		},
	}
}

func (driver) Open(device iotsdk.Device) (iotsdk.Conn, error) {
	host, portText, err := net.SplitHostPort(device.Address)
	if err != nil {
		return nil, fmt.Errorf("address %q must be host:port (the usual SNMP port is 161)", device.Address)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("address %q: the port is not a number", device.Address)
	}
	options := iotsdk.Read(device.Options)
	client := &gosnmp.GoSNMP{
		Target: host, Port: uint16(port), Transport: "udp",
		Community:          options.String("community", "public"),
		Timeout:            options.Duration("timeout", 3*time.Second),
		Retries:            options.Int("retries", 1, 0, 10),
		ExponentialTimeout: false,
		MaxOids:            gosnmp.MaxOids,
	}
	switch options.OneOf("version", "2c", "1", "2c", "3") {
	case "1":
		client.Version = gosnmp.Version1
	case "2c":
		client.Version = gosnmp.Version2c
	case "3":
		client.Version = gosnmp.Version3
		client.SecurityModel = gosnmp.UserSecurityModel
		security := &gosnmp.UsmSecurityParameters{
			UserName:                 options.Required("username"),
			AuthenticationPassphrase: options.String("authPassword", ""),
			PrivacyPassphrase:        options.String("privPassword", ""),
		}
		switch options.OneOf("authProtocol", "", "", "MD5", "SHA", "SHA256", "SHA512") {
		case "MD5":
			security.AuthenticationProtocol = gosnmp.MD5
		case "SHA":
			security.AuthenticationProtocol = gosnmp.SHA
		case "SHA256":
			security.AuthenticationProtocol = gosnmp.SHA256
		case "SHA512":
			security.AuthenticationProtocol = gosnmp.SHA512
		default:
			security.AuthenticationProtocol = gosnmp.NoAuth
		}
		switch options.OneOf("privProtocol", "", "", "DES", "AES", "AES256") {
		case "DES":
			security.PrivacyProtocol = gosnmp.DES
		case "AES":
			security.PrivacyProtocol = gosnmp.AES
		case "AES256":
			security.PrivacyProtocol = gosnmp.AES256
		default:
			security.PrivacyProtocol = gosnmp.NoPriv
		}
		switch {
		case security.AuthenticationProtocol == gosnmp.NoAuth && security.PrivacyProtocol != gosnmp.NoPriv:
			return nil, fmt.Errorf("privProtocol needs an authProtocol too")
		case security.PrivacyProtocol != gosnmp.NoPriv:
			client.MsgFlags = gosnmp.AuthPriv
		case security.AuthenticationProtocol != gosnmp.NoAuth:
			client.MsgFlags = gosnmp.AuthNoPriv
		default:
			client.MsgFlags = gosnmp.NoAuthNoPriv
		}
		client.SecurityParameters = security
	}
	if client.Version != gosnmp.Version3 {
		// Read the v3 settings anyway, so that they are not reported as unknown.
		for _, name := range []string{"username", "authProtocol", "authPassword", "privProtocol", "privPassword"} {
			options.Has(name)
		}
	}
	if err := options.Err(); err != nil {
		return nil, err
	}
	return &conn{device: device, client: client}, nil
}

type conn struct {
	device    iotsdk.Device
	client    *gosnmp.GoSNMP
	connected bool
}

// SNMP runs over UDP, so "connecting" only prepares a socket.
func (c *conn) connect() error {
	if c.connected {
		return nil
	}
	if err := c.client.Connect(); err != nil {
		return iotsdk.DeviceError(err)
	}
	c.connected = true
	return nil
}

func (c *conn) Close() error {
	if c.connected && c.client.Conn != nil {
		c.connected = false
		return c.client.Conn.Close()
	}
	return nil
}

func (c *conn) failed(err error) error {
	if strings.Contains(err.Error(), "timeout") {
		return iotsdk.DeviceTimeout(err)
	}
	return iotsdk.DeviceError(err)
}

func (c *conn) Execute(ctx context.Context, call iotsdk.Call) (interface{}, error) {
	spec := iotsdk.Read(call.Spec)
	switch call.Kind {
	case "Get":
		single := spec.String("oid", "")
		var oids []string
		if list, isList := spec.Any("oids").([]interface{}); isList {
			for _, item := range list {
				oids = append(oids, fmt.Sprint(item))
			}
		}
		if err := spec.CallErr(); err != nil {
			return nil, err
		}
		if single != "" {
			oids = []string{single}
		}
		if len(oids) == 0 {
			return nil, iotsdk.CallErrorf("give oid or oids")
		}
		if err := c.connect(); err != nil {
			return nil, err
		}
		packet, err := c.client.Get(oids)
		if err != nil {
			return nil, c.failed(err)
		}
		if packet.Error != gosnmp.NoError {
			return nil, iotsdk.DeviceError(fmt.Errorf("the device answered %s", packet.Error))
		}
		values := map[string]interface{}{}
		for _, variable := range packet.Variables {
			values[strings.TrimPrefix(variable.Name, ".")] = value(variable)
		}
		if single != "" {
			if len(packet.Variables) != 1 {
				return nil, iotsdk.DeviceError(fmt.Errorf("the device answered with %d values for one oid", len(packet.Variables)))
			}
			if packet.Variables[0].Type == gosnmp.NoSuchObject || packet.Variables[0].Type == gosnmp.NoSuchInstance {
				return nil, iotsdk.NotFoundf("the device has no value at %s", single)
			}
			return value(packet.Variables[0]), nil
		}
		return values, nil

	case "Walk":
		root := spec.Required("oid")
		if err := spec.CallErr(); err != nil {
			return nil, err
		}
		if err := c.connect(); err != nil {
			return nil, err
		}
		walk := c.client.BulkWalkAll
		if c.client.Version == gosnmp.Version1 {
			walk = c.client.WalkAll // v1 has no bulk requests
		}
		variables, err := walk(root)
		if err != nil {
			return nil, c.failed(err)
		}
		rows := make([]interface{}, 0, len(variables))
		for _, variable := range variables {
			rows = append(rows, map[string]interface{}{"oid": strings.TrimPrefix(variable.Name, "."), "value": value(variable)})
		}
		return rows, nil

	case "Set":
		oid, kind, raw := spec.Required("oid"), spec.Required("type"), spec.Any("value")
		if err := spec.CallErr(); err != nil {
			return nil, err
		}
		variable, err := encode(oid, kind, raw)
		if err != nil {
			return nil, err
		}
		if err := c.connect(); err != nil {
			return nil, err
		}
		packet, err := c.client.Set([]gosnmp.SnmpPDU{variable})
		if err != nil {
			return nil, c.failed(err)
		}
		if packet.Error != gosnmp.NoError {
			return nil, iotsdk.CallErrorf("the device refused the value: %s", packet.Error)
		}
		return raw, nil
	}
	return nil, iotsdk.CallErrorf("snmp does not support kind %q", call.Kind)
}

// value converts an SNMP variable into something JSON can carry.
func value(variable gosnmp.SnmpPDU) interface{} {
	switch variable.Type {
	case gosnmp.OctetString:
		raw, _ := variable.Value.([]byte)
		for _, char := range string(raw) {
			if char == unicode.ReplacementChar || (unicode.IsControl(char) && !unicode.IsSpace(char)) {
				return hex.EncodeToString(raw) // binary, such as a MAC address
			}
		}
		return string(raw)
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return nil
	case gosnmp.ObjectIdentifier:
		return strings.TrimPrefix(fmt.Sprint(variable.Value), ".")
	case gosnmp.IPAddress:
		return fmt.Sprint(variable.Value)
	}
	switch typed := variable.Value.(type) {
	case int, int32, int64, uint, uint32, uint64, float32, float64, string, bool:
		return typed
	}
	return fmt.Sprint(gosnmp.ToBigInt(variable.Value))
}

func encode(oid, kind string, raw interface{}) (gosnmp.SnmpPDU, error) {
	variable := gosnmp.SnmpPDU{Name: oid}
	number, isNumber := raw.(float64)
	text, isText := raw.(string)
	needNumber := func() error {
		if !isNumber || number != float64(int64(number)) {
			return iotsdk.CallErrorf("value must be a whole number for type %s", kind)
		}
		return nil
	}
	switch kind {
	case "integer":
		if err := needNumber(); err != nil {
			return variable, err
		}
		variable.Type, variable.Value = gosnmp.Integer, int(number)
	case "counter32", "gauge32", "timeticks":
		if err := needNumber(); err != nil {
			return variable, err
		}
		if number < 0 || number > 4294967295 {
			return variable, iotsdk.CallErrorf("value does not fit in %s", kind)
		}
		variable.Type = map[string]gosnmp.Asn1BER{"counter32": gosnmp.Counter32, "gauge32": gosnmp.Gauge32, "timeticks": gosnmp.TimeTicks}[kind]
		variable.Value = uint32(number)
	case "string":
		if !isText {
			text = fmt.Sprint(raw)
		}
		variable.Type, variable.Value = gosnmp.OctetString, text
	case "oid":
		variable.Type, variable.Value = gosnmp.ObjectIdentifier, text
	case "ipaddress":
		if net.ParseIP(text) == nil {
			return variable, iotsdk.CallErrorf("value %q is not an IP address", text)
		}
		variable.Type, variable.Value = gosnmp.IPAddress, text
	default:
		return variable, iotsdk.CallErrorf("type %q is not supported", kind)
	}
	return variable, nil
}

func main() { iotsdk.Serve(driver{}) }
