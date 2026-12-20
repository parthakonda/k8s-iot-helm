package pistons

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"

	"iot_engine/helpers"
	"iot_engine/packages"
)

var pluginLog = helpers.Logger("PLUGIN")

// Plugin is a driver that runs as its own program. The agent starts it and
// talks to it over its standard input and output (see the SDK). A plugin
// that crashes is restarted on the next call, and takes nothing else down
// with it.
type Plugin struct {
	Package     *packages.Package
	Description iotsdk.Description

	lock       sync.Mutex
	process    *exec.Cmd
	exited     chan struct{} // closed when the current program has ended
	stdin      io.WriteCloser
	generation int64 // counts starts; a Conn re-opens when it changes
	nextID     int64
	pending    map[int64]chan iotsdk.Message
	streams    map[int64]*pluginStream
	stopped    bool
}

type pluginStream struct {
	deliver func(map[string]interface{})
	ended   chan error
}

// StartPlugin starts the driver packaged in dir and asks what it offers.
func StartPlugin(pkg *packages.Package) (*Plugin, error) {
	plugin := &Plugin{Package: pkg}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := plugin.call(ctx, iotsdk.MethodDescribe, nil, &plugin.Description); err != nil {
		plugin.Stop()
		return nil, fmt.Errorf("plugin %s: %v", pkg.Name, err)
	}
	if plugin.Description.ProtocolVersion != iotsdk.ProtocolVersion {
		plugin.Stop()
		return nil, fmt.Errorf("plugin %s speaks protocol version %d, this agent speaks %d",
			pkg.Name, plugin.Description.ProtocolVersion, iotsdk.ProtocolVersion)
	}
	if plugin.Description.Protocol == "" || len(plugin.Description.Kinds) == 0 {
		plugin.Stop()
		return nil, fmt.Errorf("plugin %s must name its protocol and at least one kind", pkg.Name)
	}
	return plugin, nil
}

// Stop ends the plugin's program.
func (p *Plugin) Stop() {
	p.lock.Lock()
	p.stopped = true
	stdin, process, exited := p.stdin, p.process, p.exited
	p.lock.Unlock()
	if stdin != nil {
		stdin.Close() // the SDK shuts down when its input closes
	}
	if process != nil {
		select {
		case <-exited:
		case <-time.After(3 * time.Second):
			process.Process.Kill()
			<-exited
		}
	}
}

// Running reports whether the plugin's program is alive.
func (p *Plugin) Running() bool {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.process != nil
}

// start launches the program. The caller holds the lock.
func (p *Plugin) start() error {
	program, args, err := p.Package.Program()
	if err != nil {
		return err
	}
	process := exec.Command(program, args...)
	process.Dir = p.Package.Dir
	// A plugin gets a minimal environment: the agent's own may hold
	// passwords that are none of the plugin's business. What a device
	// needs reaches the plugin through the Device's options.
	process.Env = []string{"IOT_PLUGIN=" + p.Package.Name}
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "LANG", "SSL_CERT_FILE", "SSL_CERT_DIR", "SystemRoot"} {
		if value, set := os.LookupEnv(name); set {
			process.Env = append(process.Env, name+"="+value)
		}
	}
	stdin, err := process.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := process.StderrPipe()
	if err != nil {
		return err
	}
	if err := process.Start(); err != nil {
		return fmt.Errorf("cannot start %s: %v", program, err)
	}
	exited := make(chan struct{})
	p.process, p.stdin, p.exited = process, stdin, exited
	p.generation++
	p.pending = map[int64]chan iotsdk.Message{}
	p.streams = map[int64]*pluginStream{}
	generation := p.generation

	go func() { // the plugin's own log lines
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			pluginLog.Infow(scanner.Text(), "plugin", p.Package.Name)
		}
	}()
	go p.read(stdout, process, generation, exited)
	return nil
}

// read handles everything the plugin sends until its output closes.
func (p *Plugin) read(stdout io.Reader, process *exec.Cmd, generation int64, exited chan struct{}) {
	reader := bufio.NewReaderSize(stdout, 1<<16)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var message iotsdk.Message
			if json.Unmarshal(line, &message) == nil {
				p.dispatch(message)
			}
		}
		if err != nil {
			break
		}
	}
	// This is the only place that waits for the program.
	process.Wait()
	defer close(exited)

	// The program is gone: fail whatever was waiting for it.
	p.lock.Lock()
	defer p.lock.Unlock()
	if p.generation != generation {
		return
	}
	gone := fmt.Errorf("plugin %s stopped unexpectedly", p.Package.Name)
	for _, waiting := range p.pending {
		waiting <- iotsdk.Message{Error: &iotsdk.WireError{Kind: iotsdk.ErrorDevice, Message: gone.Error()}}
	}
	for _, stream := range p.streams {
		stream.ended <- gone
	}
	p.pending, p.streams = nil, nil
	p.process, p.stdin = nil, nil
	if !p.stopped {
		pluginLog.Warnw("plugin stopped; it will be restarted on the next call", "plugin", p.Package.Name)
	}
}

