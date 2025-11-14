package pistons

import (
	"fmt"
	"time"
	"os"
	slog "log"
	"strconv"
	helpers "iot_engine/helpers"
	"github.com/goburrow/modbus"
)

var mlog = helpers.Logger("MODBUS")

type ModbusAgent struct {
	DeviceIP string
	Port string
	Timeout time.Duration
	client modbus.Client
	handler *modbus.TCPClientHandler
}

func (agent *ModbusAgent) Connect() {
	device := fmt.Sprintf("%s:%s", agent.DeviceIP, agent.Port)
	agent.handler = modbus.NewTCPClientHandler(device)
	agent.handler.SlaveId = 0xEE
	agent.handler.Timeout = agent.Timeout
	agent.handler.Logger = slog.New(os.Stdout, "test: ", slog.LstdFlags)
	err := agent.handler.Connect()
	if err == nil {
		defer agent.handler.Close()
		agent.client = modbus.NewClient(agent.handler)
	} else {
		mlog.Error(err)
	}
}

func (agent *ModbusAgent) Close() {
	agent.handler.Close()
}

func (agent *ModbusAgent) ReadInputRegisters(start uint16, quantity uint16, rtype string) interface{} {
	results, err := agent.client.ReadInputRegisters(start, quantity)
	if err == nil {
		res := fmt.Sprintf("%s", results)
		if rtype == "string" {
			return res
		}
		hex := fmt.Sprintf("%X", res)
		decimal, err := strconv.ParseInt(hex, 16, 64)
		if err != nil {
			mlog.Error(err)
		}
		return decimal
	} else {
		mlog.Error(err)
	}
	return nil
}

func (agent *ModbusAgent) ReadHoldingRegisters(start uint16, quantity uint16, rtype string) interface{} {
	results, err := agent.client.ReadHoldingRegisters(start, quantity)
	if err == nil {
		res := fmt.Sprintf("%s", results)
		if rtype == "string" {
			return res
		}
		hex := fmt.Sprintf("%X", res)
		decimal, err := strconv.ParseInt(hex, 16, 64)
		if err != nil {
			mlog.Error(err)
		}
		return decimal
	} else {
		mlog.Error(err)
	}
	return nil
}

func (agent *ModbusAgent) ReadCoils(start uint16, quantity uint16) interface{} {
	results, err := agent.client.ReadCoils(start, quantity)
	if err == nil {
		hex := fmt.Sprintf("%X", results)
		decimal, err := strconv.ParseInt(hex, 16, 64)
		if err != nil {
			mlog.Error(err)
		}
		return decimal
	} else {
		mlog.Error(err)
	}
	return nil
}

func (agent *ModbusAgent) WriteCoil(start uint16, value uint16) interface{} {
	var results []byte
	var err error
	
	// Even though WriteSingleCoil is taking uint16 it is not working as 
	// expected. So doing ternary operation with 0X0000 and 0XFF00
	if value == 0 {
		results, err = agent.client.WriteSingleCoil(start, 0X0000)
	} else {
		results, err = agent.client.WriteSingleCoil(start, 0XFF00)
	}
	
	if err == nil {
		return fmt.Sprintf("%v", results)
	} else {
		mlog.Error(err)
	}
	return nil
}

func (agent *ModbusAgent) WriteRegister(start uint16, value uint16) interface{} {
	results, err := agent.client.WriteSingleRegister(start, value)
	if err == nil {
		return fmt.Sprintf("%v", results)
	} else {
		mlog.Error(err)
	}
	return nil
}