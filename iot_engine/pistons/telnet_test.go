package pistons

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"iot_engine/simulators"
)

func openTelnet(t *testing.T, address string, options map[string]interface{}) Conn {
	t.Helper()
	driver, found := Lookup("telnet")
	if !found {
		t.Fatal("telnet driver is not registered")
	}
	conn, err := driver.Open(Device{Name: "sim", Protocol: "telnet", Address: address, Options: options})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

func command(value string) map[string]interface{} {
	return map[string]interface{}{"command": map[string]interface{}{"value": value}}
}

func TestTelnetReadAndWrite(t *testing.T) {
	device, err := simulators.NewTelnet("127.0.0.1:0", func(line string) (string, bool) {
		switch line {
		case "@":
			return `I4 A "B123456789"`, true
		case "I2":
			return `I2 A "XS204 220.0090 g"`, true
		case "I0":
			return "I0 B 0 \"I0\"\r\nI0 B 0 \"I1\"\r\nI0 A 0 \"I2\"", true // three lines
		case "D \"HELLO\"":
			return "D A", true
		}
		return "ES", true
	})
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	conn := openTelnet(t, device.Addr(), map[string]interface{}{"timeout": "1s", "onConnect": "@"})

	if got := run(t, conn, "Read", command("I2")); got != `I2 A "XS204 220.0090 g"` {
		t.Errorf("I2: got %#v", got)
	}
	// A Write does not wait for the answer, and that answer ("D A") must not
	// be taken for the reply to the next command.
	if got := run(t, conn, "Write", command(`D "HELLO"`)); got != nil {
		t.Errorf("write: got %#v, want nil", got)
	}
	time.Sleep(50 * time.Millisecond)
	want := "I0 B 0 \"I0\"\r\nI0 B 0 \"I1\"\r\nI0 A 0 \"I2\""
	if got := run(t, conn, "Read", command("I0")); got != want {
		t.Errorf("multi-line reply: got %#v", got)
	}
	if got := device.Received(); !reflect.DeepEqual(got, []string{"@", "I2", `D "HELLO"`, "I0"}) {
		t.Errorf("device received %#v", got)
	}

	// The device restarts: the next call reconnects (and resets again).
	device.DropConnections()
	if got := run(t, conn, "Read", command("I2")); got != `I2 A "XS204 220.0090 g"` {
		t.Errorf("after reconnect: got %#v", got)
	}
}

func TestTelnetRejectsLineBreaks(t *testing.T) {
	conn := openTelnet(t, "127.0.0.1:1", nil)
	_, err := conn.Execute(context.Background(), Call{Kind: "Write", Spec: command("D \"x\"\r\n@")})
	var callErr *CallError
	if !errors.As(err, &callErr) {
		t.Fatalf("want a CallError, got %v", err)
	}
}

func TestTelnetTimeout(t *testing.T) {
	silent, err := simulators.NewTelnet("127.0.0.1:0", func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	conn := openTelnet(t, silent.Addr(), map[string]interface{}{"timeout": "200ms"})

	started := time.Now()
	_, err = conn.Execute(context.Background(), Call{Kind: "Read", Spec: command("I2")})
	var deviceErr *DeviceError
	if !errors.As(err, &deviceErr) || !deviceErr.Timeout {
		t.Fatalf("want a timeout DeviceError, got %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("the read should give up after the timeout, took %v", elapsed)
	}
}
