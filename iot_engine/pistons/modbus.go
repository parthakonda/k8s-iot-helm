package pistons

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/grid-x/modbus"
)

func init() { Register(modbusDriver{}) }

// modbusDriver speaks Modbus over TCP or a serial line.
//
// Device options:
//
//	transport    tcp (default), rtu-over-tcp, ascii-over-tcp: address is host:port
//	             rtu, ascii: address is the serial port, e.g. /dev/ttyUSB0
//	slaveId      unit id, 0-255 (default 1)
//	timeout      connect / read timeout (default 5s)
//	idleTimeout  close the link after this long without traffic (default 60s)
//	baudRate, dataBits, parity (N, E, O), stopBits
//	             serial line settings (default 19200, 8, E, 1)
type modbusDriver struct{}

func (modbusDriver) Protocol() string { return "modbus" }

func (modbusDriver) Kinds() []string {
	return []string{
		"ReadCoil", "ReadDiscreteInput", "ReadInputRegister", "ReadHoldingRegister",
		"WriteCoil", "WriteCoils", "WriteRegister", "WriteRegisters",
	}
}

func (modbusDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, "transport", "slaveId", "timeout", "idleTimeout", "baudRate", "dataBits", "parity", "stopBits"); err != nil {
		return nil, err
	}
	options := device.Options
	transport, err := optString(options, "transport", "tcp")
	if err != nil {
		return nil, err
	}
	slaveID, err := optInt(options, "slaveId", 1, 0, 255)
	if err != nil {
		return nil, err
	}
	timeout, err := optDuration(options, "timeout", 5*time.Second)
	if err != nil {
		return nil, err
	}
	idleTimeout, err := optDuration(options, "idleTimeout", 60*time.Second)
	if err != nil {
		return nil, err
	}
	line, err := serialSettings(options, 19200, "E")
	if err != nil {
		return nil, err
	}
	dial := (&net.Dialer{Timeout: timeout}).DialContext

	// Handlers connect on the first request, not here.
	var handler modbus.ClientHandler
	switch strings.ToLower(transport) {
	case "tcp":
		tcp := modbus.NewTCPClientHandler(device.Address)
		tcp.Timeout, tcp.IdleTimeout, tcp.Dial = timeout, idleTimeout, dial
		handler = tcp
	case "rtu-over-tcp":
		tcp := modbus.NewRTUOverTCPClientHandler(device.Address)
		tcp.Timeout, tcp.IdleTimeout, tcp.Dial = timeout, idleTimeout, dial
		handler = tcp
	case "ascii-over-tcp":
		tcp := modbus.NewASCIIOverTCPClientHandler(device.Address)
		tcp.Timeout, tcp.IdleTimeout, tcp.Dial = timeout, idleTimeout, dial
		handler = tcp
	case "rtu":
		serial := modbus.NewRTUClientHandler(device.Address)
		serial.BaudRate, serial.DataBits, serial.Parity, serial.StopBits = line.baudRate, line.dataBits, line.parity, line.stopBits
		serial.Timeout, serial.IdleTimeout = timeout, idleTimeout
		handler = serial
	case "ascii":
		serial := modbus.NewASCIIClientHandler(device.Address)
		serial.BaudRate, serial.DataBits, serial.Parity, serial.StopBits = line.baudRate, line.dataBits, line.parity, line.stopBits
		serial.Timeout, serial.IdleTimeout = timeout, idleTimeout
		handler = serial
	default:
		return nil, fmt.Errorf("option \"transport\" must be one of tcp, rtu-over-tcp, ascii-over-tcp, rtu, ascii; got %q", transport)
	}
	switch strings.ToLower(transport) {
	case "rtu", "ascii":
		if strings.TrimSpace(device.Address) == "" {
			return nil, fmt.Errorf("address must be the serial port, for example /dev/ttyUSB0")
		}
	default:
		if _, _, err := net.SplitHostPort(device.Address); err != nil {
			return nil, fmt.Errorf("address %q must be host:port for transport %s", device.Address, transport)
		}
	}
	handler.SetSlave(byte(slaveID))
	return &modbusConn{device: device, handler: handler, client: modbus.NewClient(handler)}, nil
}

type modbusConn struct {
	device  Device
	handler modbus.ClientHandler
	client  modbus.Client
	// used is true once a request has succeeded on the current link. A
	// failure on a used link is retried once on a fresh one, because the
	// device may simply have dropped an idle connection.
	used bool
}

