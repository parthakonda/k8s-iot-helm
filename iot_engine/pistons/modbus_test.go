package pistons

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/creack/pty"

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

// The kinds that carry several values, checked over each transport.
func exerciseModbus(t *testing.T, conn Conn, device *simulators.Modbus) {
	t.Helper()
	spec := func(pairs ...interface{}) map[string]interface{} {
		result := map[string]interface{}{}
		for i := 0; i < len(pairs); i += 2 {
			result[pairs[i].(string)] = pairs[i+1]
		}
		return result
	}
	device.SetInput(10, 0x4120, 0x0000) // 10.0 as float32
	device.SetDiscreteInput(3, true)

	if got := run(t, conn, "ReadInputRegister", spec("start", 10.0, "quantity", 2.0, "type", "float32")); got != float64(10) {
		t.Errorf("float32 read: got %#v", got)
	}
	want := []bool{false, false, false, true}
	if got := run(t, conn, "ReadDiscreteInput", spec("start", 0.0, "quantity", 4.0)); !reflect.DeepEqual(got, want) {
		t.Errorf("discrete inputs: got %#v", got)
	}
	if got := run(t, conn, "WriteCoils", spec("start", 20.0, "data", []interface{}{true, 0.0, 1.0})); got != 3 {
		t.Errorf("write coils: got %#v", got)
	}
	if !device.Coil(20) || device.Coil(21) || !device.Coil(22) {
		t.Errorf("coils 20-22 = %v %v %v", device.Coil(20), device.Coil(21), device.Coil(22))
	}
	if got := run(t, conn, "WriteRegisters", spec("start", 30.0, "data", []interface{}{1.0, 2.0, 65535.0})); got != 3 {
		t.Errorf("write registers: got %#v", got)
	}
	if device.Holding(30) != 1 || device.Holding(31) != 2 || device.Holding(32) != 65535 {
		t.Errorf("registers 30-32 = %d %d %d", device.Holding(30), device.Holding(31), device.Holding(32))
	}
	// One 32-bit float takes two registers; word-swapped it arrives low word first.
	run(t, conn, "WriteRegisters", spec("start", 40.0, "data", 10.0, "type", "float32", "byteOrder", "CDAB"))
	if device.Holding(40) != 0x0000 || device.Holding(41) != 0x4120 {
		t.Errorf("float32 CDAB: registers 40-41 = %#x %#x", device.Holding(40), device.Holding(41))
	}
	if got := run(t, conn, "ReadHoldingRegister", spec("start", 40.0, "quantity", 2.0, "type", "float32", "byteOrder", "CDAB")); got != float64(10) {
		t.Errorf("float32 CDAB read back: got %#v", got)
	}
	run(t, conn, "WriteRegisters", spec("start", 50.0, "data", "LAB-7", "type", "string"))
	if got := run(t, conn, "ReadHoldingRegister", spec("start", 50.0, "quantity", 3.0)); got != "LAB-7" {
		t.Errorf("text read back: got %#v", got)
	}
	var callErr *CallError
	if _, err := conn.Execute(context.Background(), Call{Kind: "WriteRegisters", Spec: spec("start", 0.0, "data", 70000.0)}); !errors.As(err, &callErr) {
		t.Errorf("value too large for uint16: want a CallError, got %v", err)
	}
}

func TestModbusTCPMultiWrites(t *testing.T) {
	device, err := simulators.NewModbus("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	exerciseModbus(t, openModbus(t, device.Addr(), map[string]interface{}{"timeout": "1s"}), device)
}

func TestModbusRTUOverTCP(t *testing.T) {
	device, err := simulators.NewModbusRTUOverTCP("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	conn := openModbus(t, device.Addr(), map[string]interface{}{"transport": "rtu-over-tcp", "slaveId": float64(17), "timeout": "1s"})
	exerciseModbus(t, conn, device)

	device.DropConnections()
	device.SetInput(0, 42)
	if got := run(t, conn, "ReadInputRegister", map[string]interface{}{"start": 0.0, "quantity": 1.0, "type": "uint16"}); got != uint16(42) {
		t.Errorf("after reconnect: got %#v", got)
	}
}

// Modbus RTU on a serial port, with a pseudo-terminal as the cable.
func TestModbusRTUSerial(t *testing.T) {
	deviceEnd, agentEnd, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal available: %v", err)
	}
	defer deviceEnd.Close()
	defer agentEnd.Close()
	device := simulators.NewModbusRTU(deviceEnd)

	driver, _ := Lookup("modbus")
	conn, err := driver.Open(Device{Name: "sim", Protocol: "modbus", Address: agentEnd.Name(), Options: map[string]interface{}{
		"transport": "rtu", "slaveId": float64(17), "timeout": "1s", "baudRate": float64(115200), "parity": "none",
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exerciseModbus(t, conn, device)
}

func TestModbusTransportIsChecked(t *testing.T) {
	driver, _ := Lookup("modbus")
	for _, device := range []Device{
		{Address: "127.0.0.1:502", Options: map[string]interface{}{"transport": "udp"}},
		{Address: "/dev/ttyUSB0", Options: map[string]interface{}{"transport": "tcp"}},
		{Address: "/dev/ttyUSB0", Options: map[string]interface{}{"transport": "rtu", "parity": "mark"}},
	} {
		device.Name, device.Protocol = "bad", "modbus"
		if _, err := driver.Open(device); err == nil {
			t.Errorf("%v %v should be rejected", device.Address, device.Options)
		}
	}
}
