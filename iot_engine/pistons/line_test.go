package pistons

import (
	"context"
	"errors"
	"testing"

	"github.com/creack/pty"

	"iot_engine/simulators"
)

func balance(command string) (string, bool) {
	switch command {
	case "@":
		return `I4 A "B123456789"`, true
	case "I2":
		return `I2 A "XS204 220.0090 g"`, true
	case "SI":
		return "S D      12.3456 g", true
	}
	return "ES", true
}

// A text device on a serial port, with a pseudo-terminal as the cable.
func TestSerialReadAndWrite(t *testing.T) {
	deviceEnd, agentEnd, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal available: %v", err)
	}
	defer deviceEnd.Close()
	defer agentEnd.Close()
	go simulators.ServeLines(deviceEnd, balance)

	driver, found := Lookup("serial")
	if !found {
		t.Fatal("serial driver is not registered")
	}
	conn, err := driver.Open(Device{Name: "sim", Protocol: "serial", Address: agentEnd.Name(), Options: map[string]interface{}{
		"baudRate": float64(9600), "timeout": "1s", "onConnect": "@",
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if got := run(t, conn, "Read", command("I2")); got != `I2 A "XS204 220.0090 g"` {
		t.Errorf("I2: got %#v", got)
	}
	if got := run(t, conn, "Write", command("Z")); got != nil {
		t.Errorf("write: got %#v, want nil", got)
	}
	if got := run(t, conn, "Read", command("SI")); got != "S D      12.3456 g" {
		t.Errorf("SI: got %#v", got)
	}
}

func TestSerialPortMissing(t *testing.T) {
	driver, _ := Lookup("serial")
	conn, err := driver.Open(Device{Name: "gone", Protocol: "serial", Address: "/dev/ttyDOESNOTEXIST"})
	if err != nil {
		t.Fatalf("opening must not need the port: %v", err)
	}
	_, err = conn.Execute(context.Background(), Call{Kind: "Read", Spec: command("I2")})
	var deviceErr *DeviceError
	if !errors.As(err, &deviceErr) {
		t.Fatalf("want a DeviceError, got %v", err)
	}
}

func TestSCPI(t *testing.T) {
	instrument, err := simulators.NewTelnet("127.0.0.1:0", func(line string) (string, bool) {
		switch line {
		case "*IDN?":
			return "ACME,DMM-6500,04310001,1.7.12", true
		case "MEAS:VOLT:DC?":
			return "+1.23456789E+00", true
		}
		return "", false // commands have no answer
	})
	if err != nil {
		t.Fatal(err)
	}
	defer instrument.Close()
	driver, found := Lookup("scpi")
	if !found {
		t.Fatal("scpi driver is not registered")
	}
	conn, err := driver.Open(Device{Name: "dmm", Protocol: "scpi", Address: instrument.Addr(), Options: map[string]interface{}{"timeout": "1s"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	query := func(text string) map[string]interface{} { return map[string]interface{}{"command": text} }
	if got := run(t, conn, "Query", query("*IDN?")); got != "ACME,DMM-6500,04310001,1.7.12" {
		t.Errorf("*IDN?: got %#v", got)
	}
	if got := run(t, conn, "Command", query("CONF:VOLT:DC 10")); got != nil {
		t.Errorf("command: got %#v", got)
	}
	if got := run(t, conn, "Query", query("MEAS:VOLT:DC?")); got != "+1.23456789E+00" {
		t.Errorf("measure: got %#v", got)
	}
	var callErr *CallError
	if _, err := conn.Execute(context.Background(), Call{Kind: "Query", Spec: query("*IDN?\n*RST")}); !errors.As(err, &callErr) {
		t.Errorf("two commands in one: want a CallError, got %v", err)
	}
}
