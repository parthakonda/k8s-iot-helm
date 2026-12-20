package pistons

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/grid-x/serial"
)

// Many devices speak "one line in, one line out" text: balances, lab
// instruments, anything with a command prompt. lineConn is that
// conversation; the telnet, serial and scpi drivers differ only in how they
// connect and in what they call their kinds.

// lineLink is the wire under a lineConn: a TCP socket or a serial port.
type lineLink interface {
	// read waits up to wait for bytes. When none arrive in time it returns
	// an error for which isTimeout is true.
	read(buffer []byte, wait time.Duration) (int, error)
	write(data []byte, wait time.Duration) error
	Close() error
}

// lineSettings is what a driver decides about the conversation.
type lineSettings struct {
	timeout    time.Duration // for connecting and for a reply
	settle     time.Duration // quiet time that ends a reply
	terminator string        // line ending for commands and replies
	onConnect  string        // sent after connecting; its reply is discarded

	protocol string
	// kinds maps a lower-case kind to whether it waits for a reply.
	kinds map[string]bool
	// command extracts the line to send from a spec.
	command func(spec map[string]interface{}) (string, error)
	dial    func() (lineLink, error)
}

// lineOptions are the device options every line-based driver accepts.
var lineOptions = []string{"timeout", "terminator", "settle", "onConnect"}

// readLineOptions fills the common settings from a device's options.
func readLineOptions(device Device, settings *lineSettings, defaultTerminator string) error {
	var err error
	if settings.timeout, err = optDuration(device.Options, "timeout", 5*time.Second); err != nil {
		return err
	}
	if settings.settle, err = optDuration(device.Options, "settle", 50*time.Millisecond); err != nil {
		return err
	}
	if settings.terminator, err = optString(device.Options, "terminator", defaultTerminator); err != nil {
		return err
	}
	if settings.onConnect, err = optString(device.Options, "onConnect", ""); err != nil {
		return err
	}
	return nil
}

type lineConn struct {
	device   Device
	settings lineSettings
	link     lineLink
}

func (c *lineConn) Close() error {
	if c.link == nil {
		return nil
	}
	err := c.link.Close()
	c.link = nil
	return err
}

func (c *lineConn) Execute(ctx context.Context, call Call) (interface{}, error) {
	wantReply, known := c.settings.kinds[strings.ToLower(call.Kind)]
	if !known {
		return nil, callErrorf("%s does not support kind %q", c.settings.protocol, call.Kind)
	}
	command, err := c.settings.command(call.Spec)
	if err != nil {
		return nil, err
	}
	// One call is one line. A line break would smuggle in a second command.
	if command == "" || strings.ContainsAny(command, "\r\n") {
		return nil, callErrorf("the command must be one non-empty line, without line breaks")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	reused := c.link != nil
	reply, err := c.roundTrip(command, wantReply)
	if err != nil && reused && isStale(err) {
		// The device dropped the connection while it was idle: try once more
		// on a fresh one.
		reply, err = c.roundTrip(command, wantReply)
	}
	if err != nil {
		return nil, deviceError(c.device, err)
	}
	if !wantReply {
		return nil, nil
	}
	return reply, nil
}

// roundTrip sends one command and, if asked, reads the reply. On any error
// the link is closed so that the next call starts clean.
func (c *lineConn) roundTrip(command string, wantReply bool) (reply string, err error) {
	defer func() {
		if err != nil {
			c.Close()
		}
	}()
	if err = c.connect(); err != nil {
		return "", err
	}
	// Throw away anything left over from an earlier command, so it is not
	// mistaken for this command's reply. This also notices a closed link.
	if err = c.drain(2 * time.Millisecond); err != nil {
		return "", err
	}
	if err = c.send(command); err != nil {
		return "", err
	}
	if !wantReply {
		return "", nil
	}
	return c.receive()
}

func (c *lineConn) connect() error {
	if c.link != nil {
		return nil
	}
	link, err := c.settings.dial()
	if err != nil {
		return err
	}
	c.link = link
	if c.settings.onConnect == "" {
		return nil
	}
	if err := c.send(c.settings.onConnect); err != nil {
		return err
	}
	// Wait for the device's answer to the connect command and discard it.
	if _, err := c.receive(); err != nil && !isTimeout(err) {
		return err
	}
	return nil
}

func (c *lineConn) send(command string) error {
	return c.link.write([]byte(command+c.settings.terminator), c.settings.timeout)
}

// receive reads until a complete line has arrived and the line has then
// stayed quiet for the settle time, or until the timeout.
func (c *lineConn) receive() (string, error) {
	deadline := time.Now().Add(c.settings.timeout)
	terminator := c.settings.terminator
	var reply []byte
	chunk := make([]byte, 4096)
	for {
		complete := len(reply) > 0 && strings.HasSuffix(string(reply), terminator)
		wait := time.Until(deadline)
		if complete && c.settings.settle < wait {
			wait = c.settings.settle
		}
		if wait <= 0 {
			if complete {
				break
			}
			return "", os.ErrDeadlineExceeded
		}
		n, err := c.link.read(chunk, wait)
		reply = append(reply, chunk[:n]...)
		if err == nil {
			continue
		}
		if isTimeout(err) && len(reply) > 0 && strings.HasSuffix(string(reply), terminator) {
			break
		}
		if isStale(err) && len(reply) > 0 {
			// The device answered and hung up: keep the answer, redial later.
			c.Close()
			break
		}
		return "", err
	}
	return strings.TrimRight(string(reply), "\r\n"), nil
}

// drain discards pending input for a short moment.
func (c *lineConn) drain(wait time.Duration) error {
	chunk := make([]byte, 4096)
	deadline := time.Now().Add(wait)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		if _, err := c.link.read(chunk, remaining); err != nil {
			if isTimeout(err) {
				return nil
			}
			return err
		}
	}
}

