package pistons

import (
	"fmt"
	"strings"
)

func init() { Register(serialDriver{}) }

// serialDriver sends text commands over a serial port (RS-232, USB serial),
// one line per command. Its kinds and spec are the same as telnet's, so a
// workload moves between the two by changing its apiVersion.
//
// Device address: the port, e.g. /dev/ttyUSB0 or COM3. Options:
//
//	baudRate, dataBits, parity (N, E, O), stopBits
//	            line settings (default 9600, 8, N, 1)
//	timeout, terminator, settle, onConnect
//	            as for telnet
type serialDriver struct{}

func (serialDriver) Protocol() string { return "serial" }

func (serialDriver) Kinds() []string { return []string{"Read", "Write"} }

func (serialDriver) Open(device Device) (Conn, error) {
	options := append([]string{"baudRate", "dataBits", "parity", "stopBits"}, lineOptions...)
	if err := checkOptions(device, options...); err != nil {
		return nil, err
	}
	if strings.TrimSpace(device.Address) == "" {
		return nil, fmt.Errorf("address must be the serial port, for example /dev/ttyUSB0")
	}
	line, err := serialSettings(device.Options, 9600, "N")
	if err != nil {
		return nil, err
	}
	settings := lineSettings{
		protocol: "serial",
		kinds:    map[string]bool{"read": true, "write": false},
		command:  nestedCommand,
	}
	if err := readLineOptions(device, &settings, "\r\n"); err != nil {
		return nil, err
	}
	settings.dial = func() (lineLink, error) { return dialSerialLink(device.Address, line) }
	return &lineConn{device: device, settings: settings}, nil
}
