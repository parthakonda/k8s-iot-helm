// Package simulators provides in-process stand-ins for real devices, so the
// agent can be developed and tested without hardware.
package simulators

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
)

// Modbus is a small Modbus server. It supports reading coils, discrete
// inputs, input registers and holding registers, and writing coils and
// holding registers. It speaks Modbus TCP, or RTU framing over TCP or over
// any byte stream (a serial line).
type Modbus struct {
	listener net.Listener
	rtu      bool

	mu      sync.Mutex
	coils   map[uint16]bool
	inputs  map[uint16]bool
	input   map[uint16]uint16
	holding map[uint16]uint16
	conns   map[net.Conn]bool
	// written is called, with the lock held, after a client has written a
	// holding register, so a simulator can react the way the device would.
	written func(m *Modbus, address, value uint16)
}

func newModbus() *Modbus {
	return &Modbus{
		coils:   map[uint16]bool{},
		inputs:  map[uint16]bool{},
		input:   map[uint16]uint16{},
		holding: map[uint16]uint16{},
		conns:   map[net.Conn]bool{},
	}
}

// NewModbus starts a Modbus TCP simulator on address ("127.0.0.1:0" picks a
// free port).
func NewModbus(address string) (*Modbus, error) {
	return listenModbus(address, false)
}

// NewModbusRTUOverTCP starts a simulator that speaks RTU framing over TCP,
// as serial-to-Ethernet gateways do.
func NewModbusRTUOverTCP(address string) (*Modbus, error) {
	return listenModbus(address, true)
}

func listenModbus(address string, rtu bool) (*Modbus, error) {
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	server := newModbus()
	server.listener, server.rtu = listener, rtu
	go server.serve()
	return server, nil
}

// NewModbusRTU starts a simulator that speaks Modbus RTU on a byte stream,
// such as one end of a serial line. It stops when the stream is closed.
func NewModbusRTU(line io.ReadWriter) *Modbus {
	server := newModbus()
	go server.handleRTU(line)
	return server
}

// Addr is the address the simulator listens on.
func (m *Modbus) Addr() string { return m.listener.Addr().String() }

// Close stops the simulator.
func (m *Modbus) Close() {
	if m.listener != nil {
		m.listener.Close()
	}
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

// SetDiscreteInput stores one discrete input.
func (m *Modbus) SetDiscreteInput(address uint16, on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inputs[address] = on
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
		if m.rtu {
			go func() {
				defer conn.Close()
				m.handleRTU(conn)
			}()
		} else {
			go m.handle(conn)
		}
	}
}

// handle serves Modbus TCP: each request has a 7-byte header that gives
// its length.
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

// handleRTU serves Modbus RTU: unit id, request, CRC. There is no length
// field, so the length follows from the function code.
func (m *Modbus) handleRTU(line io.ReadWriter) {
	for {
		head := make([]byte, 2) // unit id, function code
		if _, err := io.ReadFull(line, head); err != nil {
			return
		}
		body := make([]byte, 4) // address and quantity / value
		if _, err := io.ReadFull(line, body); err != nil {
			return
		}
		if head[1] == 15 || head[1] == 16 {
			count := make([]byte, 1)
			if _, err := io.ReadFull(line, count); err != nil {
				return
			}
			values := make([]byte, int(count[0]))
			if _, err := io.ReadFull(line, values); err != nil {
				return
			}
			body = append(append(body, count...), values...)
		}
		checksum := make([]byte, 2)
		if _, err := io.ReadFull(line, checksum); err != nil {
			return
		}
		frame := append(head, body...)
		if binary.LittleEndian.Uint16(checksum) != crc16(frame) {
			continue // a real device stays silent on a corrupted frame
		}
		response := append([]byte{head[0]}, m.respond(frame[1:])...)
		response = binary.LittleEndian.AppendUint16(response, crc16(response))
		if _, err := line.Write(response); err != nil {
			return
		}
	}
}

// crc16 is the Modbus RTU checksum.
func crc16(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b)
		for bit := 0; bit < 8; bit++ {
			if crc&1 != 0 {
				crc = crc>>1 ^ 0xA001
			} else {
				crc >>= 1
			}
		}
	}
	return crc
}

const (
	illegalFunction = 1
	illegalValue    = 3
)

// respond answers one request (function code + data).
func (m *Modbus) respond(request []byte) []byte {
	function := request[0]
	exception := func(code byte) []byte { return []byte{function | 0x80, code} }
	if len(request) < 5 {
		return exception(illegalValue)
	}
	address := binary.BigEndian.Uint16(request[1:3])
	value := binary.BigEndian.Uint16(request[3:5]) // a quantity or a value

	m.mu.Lock()
	defer m.mu.Unlock()
	switch function {
	case 1, 2: // read coils / discrete inputs
		if value < 1 || value > 2000 {
			return exception(illegalValue)
		}
		bits := m.coils
		if function == 2 {
			bits = m.inputs
		}
		packed := make([]byte, (int(value)+7)/8)
		for i := 0; i < int(value); i++ {
			if bits[address+uint16(i)] {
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
		return request[:5]
	case 6: // write single register
		m.holding[address] = value
		if m.written != nil {
			m.written(m, address, value)
		}
		return request[:5]
	case 15: // write multiple coils
		if len(request) < 6 || int(request[5]) != (int(value)+7)/8 || len(request) != 6+int(request[5]) {
			return exception(illegalValue)
		}
		for i := 0; i < int(value); i++ {
			m.coils[address+uint16(i)] = request[6+i/8]&(1<<uint(i%8)) != 0
		}
		return request[:5]
	case 16: // write multiple registers
		if len(request) < 6 || int(request[5]) != 2*int(value) || len(request) != 6+int(request[5]) {
			return exception(illegalValue)
		}
		for i := 0; i < int(value); i++ {
			m.holding[address+uint16(i)] = binary.BigEndian.Uint16(request[6+2*i:])
		}
		if m.written != nil {
			for i := 0; i < int(value); i++ {
				m.written(m, address+uint16(i), binary.BigEndian.Uint16(request[6+2*i:]))
			}
		}
		return request[:5]
	}
	return exception(illegalFunction)
}
