package contrib

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/spf13/cast"
)

// Helpers for device packages that read a block of registers in one request
// (type "raw": a list of 16-bit numbers) and pick it apart in the manifest:
//
//	{{- $r := render "ReadHoldingRegister" (dict "start" 300 "quantity" 20 "type" "raw") }}
//	counts: {{ regU32 $r 11 }}
//	flow:   {{ regF32 $r 13 "CDAB" }}
//	name:   {{ regText $r 0 8 | toJson }}
//
// Reading one block gives a consistent snapshot and costs one request.

// registers accepts the list a driver returned: []uint16 from a built-in
// driver, or a JSON list of numbers from a plugin.
func registers(list interface{}) ([]uint16, error) {
	switch typed := list.(type) {
	case []uint16:
		return typed, nil
	case []interface{}:
		out := make([]uint16, len(typed))
		for i, item := range typed {
			number, err := cast.ToFloat64E(item)
			if err != nil || number < 0 || number > math.MaxUint16 || number != math.Trunc(number) {
				return nil, fmt.Errorf("item %d of the register list is not a 16-bit number", i)
			}
			out[i] = uint16(number)
		}
		return out, nil
	}
	return nil, fmt.Errorf("expected a list of registers (read with type \"raw\"), got %T", list)
}

func slice(list interface{}, index interface{}, count int) ([]uint16, error) {
	all, err := registers(list)
	if err != nil {
		return nil, err
	}
	start := cast.ToInt(index)
	if start < 0 || count < 0 || start+count > len(all) {
		return nil, fmt.Errorf("registers %d to %d are outside the %d that were read", start, start+count-1, len(all))
	}
	return all[start : start+count], nil
}

// pair returns the two registers of a 32-bit value as high word, low word.
// order is "ABCD" (high word first, the default) or "CDAB" (low word first).
func pair(list interface{}, index interface{}, order []string) (uint32, error) {
	words, err := slice(list, index, 2)
	if err != nil {
		return 0, err
	}
	high, low := words[0], words[1]
	if len(order) > 0 {
		switch strings.ToUpper(order[0]) {
		case "", "ABCD":
		case "CDAB":
			high, low = low, high
		default:
			return 0, fmt.Errorf("byte order %q is not ABCD or CDAB", order[0])
		}
	}
	return uint32(high)<<16 | uint32(low), nil
}

func regU32(list interface{}, index interface{}, order ...string) (uint32, error) {
	return pair(list, index, order)
}

func regF32(list interface{}, index interface{}, order ...string) (float64, error) {
	bits, err := pair(list, index, order)
	if err != nil {
		return 0, err
	}
	value := float64(math.Float32frombits(bits))
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, fmt.Errorf("registers at %v do not hold a number", index)
	}
	// Show a float32 as it was meant (0.5, not 0.5000000149).
	return cast.ToFloat64(fmt.Sprintf("%g", float32(value))), nil
}

// regText reads text stored as two 8-bit characters per register, upper
// byte first, ending at the first NUL.
func regText(list interface{}, index interface{}, count int) (string, error) {
	words, err := slice(list, index, count)
	if err != nil {
		return "", err
	}
	raw := make([]byte, 0, 2*len(words))
	for _, word := range words {
		raw = binary.BigEndian.AppendUint16(raw, word)
	}
	if end := strings.IndexByte(string(raw), 0); end >= 0 {
		raw = raw[:end]
	}
	return strings.TrimSpace(string(raw)), nil
}

// regUTF16 reads text stored as one 16-bit character per register
// ("double-byte characters"), ending at the first zero.
func regUTF16(list interface{}, index interface{}, count int) (string, error) {
	words, err := slice(list, index, count)
	if err != nil {
		return "", err
	}
	for i, word := range words {
		if word == 0 {
			words = words[:i]
			break
		}
	}
	return strings.TrimSpace(string(utf16.Decode(words))), nil
}

// toUTF16 turns text into count registers of one 16-bit character each,
// padded with zeros: the reverse of regUTF16, for writing.
func toUTF16(text string, count int) ([]interface{}, error) {
	units := utf16.Encode([]rune(text))
	if len(units) > count {
		return nil, fmt.Errorf("%q is longer than %d characters", text, count)
	}
	out := make([]interface{}, count)
	for i := range out {
		out[i] = 0
		if i < len(units) {
			out[i] = int(units[i])
		}
	}
	return out, nil
}

// regHi and regLo split a register that packs two numbers, such as
// "month, day" or "minutes, seconds", into its upper and lower byte.
func regHi(value interface{}) int { return cast.ToInt(value) >> 8 & 0xFF }
func regLo(value interface{}) int { return cast.ToInt(value) & 0xFF }

// regBit reports whether one bit of a register is set (bit 0 is the lowest).
func regBit(value interface{}, bit int) bool {
	return bit >= 0 && bit < 16 && cast.ToInt(value)>>uint(bit)&1 == 1
}

// pause waits, for devices that need a moment between two steps:
//
//	{{- $_ := pause "200ms" }}
//
// It is capped at ten seconds, so a manifest cannot stall a request for long.
func pause(duration string) (string, error) {
	wait, err := time.ParseDuration(duration)
	if err != nil || wait < 0 {
		return "", fmt.Errorf("pause: %q is not a duration such as \"200ms\"", duration)
	}
	if wait > 10*time.Second {
		wait = 10 * time.Second
	}
	time.Sleep(wait)
	return "", nil
}

func init() {
	for name, function := range map[string]interface{}{
		"regU32": regU32, "regF32": regF32, "regText": regText, "regUTF16": regUTF16, "toUTF16": toUTF16,
		"regHi": regHi, "regLo": regLo, "regBit": regBit, "pause": pause,
	} {
		ContributedFuncMaps[name] = function
	}
	FuncMap = GetAllFuncMaps()
}
