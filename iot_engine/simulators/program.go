package simulators

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"iot_engine/packages"
)

// RegisterProgram makes a simulator package's program available for the
// protocols it names. The program is started once per Simulator manifest
// (see ServeSimulator in the SDK).
func RegisterProgram(pkg *packages.Package) {
	for _, protocol := range pkg.Protocols {
		Register(protocol, func(listen string, config map[string]interface{}) (Instance, error) {
			return startProgram(pkg, listen, config)
		})
	}
}

type program struct {
	process *exec.Cmd
	stdin   io.WriteCloser
	address string
	exited  chan struct{}
}

func (p *program) Addr() string { return p.address }

func (p *program) Close() {
	p.stdin.Close() // the SDK ends the program when its input closes
	select {
	case <-p.exited:
	case <-time.After(3 * time.Second):
		p.process.Process.Kill()
		<-p.exited
	}
}

func startProgram(pkg *packages.Package, listen string, config map[string]interface{}) (Instance, error) {
	path, args, err := pkg.Program()
	if err != nil {
		return nil, err
	}
	process := exec.Command(path, args...)
	process.Dir = pkg.Dir
	process.Env = []string{"IOT_SIMULATOR=" + pkg.Name}
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "LANG", "SystemRoot"} {
		if value, set := os.LookupEnv(name); set {
			process.Env = append(process.Env, name+"="+value)
		}
	}
	process.Stderr = os.Stderr
	stdin, err := process.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := process.Start(); err != nil {
		return nil, fmt.Errorf("cannot start %s: %v", path, err)
	}
	running := &program{process: process, stdin: stdin, exited: make(chan struct{})}
	answer := make(chan []byte, 1)
	go func() {
		line, _ := bufio.NewReaderSize(stdout, 1<<16).ReadBytes('\n')
		answer <- line
		io.Copy(io.Discard, stdout)
		process.Wait()
		close(running.exited)
	}()

	request, _ := json.Marshal(map[string]interface{}{"listen": listen, "config": config})
	if _, err := stdin.Write(append(request, '\n')); err != nil {
		running.Close()
		return nil, fmt.Errorf("simulator %s is not accepting its request: %v", pkg.Name, err)
	}
	select {
	case line := <-answer:
		var reply struct {
			Address string `json:"address"`
			Error   string `json:"error"`
		}
		if err := json.Unmarshal(line, &reply); err != nil || (reply.Address == "" && reply.Error == "") {
			running.Close()
			return nil, fmt.Errorf("simulator %s did not say where it listens", pkg.Name)
		}
		if reply.Error != "" {
			running.Close()
			return nil, fmt.Errorf("simulator %s: %s", pkg.Name, reply.Error)
		}
		running.address = reply.Address
		return running, nil
	case <-time.After(15 * time.Second):
		running.Close()
		return nil, fmt.Errorf("simulator %s did not start in time", pkg.Name)
	}
}
