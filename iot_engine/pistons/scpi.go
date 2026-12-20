package pistons

func init() { Register(scpiDriver{}) }

// scpiDriver talks SCPI to test and measurement instruments over a raw TCP
// socket (usually port 5025).
//
// Device address: host:port. Options: timeout, terminator (default "\n"),
// settle, onConnect - as for telnet.
type scpiDriver struct{}

func (scpiDriver) Protocol() string { return "scpi" }

// Query sends a command that ends in "?" and returns the answer. Command
// sends one that has no answer.
func (scpiDriver) Kinds() []string { return []string{"Query", "Command"} }

func (scpiDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, lineOptions...); err != nil {
		return nil, err
	}
	if err := checkHostPort(device); err != nil {
		return nil, err
	}
	settings := lineSettings{
		protocol: "scpi",
		kinds:    map[string]bool{"query": true, "command": false},
		command:  plainCommand,
	}
	if err := readLineOptions(device, &settings, "\n"); err != nil {
		return nil, err
	}
	settings.dial = func() (lineLink, error) { return dialTCPLink(device.Address, settings.timeout) }
	return &lineConn{device: device, settings: settings}, nil
}
