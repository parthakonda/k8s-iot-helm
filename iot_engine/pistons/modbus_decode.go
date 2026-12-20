package pistons

import (
	"encoding/binary"
	"math"
	"strings"
)

// Register value types. The number is how many 16-bit registers one value
// takes.
var registerWidths = map[string]int{
	"uint16": 1, "int16": 1,
	"uint32": 2, "int32": 2, "float32": 2,
	"uint64": 4, "int64": 4, "float64": 4,
}

// Byte orders, named after how the bytes A B C D of a 32-bit value arrive.
var byteOrders = map[string]struct{ swapBytes, swapWords bool }{
	"ABCD": {false, false}, // big endian (Modbus default)
	"CDAB": {false, true},  // word swap
	"BADC": {true, false},  // byte swap
	"DCBA": {true, true},   // little endian
}

func checkRegisterType(valueType, byteOrder string, quantity int) error {
	if _, known := byteOrders[strings.ToUpper(byteOrder)]; !known {
		return callErrorf("spec.byteOrder %q is not one of ABCD, CDAB, BADC, DCBA", byteOrder)
	}
	switch strings.ToLower(valueType) {
	case "string", "raw":
		return nil
	case "number":
		if quantity > 4 {
			return callErrorf("type \"number\" reads at most 4 registers, got %d; use an explicit type such as uint16", quantity)
		}
		return nil
	}
	width, known := registerWidths[strings.ToLower(valueType)]
	if !known {
		return callErrorf("spec.type %q is not one of string, raw, number, uint16, int16, uint32, int32, float32, uint64, int64, float64", valueType)
	}
	if quantity%width != 0 {
		return callErrorf("spec.quantity must be a multiple of %d for type %s, got %d", width, valueType, quantity)
	}
	return nil
}

// decodeRegisters turns the raw bytes of a register read into a value.
//
//	string   the bytes as text, without trailing NULs and spaces
//	raw      the registers as a list of unsigned 16-bit numbers
//	number   all registers (up to 4) as one big-endian unsigned number
//	uint16, int16, uint32, int32, float32, uint64, int64, float64
//	         one value, or a list when quantity covers several
func decodeRegisters(raw []byte, valueType, byteOrder string) (interface{}, error) {
	valueType = strings.ToLower(valueType)
	if len(raw)%2 != 0 {
		return nil, callErrorf("device returned %d bytes, which is not a whole number of registers", len(raw))
	}
	switch valueType {
	case "string":
		return strings.TrimRight(string(raw), "\x00 "), nil
	case "raw":
		registers := make([]uint16, len(raw)/2)
		for i := range registers {
			registers[i] = binary.BigEndian.Uint16(raw[2*i:])
		}
		return registers, nil
	case "number":
		if len(raw) > 8 {
			return nil, callErrorf("type \"number\" reads at most 4 registers")
		}
		var number uint64
		for _, b := range raw {
			number = number<<8 | uint64(b)
		}
		return number, nil
	}

	width, known := registerWidths[valueType]
	order, orderKnown := byteOrders[strings.ToUpper(byteOrder)]
	if !known || !orderKnown {
		return nil, callErrorf("unsupported type %q or byteOrder %q", valueType, byteOrder)
	}
	size := width * 2
	if len(raw) == 0 || len(raw)%size != 0 {
		return nil, callErrorf("device returned %d bytes, expected a multiple of %d for type %s", len(raw), size, valueType)
	}
	values := make([]interface{}, 0, len(raw)/size)
	for offset := 0; offset < len(raw); offset += size {
		chunk := reorder(raw[offset:offset+size], order.swapBytes, order.swapWords)
		values = append(values, decodeValue(chunk, valueType))
	}
	if len(values) == 1 {
		return values[0], nil
	}
	return values, nil
}

// reorder returns the bytes of one value in big-endian order.
func reorder(chunk []byte, swapBytes, swapWords bool) []byte {
	out := make([]byte, len(chunk))
	words := len(chunk) / 2
	for word := 0; word < words; word++ {
		source := word
		if swapWords {
			source = words - 1 - word
		}
		high, low := chunk[2*source], chunk[2*source+1]
		if swapBytes {
			high, low = low, high
		}
		out[2*word], out[2*word+1] = high, low
	}
	return out
}

func decodeValue(bigEndian []byte, valueType string) interface{} {
	switch valueType {
	case "uint16":
		return binary.BigEndian.Uint16(bigEndian)
	case "int16":
		return int16(binary.BigEndian.Uint16(bigEndian))
	case "uint32":
		return binary.BigEndian.Uint32(bigEndian)
	case "int32":
		return int32(binary.BigEndian.Uint32(bigEndian))
	case "float32":
		return finite(float64(math.Float32frombits(binary.BigEndian.Uint32(bigEndian))))
	case "uint64":
		return binary.BigEndian.Uint64(bigEndian)
	case "int64":
		return int64(binary.BigEndian.Uint64(bigEndian))
	case "float64":
		return finite(math.Float64frombits(binary.BigEndian.Uint64(bigEndian)))
	}
	return nil
}

// finite maps NaN and infinity to nil, because JSON cannot carry them.
func finite(value float64) interface{} {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}
	return value
}

// decodeCoils unpacks coil bits (least significant bit first). One coil
// gives a boolean, several give a list of booleans.
func decodeCoils(raw []byte, quantity int) interface{} {
	coils := make([]bool, 0, quantity)
	for i := 0; i < quantity && i/8 < len(raw); i++ {
		coils = append(coils, raw[i/8]&(1<<uint(i%8)) != 0)
	}
	if len(coils) == 1 {
		return coils[0]
	}
	return coils
}

func coilValue(data interface{}) (bool, error) {
	switch typed := data.(type) {
	case bool:
		return typed, nil
	case float64:
		return typed != 0, nil
	}
	return false, callErrorf("spec.data must be true/false or 1/0 for a coil, got %v", data)
}

// registerValue converts a number into one 16-bit register. Fractions are
// cut off; negative values are stored in two's complement.
func registerValue(data interface{}) (uint16, error) {
	number, ok := data.(float64)
	if !ok || math.IsNaN(number) {
		return 0, callErrorf("spec.data must be a number for a register, got %v", data)
	}
	whole := math.Trunc(number)
	if whole < math.MinInt16 || whole > math.MaxUint16 {
		return 0, callErrorf("spec.data %v does not fit in a 16-bit register", data)
	}
	return uint16(int64(whole)), nil
}
