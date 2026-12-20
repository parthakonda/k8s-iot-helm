package pistons

func init() { Register(telnetDriver{}) }

// telnetDriver sends text commands over a plain TCP socket, one line per
// command.
//
// Device address: host:port. Options:
//
//	timeout     connect / reply timeout (default 5s)
//	terminator  line ending for commands and replies (default "\r\n")
//	settle      how long the line must stay quiet after a complete line
//	            before the reply is considered finished (default 50ms);
//	            this is what lets multi-line replies through
//	onConnect   command sent right after connecting, e.g. a reset; its
//	            reply is discarded
type telnetDriver struct{}

func (telnetDriver) Protocol() string { return "telnet" }

// Read sends the command and returns the reply. Write sends the command and
// does not wait for one.
func (telnetDriver) Kinds() []string { return []string{"Read", "Write"} }

func (telnetDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, lineOptions...); err != nil {
		return nil, err
	}
	if err := checkHostPort(device); err != nil {
		return nil, err
	}
	settings := lineSettings{
		protocol: "telnet",
		kinds:    map[string]bool{"read": true, "write": false},
		command:  nestedCommand,
	}
	if err := readLineOptions(device, &settings, "\r\n"); err != nil {
		return nil, err
	}
	settings.dial = func() (lineLink, error) { return dialTCPLink(device.Address, settings.timeout) }
	return &lineConn{device: device, settings: settings}, nil
}
