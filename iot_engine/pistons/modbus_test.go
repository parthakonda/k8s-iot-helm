package pistons

import (
	"context"
	"errors"
	"testing"

	"iot_engine/simulators"
)

func openModbus(t *testing.T, address string, options map[string]interface{}) Conn {
	t.Helper()
	driver, found := Lookup("modbus")
	if !found {
		t.Fatal("modbus driver is not registered")
	}
	conn, err := driver.Open(Device{Name: "sim", Protocol: "modbus", Address: address, Options: options})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func run(t *testing.T, conn Conn, kind string, spec map[string]interface{}) interface{} {
	t.Helper()
	output, err := conn.Execute(context.Background(), Call{Kind: kind, Spec: spec})
	if err != nil {
		t.Fatalf("%s %v: %v", kind, spec, err)
	}
	return output
}

func TestModbusReadAndWrite(t *testing.T) {
	device, err := simulators.NewModbus("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	device.SetInputString(204, 7, "SN12345")
	device.SetInput(222, 0x0000, 0x011B)
	conn := openModbus(t, device.Addr(), map[string]interface{}{"slaveId": float64(238), "timeout": "1s"})

	spec := func(pairs ...interface{}) map[string]interface{} {
		result := map[string]interface{}{}
		for i := 0; i < len(pairs); i += 2 {
			result[pairs[i].(string)] = pairs[i+1]
		}
		return result
	}
	if got := run(t, conn, "ReadInputRegister", spec("start", 204.0, "quantity", 7.0)); got != "SN12345" {
		t.Errorf("serial number: got %#v", got)
	}
	if got := run(t, conn, "readinputregister", spec("start", 222.0, "quantity", 2.0, "type", "uint32")); got != uint32(283) {
		t.Errorf("flow rate: got %#v", got)
	}
	if got := run(t, conn, "WriteRegister", spec("start", 3.0, "data", 10.7)); got != uint16(10) {
		t.Errorf("write register: got %#v", got)
	}
	if device.Holding(3) != 10 {
		t.Errorf("holding register 3 = %d, want 10", device.Holding(3))
	}
	if got := run(t, conn, "ReadHoldingRegister", spec("start", 3.0, "quantity", 1.0, "type", "uint16")); got != uint16(10) {
		t.Errorf("read back: got %#v", got)
	}
	if got := run(t, conn, "WriteCoil", spec("start", 8.0, "data", 1.0)); got != true || !device.Coil(8) {
		t.Errorf("write coil: got %#v, device has %v", got, device.Coil(8))
	}
	if got := run(t, conn, "ReadCoil", spec("start", 8.0, "quantity", 1.0)); got != true {
		t.Errorf("read coil: got %#v", got)
	}
	run(t, conn, "WriteCoil", spec("start", 8.0, "data", false))
	if device.Coil(8) {
		t.Error("coil 8 should be off")
	}

	// A bad spec never reaches the device.
	_, err = conn.Execute(context.Background(), Call{Kind: "ReadCoil", Spec: spec("start", 70000.0, "quantity", 1.0)})
	var callErr *CallError
	if !errors.As(err, &callErr) {
		t.Errorf("out-of-range address: want a CallError, got %v", err)
	}
}

func TestModbusReconnects(t *testing.T) {
	device, err := simulators.NewModbus("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	device.SetInput(0, 42)
	conn := openModbus(t, device.Addr(), map[string]interface{}{"timeout": "1s"})
	read := map[string]interface{}{"start": 0.0, "quantity": 1.0, "type": "uint16"}

	if got := run(t, conn, "ReadInputRegister", read); got != uint16(42) {
		t.Fatalf("first read: got %#v", got)
	}
	// The device restarts: the next call must still work.
	device.DropConnections()
	if got := run(t, conn, "ReadInputRegister", read); got != uint16(42) {
		t.Fatalf("read after reconnect: got %#v", got)
	}
}

func TestModbusUnreachable(t *testing.T) {
	device, err := simulators.NewModbus("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := device.Addr()
	device.Close()

	// Opening must not need the device...
	conn := openModbus(t, address, map[string]interface{}{"timeout": "500ms"})
	// ...and using it reports a device error instead of crashing.
	_, err = conn.Execute(context.Background(), Call{Kind: "ReadCoil", Spec: map[string]interface{}{"start": 0.0, "quantity": 1.0}})
	var deviceErr *DeviceError
	if !errors.As(err, &deviceErr) {
		t.Fatalf("want a DeviceError, got %v", err)
	}
}

func TestUnknownOptionIsRejected(t *testing.T) {
	driver, _ := Lookup("modbus")
	_, err := driver.Open(Device{Name: "typo", Protocol: "modbus", Address: "127.0.0.1:1", Options: map[string]interface{}{"slaveID": 1.0}})
	if err == nil {
		t.Fatal("a misspelled option should be rejected")
	}
}
