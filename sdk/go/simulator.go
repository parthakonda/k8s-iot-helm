package iotsdk

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// SimulatorRequest is what a Simulator manifest asks for.
type SimulatorRequest struct {
	// Listen is the address to listen on. Port 0 means "pick a free one".
	Listen string `json:"listen"`
	// Config is the manifest's spec.config: whatever your simulator needs
	// to know about the device it plays.
	Config map[string]interface{} `json:"config"`
}

// SimulatorReply is the simulator's answer once it is listening.
type SimulatorReply struct {
	Address string `json:"address,omitempty"`
	Error   string `json:"error,omitempty"`
}

// SimulatorFunc starts a simulated device and returns the address it
// listens on. It must not block: serve in a goroutine, and stop when ctx is
// done.
type SimulatorFunc func(ctx context.Context, request SimulatorRequest) (address string, err error)

// ServeSimulator runs a simulator program. The agent starts the program,
// sends one line with the request, and reads one line with the address.
// When the agent closes the program's input, ctx is cancelled and the
// program ends.
//
//	func main() { iotsdk.ServeSimulator(start) }
func ServeSimulator(start SimulatorFunc) {
	if err := ServeSimulatorOn(start, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "iotsdk:", err)
		os.Exit(1)
	}
}

// ServeSimulatorOn is ServeSimulator on any pair of streams.
func ServeSimulatorOn(start SimulatorFunc, in io.Reader, out io.Writer) error {
	reader := bufio.NewReaderSize(in, 1<<16)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return fmt.Errorf("no request received: %v", err)
	}
	var request SimulatorRequest
	if err := json.Unmarshal(line, &request); err != nil {
		return fmt.Errorf("the request is not valid JSON: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	encoder := json.NewEncoder(out)
	address, err := start(ctx, request)
	if err != nil {
		encoder.Encode(SimulatorReply{Error: err.Error()})
		return err
	}
	if err := encoder.Encode(SimulatorReply{Address: address}); err != nil {
		return err
	}
	// Run until the agent closes our input.
	io.Copy(io.Discard, reader)
	return nil
}