func (c *modbusConn) Close() error {
	c.used = false
	return c.handler.Close()
}

func (c *modbusConn) Execute(ctx context.Context, call Call) (interface{}, error) {
	operation, err := c.prepare(call)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result, err := operation(ctx)
	if err != nil && c.used && !isTimeout(err) && !isModbusException(err) && ctx.Err() == nil {
		c.Close()
		result, err = operation(ctx)
	}
	if err != nil {
		var callErr *CallError
		if errors.As(err, &callErr) {
			return nil, err
		}
		if !isModbusException(err) {
			// The link is in an unknown state: drop it and reconnect next time.
			c.Close()
		}
		return nil, deviceError(c.device, err)
	}
	c.used = true
	return result, nil
}

type modbusOperation func(ctx context.Context) (interface{}, error)

// prepare validates the spec and returns the request to send.
func (c *modbusConn) prepare(call Call) (modbusOperation, error) {
	spec := call.Spec
	kind := strings.ToLower(call.Kind)
	start, err := specInt(spec, "start", 0, 65535)
	if err != nil {
		return nil, err
	}
	address := uint16(start)

	switch kind {
	case "readcoil", "readdiscreteinput":
		quantity, err := specInt(spec, "quantity", 1, 2000)
		if err != nil {
			return nil, err
		}
		read := c.client.ReadCoils
		if kind == "readdiscreteinput" {
			read = c.client.ReadDiscreteInputs
		}
		return func(ctx context.Context) (interface{}, error) {
			raw, err := read(ctx, address, uint16(quantity))
			if err != nil {
				return nil, err
			}
			return decodeCoils(raw, int(quantity)), nil
		}, nil

	case "readinputregister", "readholdingregister":
		quantity, err := specInt(spec, "quantity", 1, 125)
		if err != nil {
			return nil, err
		}
		valueType, byteOrder, err := registerFormat(spec, "string")
		if err != nil {
			return nil, err
		}
		if err := checkRegisterType(valueType, byteOrder, int(quantity)); err != nil {
			return nil, err
		}
		read := c.client.ReadInputRegisters
		if kind == "readholdingregister" {
			read = c.client.ReadHoldingRegisters
		}
		return func(ctx context.Context) (interface{}, error) {
			raw, err := read(ctx, address, uint16(quantity))
			if err != nil {
				return nil, err
			}
			return decodeRegisters(raw, valueType, byteOrder)
		}, nil

	case "writecoil":
		on, err := coilValue(spec["data"])
		if err != nil {
			return nil, err
		}
		// Modbus encodes a single coil as 0xFF00 (on) or 0x0000 (off).
		var encoded uint16
		if on {
			encoded = 0xFF00
		}
		return func(ctx context.Context) (interface{}, error) {
			if _, err := c.client.WriteSingleCoil(ctx, address, encoded); err != nil {
				return nil, err
			}
			return on, nil
		}, nil

	case "writecoils":
		packed, quantity, err := encodeCoils(spec["data"])
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (interface{}, error) {
			if _, err := c.client.WriteMultipleCoils(ctx, address, uint16(quantity), packed); err != nil {
				return nil, err
			}
			return quantity, nil
		}, nil

	case "writeregister":
		value, err := registerValue(spec["data"])
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (interface{}, error) {
			if _, err := c.client.WriteSingleRegister(ctx, address, value); err != nil {
				return nil, err
			}
			return value, nil
		}, nil

	case "writeregisters":
		valueType, byteOrder, err := registerFormat(spec, "uint16")
		if err != nil {
			return nil, err
		}
		raw, err := encodeRegisters(spec["data"], valueType, byteOrder)
		if err != nil {
			return nil, err
		}
		quantity := len(raw) / 2
		return func(ctx context.Context) (interface{}, error) {
			if _, err := c.client.WriteMultipleRegisters(ctx, address, uint16(quantity), raw); err != nil {
				return nil, err
			}
			return quantity, nil
		}, nil
	}
	return nil, callErrorf("modbus does not support kind %q", call.Kind)
}

func registerFormat(spec map[string]interface{}, defaultType string) (valueType, byteOrder string, err error) {
	if valueType, err = specString(spec, "type", defaultType); err != nil {
		return "", "", err
	}
	if byteOrder, err = specString(spec, "byteOrder", "ABCD"); err != nil {
		return "", "", err
	}
	return valueType, byteOrder, nil
}

func isModbusException(err error) bool {
	var exception *modbus.Error
	return errors.As(err, &exception)
}
