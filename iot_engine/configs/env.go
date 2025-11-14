package configs

import (
	helpers "iot_engine/helpers"

	"github.com/caarlos0/env"
)

var log = helpers.Logger("CONFIG")

type Env struct {
	// Application host and port details
	AppHostIP   string `env:"AppHost"`
	AppHostPort string `env:"AppPort"`
	// Modbus host and port details
	ModbusIP   string `env:"ModbusIp"`
	ModbusPort string `env:"ModbusPort"`
	// Telnet host and port details
	TelnetIP   string `env:"TelnetIp"`
	TelnetPort string `env:"TelnetPort"`
	// Database host and credentials
	DBHost     string `env:"DBHost"`
	DBName     string `env:"DBName"`
	DBUser     string `env:"DBUser"`
	DBPassword string `env:"DBPassword"`
	DBPort     string `env:"DBPort"`
}

func Configuration() Env {
	environment := Env{}
	if err := env.Parse(&environment); err != nil {
		log.Fatal("Error: %v", err)
	}
	log.Info("Configuration Loaded")
	return environment
}

var Config = Configuration()
