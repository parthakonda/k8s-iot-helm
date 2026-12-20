package contrib

import (
	"reflect"
	"testing"
)

func TestRegisterHelpers(t *testing.T) {
	block := []uint16{0x4D45, 0x5400, 0x0001, 0x86A0, 0x3F00, 0x0000, 0x0B0E, 0x0052, 0x006F, 0x006F, 0x006D, 0x0000, 0x0000}

	if text, err := regText(block, 0, 2); err != nil || text != "MET" {
		t.Errorf("regText: %q, %v", text, err)
	}
	if number, err := regU32(block, 2); err != nil || number != 100000 {
		t.Errorf("regU32 high word first: %d, %v", number, err)
	}
	if number, err := regU32([]uint16{0x86A0, 0x0001}, 0, "CDAB"); err != nil || number != 100000 {
		t.Errorf("regU32 low word first: %d, %v", number, err)
	}
	if number, err := regF32(block, 4); err != nil || number != 0.5 {
		t.Errorf("regF32: %v, %v", number, err)
	}
	// A value read through a plugin arrives as a JSON list.
	if number, err := regU32([]interface{}{1.0, 34464.0}, 0); err != nil || number != 100000 {
		t.Errorf("regU32 from a JSON list: %d, %v", number, err)
	}
	if regHi(block[6]) != 11 || regLo(block[6]) != 14 {
		t.Errorf("regHi/regLo: %d, %d", regHi(block[6]), regLo(block[6]))
	}
	if text, err := regUTF16(block, 7, 6); err != nil || text != "Room" {
		t.Errorf("regUTF16: %q, %v", text, err)
	}
	units, err := toUTF16("Room", 6)
	if err != nil || !reflect.DeepEqual(units, []interface{}{0x52, 0x6F, 0x6F, 0x6D, 0, 0}) {
		t.Errorf("toUTF16: %v, %v", units, err)
	}
	if round, _ := toUTF16("Saal Ü", 16); len(round) != 16 || round[5] != 0xDC {
		t.Errorf("toUTF16 with a non-ASCII letter: %v", round)
	}
	if !regBit(0x0102, 1) || !regBit(0x0102, 8) || regBit(0x0102, 0) {
		t.Error("regBit")
	}

	// Mistakes are errors, not silent zeros.
	if _, err := regU32(block, 12); err == nil {
		t.Error("reading past the end of the block should fail")
	}
	if _, err := regU32(block, 0, "DCBA"); err == nil {
		t.Error("an unsupported byte order should fail")
	}
	if _, err := toUTF16("much too long a name for this", 16); err == nil {
		t.Error("text longer than the registers should fail")
	}
	if _, err := regText("not a list", 0, 1); err == nil {
		t.Error("a value that is not a register list should fail")
	}
	if _, err := pause("soon"); err == nil {
		t.Error("a bad duration should fail")
	}
}
