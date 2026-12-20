package pistons

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/goburrow/modbus"
)

func init() { Register(modbusDriver{}) }

// modbusDriver speaks Modbus TCP.
//
// Device options:
//
//	slaveId      unit id, 0-255 (default 1)
//	timeout      connect / read timeout (default 5s)
//	idleTimeout  close the socket after this long without traffic (default 60s)
type modbusDriver struct{}

func (modbusDriver) Protocol() string { return "modbus" }

func (modbusDriver) Kinds() []string {
	return []string{"ReadCoil", "ReadInputRegister", "ReadHoldingRegister", "WriteCoil", "WriteRegister"}
}

func (modbusDriver) Open(device Device) (Conn, error) {
	if err := checkOptions(device, "slaveId", "timeout", "idleTimeout"); err != nil {
		return nil, err
	}
	slaveID, err := optInt(device.Options, "slaveId", 1, 0, 255)
	if err != nil {
		return nil, err
	}
	timeout, err := optDuration(device.Options, "timeout", 5*time.Second)
	if err != nil {
		return nil, err
	}
	idleTimeout, err := optDuration(device.Options, "idleTimeout", 60*time.Second)
	if err != nil {
		return nil, err
	}
	// The handler dials on the first request, not here.
	handler := modbus.NewTCPClientHandler(device.Address)
	handler.SlaveId = byte(slaveID)
	handler.Timeout = timeout
	handler.IdleTimeout = idleTimeout
	return &modbusConn{device: device, handler: handler, client: modbus.NewClient(handler)}, nil
}

type modbusConn struct {
	device  Device
	handler *modbus.TCPClientHandler
	client  modbus.Client
	// used is true once a request has succeeded on the current socket. A
	// failure on a used socket is retried once on a fresh one, because the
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
	result, err := operation()
	if err != nil && c.used && !isTimeout(err) && !isModbusException(err) {
		c.Close()
		result, err = operation()
	}
	if err != nil {
		if !isModbusException(err) {
			// The socket is in an unknown state: drop it and redial next time.
			c.Close()
		}
		return nil, deviceError(c.device, err)
	}
	c.used = true
	return result, nil
}

// prepare validates the spec and returns the request to send.
func (c *modbusConn) prepare(call Call) (func() (interface{}, error), error) {
	spec := call.Spec
	kind := strings.ToLower(call.Kind)
	start, err := specInt(spec, "start", 0, 65535)
	if err != nil {
		return nil, err
	}
	address := uint16(start)

	switch kind {
	case "readcoil":
		quantity, err := specInt(spec, "quantity", 1, 2000)
		if err != nil {
			return nil, err
		}
		return func() (interface{}, error) {
			raw, err := c.client.ReadCoils(address, uint16(quantity))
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
		valueType, err := specString(spec, "type", "string")
		if err != nil {
			return nil, err
		}
		byteOrder, err := specString(spec, "byteOrder", "ABCD")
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
		return func() (interface{}, error) {
			raw, err := read(address, uint16(quantity))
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
		return func() (interface{}, error) {
			if _, err := c.client.WriteSingleCoil(address, encoded); err != nil {
				return nil, err
			}
			return on, nil
		}, nil

	case "writeregister":
		value, err := registerValue(spec["data"])
		if err != nil {
			return nil, err
		}
		return func() (interface{}, error) {
			if _, err := c.client.WriteSingleRegister(address, value); err != nil {
				return nil, err
			}
			return value, nil
		}, nil
	}
	return nil, callErrorf("modbus does not support kind %q", call.Kind)
}

func isModbusException(err error) bool {
	var exception *modbus.ModbusError
	return errors.As(err, &exception)
}
