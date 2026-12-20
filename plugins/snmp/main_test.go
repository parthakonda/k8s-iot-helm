package main

import (
	"context"
	"errors"
	"net"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/gosnmp/gosnmp"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
)

// agent is a tiny SNMP v2c agent for the tests: Get, GetNext, GetBulk, Set.
type agent struct {
	socket *net.UDPConn
	lock   sync.Mutex
	values map[string]gosnmp.SnmpPDU
}

func startAgent(t *testing.T) *agent {
	t.Helper()
	socket, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	simulated := &agent{socket: socket, values: map[string]gosnmp.SnmpPDU{}}
	for _, variable := range []gosnmp.SnmpPDU{
		{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: "Simulated UPS 3000"},
		{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(123456)},
		{Name: ".1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: "ups-01"},
		{Name: ".1.3.6.1.2.1.33.1.2.4.0", Type: gosnmp.Integer, Value: 87},
	} {
		simulated.values[variable.Name] = variable
	}
	go simulated.serve()
	t.Cleanup(func() { socket.Close() })
	return simulated
}

func oidLess(a, b string) bool {
	left, right := strings.Split(strings.Trim(a, "."), "."), strings.Split(strings.Trim(b, "."), ".")
	for i := 0; i < len(left) && i < len(right); i++ {
		if left[i] != right[i] {
			var x, y int
			for _, c := range left[i] {
				x = x*10 + int(c-'0')
			}
			for _, c := range right[i] {
				y = y*10 + int(c-'0')
			}
			return x < y
		}
	}
	return len(left) < len(right)
}

func (a *agent) next(oid string) gosnmp.SnmpPDU {
	names := make([]string, 0, len(a.values))
	for name := range a.values {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool { return oidLess(names[i], names[j]) })
	for _, name := range names {
		if oidLess(oid, name) {
			return a.values[name]
		}
	}
	return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.EndOfMibView}
}

func (a *agent) serve() {
	decoder := &gosnmp.GoSNMP{Version: gosnmp.Version2c}
	buffer := make([]byte, 65535)
	for {
		size, sender, err := a.socket.ReadFromUDP(buffer)
		if err != nil {
			return
		}
		request, err := decoder.SnmpDecodePacket(buffer[:size])
		if err != nil {
			continue
		}
		reply := &gosnmp.SnmpPacket{Version: request.Version, Community: request.Community, PDUType: gosnmp.GetResponse, RequestID: request.RequestID}
		a.lock.Lock()
		switch request.PDUType {
		case gosnmp.GetRequest:
			for _, asked := range request.Variables {
				if found, ok := a.values[asked.Name]; ok {
					reply.Variables = append(reply.Variables, found)
				} else {
					reply.Variables = append(reply.Variables, gosnmp.SnmpPDU{Name: asked.Name, Type: gosnmp.NoSuchObject})
				}
			}
		case gosnmp.GetNextRequest:
			for _, asked := range request.Variables {
				reply.Variables = append(reply.Variables, a.next(asked.Name))
			}
		case gosnmp.GetBulkRequest:
			for _, asked := range request.Variables {
				current := asked.Name
				for i := uint32(0); i < request.MaxRepetitions && i < 20; i++ {
					found := a.next(current)
					reply.Variables = append(reply.Variables, found)
					if found.Type == gosnmp.EndOfMibView {
						break
					}
					current = found.Name
				}
			}
		case gosnmp.SetRequest:
			for _, asked := range request.Variables {
				if _, writable := a.values[asked.Name]; !writable {
					reply.Error, reply.ErrorIndex = gosnmp.NotWritable, 1
				} else {
					a.values[asked.Name] = asked
				}
				reply.Variables = append(reply.Variables, asked)
			}
		}
		a.lock.Unlock()
		if encoded, err := reply.MarshalMsg(); err == nil {
			a.socket.WriteToUDP(encoded, sender)
		}
	}
}

