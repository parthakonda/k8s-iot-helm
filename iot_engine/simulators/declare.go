package simulators

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// A Modbus simulator from a manifest:
//
//	transport: tcp                 # or rtu-over-tcp
//	inputRegisters:
//	  - {address: 204, registers: 7, string: "SN12345"}
//	  - {address: 200, values: [14, 11, 2025]}
//	  - {address: 222, type: uint32, value: 283}
//	holdingRegisters: [...]        # same forms
//	coils:
//	  - {address: 0, value: true}
//	discreteInputs:
//	  - {address: 3, values: [true, false, true]}
//	onWrite:                       # react to a written holding register
//	  - address: 104
//	    value: 1                   # omit to react to any value
//	    holdingRegisters:          # registers to set in answer, same forms
//	      - {address: 1200, value: 3}
//	    inputRegisters: [...]
func modbusFromConfig(listen string, config map[string]interface{}) (Instance, error) {
	if err := knownKeys(config, "transport", "inputRegisters", "holdingRegisters", "coils", "discreteInputs", "onWrite"); err != nil {
		return nil, err
	}
	transport, _ := config["transport"].(string)
	var server *Modbus
	var err error
	switch transport {
	case "", "tcp":
		server, err = NewModbus(listen)
	case "rtu-over-tcp":
		server, err = NewModbusRTUOverTCP(listen)
	default:
		return nil, fmt.Errorf("transport %q must be tcp or rtu-over-tcp", transport)
	}
	if err != nil {
		return nil, err
	}
	fill := func() error {
		for _, table := range []struct {
			key   string
			store func(address uint16, registers ...uint16)
		}{{"inputRegisters", server.SetInput}, {"holdingRegisters", server.SetHolding}} {
			entries, err := entryList(config, table.key)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				address, registers, err := registerEntry(table.key, entry)
				if err != nil {
					return err
				}
				table.store(address, registers...)
			}
		}
		for _, table := range []struct {
			key   string
			store func(address uint16, on bool)
		}{{"coils", server.SetCoil}, {"discreteInputs", server.SetDiscreteInput}} {
			entries, err := entryList(config, table.key)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				address, bits, err := bitEntry(table.key, entry)
				if err != nil {
					return err
				}
				for offset, on := range bits {
					table.store(address+uint16(offset), on)
				}
			}
		}
		reactions, err := writeReactions(config)
		if err != nil {
			return err
		}
		if len(reactions) > 0 {
			server.written = func(m *Modbus, address, value uint16) {
				for _, reaction := range reactions {
					if reaction.address != address || (reaction.value != nil && *reaction.value != value) {
						continue
					}
					for _, set := range reaction.holding {
						for offset, register := range set.registers {
							m.holding[set.address+uint16(offset)] = register
						}
					}
					for _, set := range reaction.input {
						for offset, register := range set.registers {
							m.input[set.address+uint16(offset)] = register
						}
					}
				}
			}
		}
		return nil
	}
	if err := fill(); err != nil {
		server.Close()
		return nil, err
	}
	return server, nil
}

type registerSet struct {
	address   uint16
	registers []uint16
}

// A writeReaction sets registers when a client writes a holding register:
// enough to stand in for a device that changes state on a command.
type writeReaction struct {
	address        uint16
	value          *uint16 // nil: any value
	holding, input []registerSet
}

