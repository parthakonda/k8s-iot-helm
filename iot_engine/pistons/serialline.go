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
		return line, fmt.Errorf("option \"parity\" must be N, E or O (none, even, odd); got %q", parity)
	}
	return line, nil
}