func openDevice(t *testing.T, address string, options map[string]interface{}) iotsdk.Conn {
	t.Helper()
	conn, err := driver{}.Open(iotsdk.Device{Name: "ups", Protocol: "snmp", Address: address, Options: options})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestGetWalkSet(t *testing.T) {
	simulated := startAgent(t)
	conn := openDevice(t, simulated.socket.LocalAddr().String(), map[string]interface{}{"timeout": "1s", "retries": 0.0})
	run := func(kind string, spec map[string]interface{}) (interface{}, error) {
		return conn.Execute(context.Background(), iotsdk.Call{Kind: kind, Spec: spec})
	}

	if got, err := run("Get", map[string]interface{}{"oid": "1.3.6.1.2.1.1.1.0"}); err != nil || got != "Simulated UPS 3000" {
		t.Errorf("Get one: %v, %v", got, err)
	}
	got, err := run("Get", map[string]interface{}{"oids": []interface{}{"1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.33.1.2.4.0"}})
	if err != nil || !reflect.DeepEqual(got, map[string]interface{}{"1.3.6.1.2.1.1.5.0": "ups-01", "1.3.6.1.2.1.33.1.2.4.0": 87}) {
		t.Errorf("Get several: %#v, %v", got, err)
	}
	var typed *iotsdk.Error
	if _, err := run("Get", map[string]interface{}{"oid": "1.3.6.1.2.1.99.0"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorNotFound {
		t.Errorf("Get of a missing oid: want not found, got %v", err)
	}

	rows, err := run("Walk", map[string]interface{}{"oid": "1.3.6.1.2.1.1"})
	list, _ := rows.([]interface{})
	if err != nil || len(list) != 3 || list[0].(map[string]interface{})["value"] != "Simulated UPS 3000" || list[2].(map[string]interface{})["oid"] != "1.3.6.1.2.1.1.5.0" {
		t.Errorf("Walk: %#v, %v", rows, err)
	}

	if _, err := run("Set", map[string]interface{}{"oid": "1.3.6.1.2.1.1.5.0", "type": "string", "value": "ups-lab"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := run("Get", map[string]interface{}{"oid": "1.3.6.1.2.1.1.5.0"}); got != "ups-lab" {
		t.Errorf("after Set: %v", got)
	}
	if _, err := run("Set", map[string]interface{}{"oid": "1.3.6.1.2.1.77.0", "type": "integer", "value": 1.0}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("Set of a read-only oid: want a call error, got %v", err)
	}
	if _, err := run("Set", map[string]interface{}{"oid": "1.3.6.1.2.1.1.5.0", "type": "integer", "value": "seven"}); !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorCall {
		t.Errorf("Set with the wrong value type: want a call error, got %v", err)
	}
}

func TestSilentDeviceTimesOut(t *testing.T) {
	silent, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer silent.Close()
	conn := openDevice(t, silent.LocalAddr().String(), map[string]interface{}{"timeout": "200ms", "retries": 0.0})
	_, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "Get", Spec: map[string]interface{}{"oid": "1.3.6.1.2.1.1.1.0"}})
	var typed *iotsdk.Error
	if !errors.As(err, &typed) || typed.Kind != iotsdk.ErrorDevice || !typed.Timeout {
		t.Errorf("want a device timeout, got %v", err)
	}
}

func TestOptionsAreChecked(t *testing.T) {
	for name, options := range map[string]map[string]interface{}{
		"misspelled":           {"comunity": "x"},
		"unknown version":      {"version": "4"},
		"v3 without a user":    {"version": "3"},
		"privacy without auth": {"version": "3", "username": "u", "privProtocol": "AES", "privPassword": "p"},
		"retries out of range": {"retries": 99.0},
	} {
		if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "127.0.0.1:161", Options: options}); err == nil {
			t.Errorf("%s: should be rejected", name)
		}
	}
	if _, err := (driver{}).Open(iotsdk.Device{Name: "x", Address: "127.0.0.1:161", Options: map[string]interface{}{
		"version": "3", "username": "monitor", "authProtocol": "SHA", "authPassword": "authpass1", "privProtocol": "AES", "privPassword": "privpass1"}}); err != nil {
		t.Errorf("a complete v3 device should open: %v", err)
	}
}

// Against a real agent (net-snmp's snmpd), when one is given.
func TestRealAgent(t *testing.T) {
	address := os.Getenv("IOT_TEST_SNMP_ADDR")
	if address == "" {
		t.Skip("IOT_TEST_SNMP_ADDR is not set")
	}
	conn := openDevice(t, address, map[string]interface{}{"community": os.Getenv("IOT_TEST_SNMP_COMMUNITY"), "timeout": "2s"})
	description, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "Get", Spec: map[string]interface{}{"oid": "1.3.6.1.2.1.1.1.0"}})
	if text, _ := description.(string); err != nil || text == "" {
		t.Fatalf("sysDescr: %v, %v", description, err)
	}
	rows, err := conn.Execute(context.Background(), iotsdk.Call{Kind: "Walk", Spec: map[string]interface{}{"oid": "1.3.6.1.2.1.1"}})
	if list, _ := rows.([]interface{}); err != nil || len(list) < 3 {
		t.Fatalf("walk of the system group: %v, %v", rows, err)
	}
	t.Logf("sysDescr: %v", description)
}