func (p *Plugin) dispatch(message iotsdk.Message) {
	if message.Method == "" { // a response
		p.lock.Lock()
		waiting := p.pending[message.ID]
		delete(p.pending, message.ID)
		p.lock.Unlock()
		if waiting != nil {
			waiting <- message
		}
		return
	}
	switch message.Method {
	case iotsdk.NotifyMessage:
		var params iotsdk.MessageParams
		if json.Unmarshal(message.Params, &params) != nil {
			return
		}
		p.lock.Lock()
		stream := p.streams[params.Stream]
		p.lock.Unlock()
		if stream != nil {
			stream.deliver(params.Message)
		}
	case iotsdk.NotifyStreamEnded:
		var params iotsdk.StreamEndedParams
		if json.Unmarshal(message.Params, &params) != nil {
			return
		}
		p.lock.Lock()
		stream := p.streams[params.Stream]
		delete(p.streams, params.Stream)
		p.lock.Unlock()
		if stream != nil {
			stream.ended <- wireError(p.Package.Name, params.Error)
		}
	case iotsdk.NotifyLog:
		var params iotsdk.LogParams
		if json.Unmarshal(message.Params, &params) == nil {
			pluginLog.Infow(params.Message, "plugin", p.Package.Name, "level", params.Level)
		}
	}
}

// call sends one request and waits for its response. It returns the
// generation of the program that answered.
func (p *Plugin) call(ctx context.Context, method string, params, result interface{}) error {
	_, err := p.callGeneration(ctx, method, params, result)
	return err
}

func (p *Plugin) callGeneration(ctx context.Context, method string, params, result interface{}) (int64, error) {
	var encoded json.RawMessage
	if params != nil {
		var err error
		if encoded, err = json.Marshal(params); err != nil {
			return 0, err
		}
	}
	p.lock.Lock()
	if p.stopped {
		p.lock.Unlock()
		return 0, fmt.Errorf("plugin %s is stopped", p.Package.Name)
	}
	if p.process == nil {
		if err := p.start(); err != nil {
			p.lock.Unlock()
			return 0, &DeviceError{Device: p.Package.Name, Err: err}
		}
	}
	p.nextID++
	id := p.nextID
	waiting := make(chan iotsdk.Message, 1)
	p.pending[id] = waiting
	generation := p.generation
	line, _ := json.Marshal(iotsdk.Message{ID: id, Method: method, Params: encoded})
	_, err := p.stdin.Write(append(line, '\n'))
	p.lock.Unlock()
	if err != nil {
		return generation, &DeviceError{Device: p.Package.Name, Err: fmt.Errorf("plugin %s is not accepting requests: %v", p.Package.Name, err)}
	}

	select {
	case response := <-waiting:
		if response.Error != nil {
			return generation, wireError(p.Package.Name, response.Error)
		}
		if result != nil && len(response.Result) > 0 {
			if err := json.Unmarshal(response.Result, result); err != nil {
				return generation, fmt.Errorf("plugin %s sent an unreadable answer to %s: %v", p.Package.Name, method, err)
			}
		}
		return generation, nil
	case <-ctx.Done():
		p.lock.Lock()
		if p.pending != nil {
			delete(p.pending, id)
		}
		p.lock.Unlock()
		return generation, ctx.Err()
	}
}

// wireError turns an error reported by a plugin back into the agent's own
// error types.
func wireError(name string, reported *iotsdk.WireError) error {
	if reported == nil {
		return nil
	}
	switch reported.Kind {
	case iotsdk.ErrorDevice:
		return &DeviceError{Device: name, Timeout: reported.Timeout, Err: errors.New(reported.Message)}
	case iotsdk.ErrorCall:
		return &CallError{Message: reported.Message}
	case iotsdk.ErrorNotFound:
		return &NotFoundError{Message: reported.Message}
	}
	return errors.New(reported.Message)
}

// The Driver side: what the engine sees.

func (p *Plugin) Protocol() string { return strings.ToLower(p.Description.Protocol) }

func (p *Plugin) Kinds() []string { return p.kinds(false) }

func (p *Plugin) StreamKinds() []string { return p.kinds(true) }

func (p *Plugin) kinds(stream bool) []string {
	var names []string
	for _, kind := range p.Description.Kinds {
		if kind.Stream == stream {
			names = append(names, kind.Name)
		}
	}
	return names
}

func (p *Plugin) Open(device Device) (Conn, error) {
	conn := &pluginConn{plugin: p, device: device}
	// Open now, so that bad options stop the agent at startup like they do
	// for built-in drivers. SDK drivers do not touch the network in Open.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := conn.open(ctx); err != nil {
		var deviceErr *DeviceError
		if errors.As(err, &deviceErr) {
			return nil, deviceErr.Err
		}
		return nil, err
	}
	return conn, nil
}

