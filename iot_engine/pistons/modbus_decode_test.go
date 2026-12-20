package pistons

import (
	"errors"
	"reflect"
	"testing"
)

func TestDecodeRegisters(t *testing.T) {
	cases := []struct {
		name      string
		raw       []byte
		valueType string
		byteOrder string
		want      interface{}
	}{
		{"text is trimmed", []byte("SN12\x00\x00"), "string", "ABCD", "SN12"},
		{"text ends at the first NUL", []byte("6015\x00\x00XY"), "string", "ABCD", "6015"},
		{"raw registers", []byte{0x00, 0x01, 0xFF, 0xFF}, "raw", "ABCD", []uint16{1, 65535}},
		{"number, one register", []byte{0x07, 0xE9}, "number", "ABCD", uint64(2025)},
		{"number, two registers", []byte{0x00, 0x01, 0x00, 0x00}, "number", "ABCD", uint64(65536)},
		{"uint16", []byte{0xFF, 0xFE}, "uint16", "ABCD", uint16(65534)},
		{"int16 negative", []byte{0xFF, 0xFE}, "int16", "ABCD", int16(-2)},
		{"uint32 big endian", []byte{0x12, 0x34, 0x56, 0x78}, "uint32", "ABCD", uint32(0x12345678)},
		{"uint32 word swap", []byte{0x56, 0x78, 0x12, 0x34}, "uint32", "CDAB", uint32(0x12345678)},
		{"uint32 byte swap", []byte{0x34, 0x12, 0x78, 0x56}, "uint32", "BADC", uint32(0x12345678)},
		{"uint32 little endian", []byte{0x78, 0x56, 0x34, 0x12}, "uint32", "DCBA", uint32(0x12345678)},
		{"int32 negative", []byte{0xFF, 0xFF, 0xFF, 0xFE}, "int32", "ABCD", int32(-2)},
		{"float32", []byte{0x41, 0x20, 0x00, 0x00}, "float32", "ABCD", float64(10)},
		{"float32 word swap", []byte{0x00, 0x00, 0x41, 0x20}, "float32", "CDAB", float64(10)},
		{"float32 NaN becomes null", []byte{0x7F, 0xC0, 0x00, 0x00}, "float32", "ABCD", nil},
		{"float64", []byte{0x40, 0x24, 0, 0, 0, 0, 0, 0}, "float64", "ABCD", float64(10)},
		{"several values give a list", []byte{0x00, 0x01, 0x00, 0x02}, "uint16", "ABCD", []interface{}{uint16(1), uint16(2)}},
		{"type and order ignore case", []byte{0x00, 0x00, 0x00, 0x01}, "UInt32", "cdab", uint32(0x00010000)},
	}
	for _, test := range cases {
		got, err := decodeRegisters(test.raw, test.valueType, test.byteOrder)
		if err != nil {
			t.Errorf("%s: unexpected error %v", test.name, err)
			continue
		}
		if !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got %#v, want %#v", test.name, got, test.want)
		}
	}
}

func TestCheckRegisterType(t *testing.T) {
	invalid := []struct {
		valueType, byteOrder string
		quantity             int
	}{
		{"uint32", "ABCD", 3},  // not a multiple of 2 registers
		{"float64", "ABCD", 2}, // needs 4 registers
		{"number", "ABCD", 5},  // would overflow
		{"decimal", "ABCD", 1}, // unknown type
		{"uint16", "ABDC", 1},  // unknown byte order
	}
	for _, test := range invalid {
		err := checkRegisterType(test.valueType, test.byteOrder, test.quantity)
		var callErr *CallError
		if !errors.As(err, &callErr) {
			t.Errorf("%s/%s/%d: want a CallError, got %v", test.valueType, test.byteOrder, test.quantity, err)
		}
	}
	if err := checkRegisterType("uint32", "CDAB", 4); err != nil {
		t.Errorf("uint32 x 4 registers should be accepted: %v", err)
	}
}

func TestDecodeCoils(t *testing.T) {
	if got := decodeCoils([]byte{0x01}, 1); got != true {
		t.Errorf("single coil: got %#v", got)
	}
	want := []bool{true, false, true, false, false, false, false, false, true, true}
	if got := decodeCoils([]byte{0x05, 0x03}, 10); !reflect.DeepEqual(got, want) {
		t.Errorf("ten coils: got %#v, want %#v", got, want)
	}
}

func TestRegisterValue(t *testing.T) {
	valid := map[float64]uint16{0: 0, 60: 60, 100.99: 100, 65535: 65535, -1: 0xFFFF, -32768: 0x8000}
	for input, want := range valid {
		got, err := registerValue(input)
		if err != nil || got != want {
			t.Errorf("registerValue(%v) = %v, %v; want %v", input, got, err, want)
		}
	}
	for _, input := range []interface{}{float64(65536), float64(-32769), "12", nil, true} {
		if _, err := registerValue(input); err == nil {
			t.Errorf("registerValue(%#v) should fail", input)
		}
	}
}

// YAML turns a bare N into false, so "parity: N" reaches the driver as a
// boolean. It must still mean: no parity.
func TestSerialParityAsYAMLReadsIt(t *testing.T) {
	for written, want := range map[interface{}]string{false: "N", "N": "N", "none": "N", "even": "E", "O": "O"} {
		line, err := serialSettings(map[string]interface{}{"parity": written}, 19200, "E")
		if err != nil || line.parity != want {
			t.Errorf("parity %v: got %q, %v; want %q", written, line.parity, err, want)
		}
	}
	if line, _ := serialSettings(map[string]interface{}{}, 19200, "E"); line.parity != "E" {
		t.Errorf("default parity: %q", line.parity)
	}
	for _, written := range []interface{}{true, "mark"} {
		if _, err := serialSettings(map[string]interface{}{"parity": written}, 19200, "E"); err == nil {
			t.Errorf("parity %v should be rejected", written)
		}
	}
}
