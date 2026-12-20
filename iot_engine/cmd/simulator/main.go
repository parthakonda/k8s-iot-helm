// Command simulator stands in for the sample devices, so the agent and its
// sample manifests can be tried without hardware:
//
//	go run ./cmd/simulator
//
// It prints the environment variables that point the agent at it.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strings"

	"iot_engine/simulators"
)

func main() {
	modbusAddress := flag.String("modbus", "127.0.0.1:1504", "Address of the simulated particle counter (Modbus TCP).")
	telnetAddress := flag.String("telnet", "127.0.0.1:8014", "Address of the simulated balance (Telnet).")
	flag.Parse()

	counter, err := simulators.NewModbus(*modbusAddress)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	defer counter.Close()
	counter.SetInputString(204, 7, "SN12345")
	counter.SetInputString(2, 8, "Lasair III 310C")
	counter.SetInputString(248, 23, "Clean room A")
	counter.SetInput(200, 14, 11, 2025) // calibration day, month, year
	counter.SetInput(222, 0, 283)       // flow rate

	balance, err := simulators.NewTelnet(*telnetAddress, func(command string) (string, bool) {
		switch {
		case command == "@":
			return `I4 A "B123456789"`, true
		case command == "I1":
			return `I1 A "01" "2.30" "2.22" "2.33" "2.20"`, true
		case command == "I2":
			return `I2 A "XS204 220.0090 g"`, true
		case command == "SI":
			return "S D      12.3456 g", true
		case strings.HasPrefix(command, "D "):
			return "D A", true
		}
		return "ES", true // syntax error, as the real balance answers
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	defer balance.Close()

	modbusHost, modbusPort, _ := net.SplitHostPort(counter.Addr())
	telnetHost, telnetPort, _ := net.SplitHostPort(balance.Addr())
	fmt.Println("Simulated devices are running. Start the agent with:")
	fmt.Printf("\n  ModbusIp=%s ModbusPort=%s TelnetIp=%s TelnetPort=%s go run .\n\n", modbusHost, modbusPort, telnetHost, telnetPort)
	fmt.Println("Press Ctrl+C to stop.")

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
}
