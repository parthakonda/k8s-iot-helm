package pistons

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"time"
)

func init() { Register(telnetDriver{}) }

// telnetDriver sends text commands over a plain TCP socket, one line per
// command.
//
// Device options:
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
	if err := checkOptions(device, "timeout", "terminator", "settle", "onConnect"); err != nil {
		return nil, err
	}
	conn := &telnetConn{device: device}
	var err error
	if conn.timeout, err = optDuration(device.Options, "timeout", 5*time.Second); err != nil {
		return nil, err
	}
	if conn.settle, err = optDuration(device.Options, "settle", 50*time.Millisecond); err != nil {
		return nil, err
	}
	if conn.terminator, err = optString(device.Options, "terminator", "\r\n"); err != nil {
		return nil, err
	}
	if conn.onConnect, err = optString(device.Options, "onConnect", ""); err != nil {
		return nil, err
	}
	return conn, nil
}

type telnetConn struct {
	device     Device
	timeout    time.Duration
	settle     time.Duration
	terminator string
	onConnect  string
	socket     net.Conn
}

func (c *telnetConn) Close() error {
	if c.socket == nil {
		return nil
	}
	err := c.socket.Close()
	c.socket = nil
	return err
}

func (c *telnetConn) Execute(ctx context.Context, call Call) (interface{}, error) {
	var wantReply bool
	switch strings.ToLower(call.Kind) {
	case "read":
		wantReply = true
	case "write":
	default:
		return nil, callErrorf("telnet does not support kind %q", call.Kind)
	}
	command, err := telnetCommand(call.Spec)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	reused := c.socket != nil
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

func telnetCommand(spec map[string]interface{}) (string, error) {
	block, _ := spec["command"].(map[string]interface{})
	command, ok := block["value"].(string)
	if !ok || command == "" {
		return "", callErrorf("spec.command.value must be a non-empty string")
	}
	// One call is one line. A line break would smuggle in a second command.
	if strings.ContainsAny(command, "\r\n") {
		return "", callErrorf("spec.command.value must not contain line breaks")
	}
	return command, nil
}

// roundTrip sends one command and, if asked, reads the reply. On any error
// the socket is closed so that the next call starts clean.
func (c *telnetConn) roundTrip(command string, wantReply bool) (reply string, err error) {
	defer func() {
		if err != nil {
			c.Close()
		}
	}()
	if err = c.connect(); err != nil {
		return "", err
	}
	// Throw away anything left over from an earlier command, so it is not
	// mistaken for this command's reply. This also notices a closed socket.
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

func (c *telnetConn) connect() error {
	if c.socket != nil {
		return nil
	}
	socket, err := net.DialTimeout("tcp", c.device.Address, c.timeout)
	if err != nil {
		return err
	}
	c.socket = socket
	if c.onConnect == "" {
		return nil
	}
	if err := c.send(c.onConnect); err != nil {
		return err
	}
	// Wait for the device's answer to the connect command and discard it.
	if _, err := c.receive(); err != nil && !isTimeout(err) {
		return err
	}
	return nil
}

func (c *telnetConn) send(command string) error {
	if err := c.socket.SetWriteDeadline(time.Now().Add(c.timeout)); err != nil {
		return err
	}
	_, err := c.socket.Write([]byte(command + c.terminator))
	return err
}

// receive reads until a complete line has arrived and the line has then
// stayed quiet for the settle time, or until the timeout.
func (c *telnetConn) receive() (string, error) {
	deadline := time.Now().Add(c.timeout)
	var reply []byte
	chunk := make([]byte, 4096)
	for {
		complete := len(reply) > 0 && strings.HasSuffix(string(reply), c.terminator)
		wait := deadline
		if complete {
			if settle := time.Now().Add(c.settle); settle.Before(wait) {
				wait = settle
			}
		}
		if err := c.socket.SetReadDeadline(wait); err != nil {
			return "", err
		}
		n, err := c.socket.Read(chunk)
		reply = append(reply, chunk[:n]...)
		if err == nil {
			continue
		}
		if isTimeout(err) && len(reply) > 0 && strings.HasSuffix(string(reply), c.terminator) {
			break
		}
		if errors.Is(err, io.EOF) && len(reply) > 0 {
			// The device answered and hung up: keep the answer, redial later.
			c.Close()
			break
		}
		return "", err
	}
	return strings.TrimRight(string(reply), "\r\n"), nil
}

// drain discards pending input for a short moment.
func (c *telnetConn) drain(wait time.Duration) error {
	if err := c.socket.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return err
	}
	chunk := make([]byte, 4096)
	for {
		if _, err := c.socket.Read(chunk); err != nil {
			if isTimeout(err) {
				return nil
			}
			return err
		}
	}
}

// isStale reports errors that mean "the other side closed this socket".
func isStale(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}
