package pistons

import (
	"fmt"
	"strings"
)

// serialLine holds the settings of a serial port, shared by every driver
// that can use one.
type serialLine struct {
	baudRate int
	dataBits int
	parity   string // "N", "E" or "O"
	stopBits int
}

// serialSettings reads baudRate, dataBits, parity and stopBits from a
// device's options.
func serialSettings(options map[string]interface{}, defaultBaudRate int, defaultParity string) (serialLine, error) {
	var line serialLine
	var err error
	if line.baudRate, err = optInt(options, "baudRate", defaultBaudRate, 50, 4000000); err != nil {
		return line, err
	}
	if line.dataBits, err = optInt(options, "dataBits", 8, 5, 8); err != nil {
		return line, err
	}
	if line.stopBits, err = optInt(options, "stopBits", 1, 1, 2); err != nil {
		return line, err
	}
	// YAML reads a bare N as "false" (and Y as "true"), so "parity: N"
	// arrives here as a boolean. false can only have meant no parity.
	if written, isBool := options["parity"].(bool); isBool {
		if written {
			return line, fmt.Errorf("option \"parity\" must be none, even or odd; YAML read what was written as \"true\"")
		}
		line.parity = "N"
		return line, nil
	}
	parity, err := optString(options, "parity", defaultParity)
	if err != nil {
		return line, err
	}
	switch strings.ToLower(parity) {
	case "n", "none":
		line.parity = "N"
	case "e", "even":
		line.parity = "E"
	case "o", "odd":
		line.parity = "O"
	default:
		return line, fmt.Errorf("option \"parity\" must be none, even or odd (or N, E, O); got %q", parity)
	}
	return line, nil
}