func writeReactions(config map[string]interface{}) ([]writeReaction, error) {
	entries, err := entryList(config, "onWrite")
	if err != nil {
		return nil, err
	}
	reactions := make([]writeReaction, 0, len(entries))
	for index, entry := range entries {
		where := fmt.Sprintf("onWrite[%d]", index)
		if err := knownKeys(entry, "address", "value", "holdingRegisters", "inputRegisters"); err != nil {
			return nil, fmt.Errorf("%s: %v", where, err)
		}
		reaction := writeReaction{}
		if reaction.address, err = entryAddress(where, entry); err != nil {
			return nil, err
		}
		if raw, given := entry["value"]; given && raw != nil {
			number, isNumber := raw.(float64)
			if !isNumber || number != math.Trunc(number) || number < math.MinInt16 || number > math.MaxUint16 {
				return nil, fmt.Errorf("%s: value must be a whole number that fits in 16 bits", where)
			}
			value := uint16(int64(number))
			reaction.value = &value
		}
		for _, table := range []struct {
			key  string
			sets *[]registerSet
		}{{"holdingRegisters", &reaction.holding}, {"inputRegisters", &reaction.input}} {
			sets, err := entryList(entry, table.key)
			if err != nil {
				return nil, fmt.Errorf("%s: %v", where, err)
			}
			for _, set := range sets {
				address, registers, err := registerEntry(where+"."+table.key, set)
				if err != nil {
					return nil, err
				}
				*table.sets = append(*table.sets, registerSet{address, registers})
			}
		}
		if len(reaction.holding)+len(reaction.input) == 0 {
			return nil, fmt.Errorf("%s: give holdingRegisters or inputRegisters to set", where)
		}
		reactions = append(reactions, reaction)
	}
	return reactions, nil
}