type pluginConn struct {
	plugin *Plugin
	device Device

	lock       sync.Mutex
	generation int64
	handle     int64
}

func (c *pluginConn) wireDevice() iotsdk.Device {
	return iotsdk.Device{Name: c.device.Name, Labels: c.device.Labels, Protocol: c.device.Protocol, Address: c.device.Address, Options: c.device.Options}
}

func (c *pluginConn) open(ctx context.Context) error {
	var result iotsdk.OpenResult
	generation, err := c.plugin.callGeneration(ctx, iotsdk.MethodOpen, iotsdk.OpenParams{Device: c.wireDevice()}, &result)
	if err != nil {
		return err
	}
	c.generation, c.handle = generation, result.Conn
	return nil
}

// current returns the connection handle, opening it again if the plugin
// was restarted since.
func (c *pluginConn) current(ctx context.Context) (int64, error) {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.plugin.lock.Lock()
	running, generation := c.plugin.process != nil, c.plugin.generation
	c.plugin.lock.Unlock()
	if !running || generation != c.generation {
		if err := c.open(ctx); err != nil {
			return 0, err
		}
	}
	return c.handle, nil
}

func wireCall(call Call) iotsdk.Call {
	return iotsdk.Call{Kind: call.Kind, Spec: call.Spec, Method: call.Method, Params: call.Params, Data: call.Data}
}

func (c *pluginConn) Execute(ctx context.Context, call Call) (interface{}, error) {
	handle, err := c.current(ctx)
	if err != nil {
		return nil, c.named(err)
	}
	var result iotsdk.ExecuteResult
	if err := c.plugin.call(ctx, iotsdk.MethodExecute, iotsdk.ExecuteParams{Conn: handle, Call: wireCall(call)}, &result); err != nil {
		return nil, c.named(err)
	}
	return result.Output, nil
}

func (c *pluginConn) Subscribe(ctx context.Context, call Call, deliver func(map[string]interface{})) error {
	handle, err := c.current(ctx)
	if err != nil {
		return c.named(err)
	}
	stream := &pluginStream{deliver: deliver, ended: make(chan error, 1)}
	c.plugin.lock.Lock()
	c.plugin.nextID++
	id := c.plugin.nextID
	if c.plugin.streams == nil {
		c.plugin.lock.Unlock()
		return &DeviceError{Device: c.device.Name, Err: fmt.Errorf("plugin %s is not running", c.plugin.Package.Name)}
	}
	c.plugin.streams[id] = stream
	c.plugin.lock.Unlock()

	if err := c.plugin.call(ctx, iotsdk.MethodSubscribe, iotsdk.SubscribeParams{Conn: handle, Stream: id, Call: wireCall(call)}, nil); err != nil {
		c.plugin.lock.Lock()
		if c.plugin.streams != nil {
			delete(c.plugin.streams, id)
		}
		c.plugin.lock.Unlock()
		return c.named(err)
	}
	select {
	case err := <-stream.ended:
		return c.named(err)
	case <-ctx.Done():
		quick, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		c.plugin.call(quick, iotsdk.MethodUnsubscribe, iotsdk.StreamParams{Stream: id}, nil)
		return nil
	}
}

func (c *pluginConn) Close() error {
	c.lock.Lock()
	handle, generation := c.handle, c.generation
	c.lock.Unlock()
	c.plugin.lock.Lock()
	alive := c.plugin.process != nil && c.plugin.generation == generation && !c.plugin.stopped
	c.plugin.lock.Unlock()
	if !alive {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return c.plugin.call(ctx, iotsdk.MethodClose, iotsdk.ConnParams{Conn: handle}, nil)
}

// named puts the device's name, rather than the plugin's, on a device error.
func (c *pluginConn) named(err error) error {
	var deviceErr *DeviceError
	if errors.As(err, &deviceErr) {
		return &DeviceError{Device: c.device.Name, Timeout: deviceErr.Timeout, Err: deviceErr.Err}
	}
	return err
}

// KindSchema builds the full workload schema of one plugin kind from the
// spec schema the plugin supplied.
func (p *Plugin) KindSchema(kind iotsdk.Kind) (apiVersion string, schema map[string]interface{}) {
	apiVersion = p.Protocol() + ".iot.phz/v1"
	spec := map[string]interface{}{"type": "object"}
	for keyword, value := range kind.Spec {
		spec[keyword] = value
	}
	return apiVersion, map[string]interface{}{
		"$schema":     "http://json-schema.org/draft-07/schema#",
		"title":       kind.Name,
		"description": kind.Description,
		"type":        "object",
		"required":    []interface{}{"apiVersion", "kind", "spec"},
		"properties": map[string]interface{}{
			"apiVersion": map[string]interface{}{"const": apiVersion},
			"kind":       map[string]interface{}{"type": "string"},
			"spec":       spec,
		},
	}
}
