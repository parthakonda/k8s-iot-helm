// Package simulators provides in-process stand-ins for real devices, so the
// agent can be developed and tested without hardware.
package simulators

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
)

// Modbus is a small Modbus TCP server. It supports reading coils, input
// registers and holding registers, and writing a single coil or register.
type Modbus struct {
	listener net.Listener

	mu      sync.Mutex
	coils   map[uint16]bool
	input   map[uint16]uint16
	holding map[uint16]uint16
	conns   map[net.Conn]bool
}

// NewModbus starts a simulator on address ("127.0.0.1:0" picks a free port).
func NewModbus(address string) (*Modbus, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	server := &Modbus{
		listener: listener,
		coils:    map[uint16]bool{},
		input:    map[uint16]uint16{},
		holding:  map[uint16]uint16{},
		conns:    map[net.Conn]bool{},
	}
	go server.serve()
	return server, nil
}

// Addr is the address the simulator listens on.
func (m *Modbus) Addr() string { return m.listener.Addr().String() }

// Close stops the simulator.
func (m *Modbus) Close() {
	m.listener.Close()
	m.DropConnections()
}

// DropConnections closes every open connection, as a device does when it
// restarts.
func (m *Modbus) DropConnections() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for conn := range m.conns {
		conn.Close()
		delete(m.conns, conn)
	}
}

// SetInput stores input registers starting at address.
func (m *Modbus) SetInput(address uint16, registers ...uint16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, register := range registers {
		m.input[address+uint16(i)] = register
	}
}

// SetInputString stores text in input registers, two characters each,
// padded with NULs to fill the given number of registers.
func (m *Modbus) SetInputString(address uint16, registers int, text string) {
	padded := make([]byte, registers*2)
	copy(padded, text)
	values := make([]uint16, registers)
	for i := range values {
		values[i] = binary.BigEndian.Uint16(padded[2*i:])
	}
	m.SetInput(address, values...)
}

// SetHolding stores holding registers starting at address.
func (m *Modbus) SetHolding(address uint16, registers ...uint16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, register := range registers {
		m.holding[address+uint16(i)] = register
	}
}

// Holding returns one holding register.
func (m *Modbus) Holding(address uint16) uint16 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.holding[address]
}

// SetCoil stores one coil.
func (m *Modbus) SetCoil(address uint16, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.coils[address] = on
}

// Coil returns one coil.
func (m *Modbus) Coil(address uint16) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.coils[address]
}

func (m *Modbus) serve() {
	for {
		conn, err := m.listener.Accept()
		if err != nil {
			return
		}
		m.mu.Lock()
		m.conns[conn] = true
		m.mu.Unlock()
		go m.handle(conn)
	}
}

func (m *Modbus) handle(conn net.Conn) {
	defer conn.Close()
	header := make([]byte, 7) // transaction id, protocol id, length, unit id
	for {
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		length := int(binary.BigEndian.Uint16(header[4:6]))
		if length < 2 || length > 254 {
			return
		}
		request := make([]byte, length-1) // function code + data
		if _, err := io.ReadFull(conn, request); err != nil {
			return
		}
		response := m.respond(request)
		frame := make([]byte, 7, 7+len(response))
		copy(frame, header)
		binary.BigEndian.PutUint16(frame[4:6], uint16(len(response)+1))
		if _, err := conn.Write(append(frame, response...)); err != nil {
			return
		}
	}
}

const (
	illegalFunction = 1
	illegalValue    = 3
)

func (m *Modbus) respond(request []byte) []byte {
	function := request[0]
	exception := func(code byte) []byte { return []byte{function | 0x80, code} }
	if len(request) != 5 {
		return exception(illegalValue)
	}
	address := binary.BigEndian.Uint16(request[1:3])
	value := binary.BigEndian.Uint16(request[3:5])

	m.mu.Lock()
	defer m.mu.Unlock()
	switch function {
	case 1: // read coils
		if value < 1 || value > 2000 {
			return exception(illegalValue)
		}
		packed := make([]byte, (int(value)+7)/8)
		for i := 0; i < int(value); i++ {
			if m.coils[address+uint16(i)] {
				packed[i/8] |= 1 << uint(i%8)
			}
		}
		return append([]byte{function, byte(len(packed))}, packed...)
	case 3, 4: // read holding / input registers
		if value < 1 || value > 125 {
			return exception(illegalValue)
		}
		registers := m.holding
		if function == 4 {
			registers = m.input
		}
		payload := make([]byte, 2*int(value))
		for i := 0; i < int(value); i++ {
			binary.BigEndian.PutUint16(payload[2*i:], registers[address+uint16(i)])
		}
		return append([]byte{function, byte(len(payload))}, payload...)
	case 5: // write single coil
		if value != 0xFF00 && value != 0x0000 {
			return exception(illegalValue)
		}
		m.coils[address] = value == 0xFF00
		return request
	case 6: // write single register
		m.holding[address] = value
		return request
	}
	return exception(illegalFunction)
}