func entryList(config map[string]interface{}, key string) ([]map[string]interface{}, error) {
	raw, present := config[key]
	if !present || raw == nil {
		return nil, nil
	}
	list, isList := raw.([]interface{})
	if !isList {
		return nil, fmt.Errorf("%s must be a list", key)
	}
	entries := make([]map[string]interface{}, 0, len(list))
	for index, item := range list {
		entry, isMap := item.(map[string]interface{})
		if !isMap {
			return nil, fmt.Errorf("%s[%d] must be a map with an address", key, index)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func entryAddress(where string, entry map[string]interface{}) (uint16, error) {
	number, isNumber := entry["address"].(float64)
	if !isNumber || number != math.Trunc(number) || number < 0 || number > 65535 {
		return 0, fmt.Errorf("%s: address must be a whole number between 0 and 65535", where)
	}
	return uint16(number), nil
}

// registerEntry turns one entry into registers: "values" (raw registers),
// "string" (text, padded to "registers"), or "value" with a "type".
func registerEntry(where string, entry map[string]interface{}) (uint16, []uint16, error) {
	if err := knownKeys(entry, "address", "values", "string", "registers", "value", "type"); err != nil {
		return 0, nil, fmt.Errorf("%s: %v", where, err)
	}
	address, err := entryAddress(where, entry)
	if err != nil {
		return 0, nil, err
	}
	switch {
	case entry["values"] != nil:
		list, _ := entry["values"].([]interface{})
		registers := make([]uint16, 0, len(list))
		for _, item := range list {
			number, isNumber := item.(float64)
			if !isNumber || number < math.MinInt16 || number > math.MaxUint16 {
				return 0, nil, fmt.Errorf("%s: values must be numbers that fit in 16 bits", where)
			}
			registers = append(registers, uint16(int64(number)))
		}
		return address, registers, nil
	case entry["string"] != nil:
		text, _ := entry["string"].(string)
		count := (len(text) + 1) / 2
		if wanted, given := entry["registers"].(float64); given {
			count = int(wanted)
		}
		padded := make([]byte, count*2)
		copy(padded, text)
		registers := make([]uint16, count)
		for i := range registers {
			registers[i] = binary.BigEndian.Uint16(padded[2*i:])
		}
		return address, registers, nil
	case entry["value"] != nil:
		number, isNumber := entry["value"].(float64)
		if !isNumber {
			return 0, nil, fmt.Errorf("%s: value must be a number", where)
		}
		valueType, _ := entry["type"].(string)
		var raw []byte
		switch valueType {
		case "", "uint16", "int16":
			raw = binary.BigEndian.AppendUint16(nil, uint16(int64(number)))
		case "uint32", "int32":
			raw = binary.BigEndian.AppendUint32(nil, uint32(int64(number)))
		case "float32":
			raw = binary.BigEndian.AppendUint32(nil, math.Float32bits(float32(number)))
		case "float64":
			raw = binary.BigEndian.AppendUint64(nil, math.Float64bits(number))
		default:
			return 0, nil, fmt.Errorf("%s: type %q must be uint16, int16, uint32, int32, float32 or float64", where, valueType)
		}
		registers := make([]uint16, len(raw)/2)
		for i := range registers {
			registers[i] = binary.BigEndian.Uint16(raw[2*i:])
		}
		return address, registers, nil
	}
	return 0, nil, fmt.Errorf("%s: an entry needs values, string or value", where)
}

func bitEntry(where string, entry map[string]interface{}) (uint16, []bool, error) {
	if err := knownKeys(entry, "address", "value", "values"); err != nil {
		return 0, nil, fmt.Errorf("%s: %v", where, err)
	}
	address, err := entryAddress(where, entry)
	if err != nil {
		return 0, nil, err
	}
	items, isList := entry["values"].([]interface{})
	if !isList {
		items = []interface{}{entry["value"]}
	}
	bits := make([]bool, 0, len(items))
	for _, item := range items {
		switch typed := item.(type) {
		case bool:
			bits = append(bits, typed)
		case float64:
			bits = append(bits, typed != 0)
		default:
			return 0, nil, fmt.Errorf("%s: value must be true/false or 1/0", where)
		}
	}
	return address, bits, nil
}

// A text simulator from a manifest:
//
//	replies:                       # exact command -> reply
//	  "@": 'I4 A "B123456789"'
//	  I2: 'I2 A "XS204 220.0090 g"'
//	patterns:                      # regular expressions, tried in order
//	  - {match: '^D "(.*)"$', reply: 'D A'}
//	  - {match: '^ECHO (.+)$', reply: '$1'}
//	default: ES                    # reply to anything else; omit to stay silent
func lineFromConfig(listen string, config map[string]interface{}) (Instance, error) {
	if err := knownKeys(config, "replies", "patterns", "default"); err != nil {
		return nil, err
	}
	replies := map[string]string{}
	if raw, isMap := config["replies"].(map[string]interface{}); isMap {
		for command, reply := range raw {
			replies[command] = fmt.Sprintf("%v", reply)
		}
	} else if config["replies"] != nil {
		return nil, fmt.Errorf("replies must be a map of command to reply")
	}
	type pattern struct {
		match *regexp.Regexp
		reply string
	}
	var patterns []pattern
	entries, err := entryListAny(config, "patterns")
	if err != nil {
		return nil, err
	}
	for index, entry := range entries {
		expression, _ := entry["match"].(string)
		compiled, err := regexp.Compile(expression)
		if err != nil || expression == "" {
			return nil, fmt.Errorf("patterns[%d].match is not a valid regular expression", index)
		}
		reply, _ := entry["reply"].(string)
		patterns = append(patterns, pattern{compiled, reply})
	}
	fallback, hasFallback := config["default"].(string)

	return NewTelnet(listen, func(command string) (string, bool) {
		if reply, found := replies[command]; found {
			return reply, true
		}
		for _, candidate := range patterns {
			if location := candidate.match.FindStringSubmatchIndex(command); location != nil {
				return string(candidate.match.ExpandString(nil, candidate.reply, command, location)), true
			}
		}
		return fallback, hasFallback
	})
}

func entryListAny(config map[string]interface{}, key string) ([]map[string]interface{}, error) {
	return entryList(config, key)
}

func knownKeys(config map[string]interface{}, allowed ...string) error {
	known := map[string]bool{}
	for _, key := range allowed {
		known[key] = true
	}
	var unknown []string
	for key := range config {
		if !known[key] {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("unknown setting(s) %s (known: %s)", strings.Join(unknown, ", "), strings.Join(allowed, ", "))
}
