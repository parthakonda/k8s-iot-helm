package simulators

import (
	"bufio"
	"io"
	"net"
	"strings"
	"sync"
)

// Telnet is a line-based text device. For every line it receives it calls
// the handler; when the handler returns ok, the reply is sent back followed
// by CR LF.
type Telnet struct {
	listener net.Listener
	handler  func(command string) (reply string, ok bool)

	mu       sync.Mutex
	conns    map[net.Conn]bool
	received []string
}

// NewTelnet starts a simulator on address ("127.0.0.1:0" picks a free port).
func NewTelnet(address string, handler func(command string) (reply string, ok bool)) (*Telnet, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	server := &Telnet{listener: listener, handler: handler, conns: map[net.Conn]bool{}}
	go server.serve()
	return server, nil
}

// Addr is the address the simulator listens on.
func (t *Telnet) Addr() string { return t.listener.Addr().String() }

// Close stops the simulator.
func (t *Telnet) Close() {
	t.listener.Close()
	t.DropConnections()
}

// DropConnections closes every open connection, as a device does when it
// restarts.
func (t *Telnet) DropConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for conn := range t.conns {
		conn.Close()
		delete(t.conns, conn)
	}
}

// Received lists every command received so far.
func (t *Telnet) Received() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.received...)
}

func (t *Telnet) serve() {
	for {
		conn, err := t.listener.Accept()
		if err != nil {
			return
		}
		t.mu.Lock()
		t.conns[conn] = true
		t.mu.Unlock()
		go t.handle(conn)
	}
}

func (t *Telnet) handle(conn net.Conn) {
	defer conn.Close()
	ServeLines(conn, func(command string) (string, bool) {
		t.mu.Lock()
		t.received = append(t.received, command)
		t.mu.Unlock()
		return t.handler(command)
	})
}

// ServeLines runs a line-based text device on any byte stream, such as one
// end of a serial line: for every line received it calls the handler and,
// when the handler returns ok, sends the reply followed by CR LF. It returns
// when the stream is closed.
func ServeLines(line io.ReadWriter, handler func(command string) (reply string, ok bool)) {
	scanner := bufio.NewScanner(line)
	for scanner.Scan() {
		command := strings.TrimRight(scanner.Text(), "\r")
		if reply, ok := handler(command); ok {
			if _, err := line.Write([]byte(reply + "\r\n")); err != nil {
				return
			}
		}
	}
}
