package pistons

import (
	"bufio"
	"io"
	helpers "iot_engine/helpers"
	"net"
	"os"
	"time"
)

var tlog = helpers.Logger("TELNET")

type TelnetResponse struct {
	Status     string    `json:"status"`
	Response        string    `json:"response"`
}

type TelnetAgent struct {
	Conn net.Conn
	Host string
	Port string
	Timeout time.Duration
}

// Returns the remoteAddr
func(agent *TelnetAgent) RemoteAddr() string {
	return agent.Conn.RemoteAddr().String()
}

// Connects to the telnet host
func(agent *TelnetAgent) Connect() {
	address := net.JoinHostPort(agent.Host, agent.Port)
	conn, err := net.DialTimeout("tcp", address, agent.Timeout)
	if err != nil {
		tlog.Fatal(err)
		os.Exit(1) // exit on connection errors
	}
	// store it in same object for raw accessing
	agent.Conn = conn
}

// Writes the command into socket
func(agent *TelnetAgent) Write(command string) (err error) {
    var crlfBuffer [2]byte = [2]byte{'\r', '\n'}
    crlf := crlfBuffer[:]
	_, err = agent.Conn.Write([]byte(command))
	if nil != err {
		return err // exit
	}
	_, err = agent.Conn.Write(crlf)
	return err // exit
}

// Reads the data from Socket
func(agent *TelnetAgent) Read() (data string, err error) {
	buff := make([]byte, 8000)
	c := bufio.NewReader(agent.Conn)
	agent.Conn.SetReadDeadline(time.Time{})
	size, err := c.Read(buff)
	if err != nil {
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
            tlog.Error("read timeout:", err)
            return "", err
        } else {
            tlog.Error("read error:", err)
			return "", err
        }
	}
	return string(buff[:size]), nil
}

func(agent *TelnetAgent) CloseConnection() {
	agent.Conn.Close()
}

func (agent *TelnetAgent) ReadEOF() {
	buffer := make([]byte, 8000)
	for {
		n, err := agent.Conn.Read(buffer)
		if err != nil {
			if err != io.EOF {
				tlog.Error("Read error: %s", err)
			}
			break
		}
		tlog.Debug(string(buffer[:n]))
	}
}

func(agent *TelnetAgent) Flush() {
	err := agent.Conn.SetReadDeadline(time.Now().Add(2 * time.Second))
    if err != nil {
        tlog.Error("SetReadDeadline failed:", err)
        // do something else, for example create new conn
        return
	}
	agent.ReadEOF()
}