// isStale reports errors that mean "the other side closed this link".
func isStale(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EIO)
}

// tcpLink is a lineLink over a TCP socket.
type tcpLink struct{ socket net.Conn }

func dialTCPLink(address string, timeout time.Duration) (lineLink, error) {
	socket, err := net.DialTimeout("tcp", address, timeout)
	if err != nil {
		return nil, err
	}
	return &tcpLink{socket: socket}, nil
}

func (l *tcpLink) read(buffer []byte, wait time.Duration) (int, error) {
	if err := l.socket.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return 0, err
	}
	return l.socket.Read(buffer)
}

func (l *tcpLink) write(data []byte, wait time.Duration) error {
	if err := l.socket.SetWriteDeadline(time.Now().Add(wait)); err != nil {
		return err
	}
	_, err := l.socket.Write(data)
	return err
}

func (l *tcpLink) Close() error { return l.socket.Close() }

// serialLink is a lineLink over a serial port. The port reports "nothing
// yet" every tick, which is how a wait of any length is built.
type serialLink struct{ port serial.Port }

const serialTick = 10 * time.Millisecond

func dialSerialLink(path string, line serialLine) (lineLink, error) {
	port, err := serial.Open(&serial.Config{
		Address: path, BaudRate: line.baudRate, DataBits: line.dataBits,
		Parity: line.parity, StopBits: line.stopBits, Timeout: serialTick,
	})
	if err != nil {
		return nil, err
	}
	return &serialLink{port: port}, nil
}

func (l *serialLink) read(buffer []byte, wait time.Duration) (int, error) {
	deadline := time.Now().Add(wait)
	for {
		n, err := l.port.Read(buffer)
		if n > 0 || (err != nil && !errors.Is(err, serial.ErrTimeout)) {
			return n, err
		}
		if !time.Now().Before(deadline) {
			return 0, os.ErrDeadlineExceeded
		}
	}
}

func (l *serialLink) write(data []byte, _ time.Duration) error {
	for len(data) > 0 {
		n, err := l.port.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func (l *serialLink) Close() error { return l.port.Close() }

// nestedCommand reads the line to send from spec.command.value.
func nestedCommand(spec map[string]interface{}) (string, error) {
	block, _ := spec["command"].(map[string]interface{})
	command, isText := block["value"].(string)
	if !isText {
		return "", callErrorf("spec.command.value must be a string")
	}
	return command, nil
}

// plainCommand reads the line to send from spec.command.
func plainCommand(spec map[string]interface{}) (string, error) {
	command, isText := spec["command"].(string)
	if !isText {
		return "", callErrorf("spec.command must be a string")
	}
	return command, nil
}
