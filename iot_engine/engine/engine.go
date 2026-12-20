// Package engine ties everything together: it loads the manifests, and for
// every request it renders the workload, validates it, finds the device and
// hands the call to the device's driver.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"text/template"
	"time"

	"iot_engine/configs"
	"iot_engine/loaders"
	"iot_engine/pistons"
	"iot_engine/resolvers"
	"iot_engine/resources"
)

// Options says where each kind of manifest is read from.
type Options struct {
	Schemas    fs.FS // JSON schemas of all kinds
	Bindings   fs.FS // reusable template blocks
	Values     fs.FS
	ConfigMaps fs.FS
	Secrets    fs.FS
	Devices    fs.FS
	Workloads  fs.FS
	Services   fs.FS
	Jobs       fs.FS // optional
	Simulators fs.FS // optional

	// Functions is the template function set. Nil means all of them;
	// contrib.SandboxFuncMap hides the host's environment from manifests.
	Functions template.FuncMap
	// SimulatorsAnyAddress lets simulators listen beyond this machine.
	SimulatorsAnyAddress bool
	// DryRun checks everything but starts nothing: simulators stay off.
	DryRun bool

	// Drivers is the set of drivers to use. Nil means the built-in ones.
	Drivers *pistons.Registry
	// KindSchemas are schemas of kinds that do not come from the Schemas
	// folder: plugin drivers bring their own.
	KindSchemas []KindSchema
}

// KindSchema is the JSON schema of one kind.
type KindSchema struct {
	APIVersion string
	Kind       string
	Schema     map[string]interface{}
}

// Device is a declared device together with its live session.
type Device struct {
	pistons.Device
	conn pistons.Conn
	// busy serialises access: one workload at a time per device, so the
	// steps of two requests never interleave on the wire.
	busy chan struct{}

	statusLock sync.Mutex
	status     DeviceStatus
}

// DeviceStatus is what the agent has seen of a device so far.
type DeviceStatus struct {
	Calls       int64     `json:"calls"`
	Errors      int64     `json:"errors"`
	LastSuccess time.Time `json:"lastSuccess,omitempty"`
	LastFailure time.Time `json:"lastFailure,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
	LastLatency float64   `json:"lastLatencySeconds"`
	// State is "unknown" until the first call, then "up" or "down" after
	// the outcome of the latest one.
	State string `json:"state"`
}

// Status returns a snapshot of the device's status.
func (d *Device) Status() DeviceStatus {
	d.statusLock.Lock()
	defer d.statusLock.Unlock()
	status := d.status
	if status.State == "" {
		status.State = "unknown"
	}
	return status
}

// record notes the outcome of one call. Only failures of the device itself
// count against it; a bad request does not make a device "down".
func (d *Device) record(started time.Time, err error) {
	d.statusLock.Lock()
	defer d.statusLock.Unlock()
	d.status.Calls++
	d.status.LastLatency = time.Since(started).Seconds()
	var deviceErr *pistons.DeviceError
	if errors.As(err, &deviceErr) {
		d.status.Errors++
		d.status.LastFailure = time.Now()
		d.status.LastError = err.Error()
		d.status.State = "down"
		return
	}
	d.status.LastSuccess = time.Now()
	d.status.State = "up"
}

func (d *Device) acquire(ctx context.Context) error {
	select {
	case d.busy <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *Device) release() { <-d.busy }

// Engine is the loaded, validated set of manifests.
type Engine struct {
	Schemas    *resolvers.Schemas
	Values     map[string]interface{}
	ConfigMaps map[string]map[string]interface{}
	Secrets    map[string]map[string]interface{}
	Devices    []*Device
	Workloads  []*resolvers.Workload
	Services   []*resolvers.Service

	Jobs       []*Job
	Simulators []*Simulator

	drivers   *pistons.Registry
	functions template.FuncMap
	targets   map[*resolvers.Workload][]*Device
	stop      context.CancelFunc // stops the jobs
	running   sync.WaitGroup
}

// Load reads and cross-checks every manifest. It fails on the first
// problem, so a bad manifest stops the agent at startup instead of
// surfacing on a request. It does not connect to any device.
func Load(options Options) (*Engine, error) {
	engine := &Engine{targets: map[*resolvers.Workload][]*Device{}, drivers: options.Drivers}
	if engine.drivers == nil {
		engine.drivers = pistons.NewRegistry()
	}
	var err error

	if engine.Schemas, err = resolvers.LoadSchemas(options.Schemas); err != nil {
		return nil, err
	}
	for _, extra := range options.KindSchemas {
		if err = engine.Schemas.Add(extra.APIVersion, extra.Kind, extra.Schema); err != nil {
			return nil, err
		}
	}
	if err = engine.checkDriverSchemas(); err != nil {
		return nil, err
	}
	if engine.Values, err = loaders.LoadValues(options.Values); err != nil {
		return nil, err
	}
	if engine.ConfigMaps, err = loaders.LoadConfigMaps(options.ConfigMaps, engine.Schemas, engine.Values, options.Functions); err != nil {
		return nil, err
	}
	if engine.Secrets, err = loaders.LoadSecrets(options.Secrets, engine.Schemas, engine.Values, options.Functions); err != nil {
		return nil, err
	}

	engine.functions = options.Functions
	// From here on a failure must not leave simulators or sessions behind.
	loaded := false
	defer func() {
		if !loaded {
			engine.Close()
		}
	}()
	if options.Simulators != nil {
		if err = engine.loadSimulators(options.Simulators, options.SimulatorsAnyAddress, options.DryRun); err != nil {
			return nil, err
		}
	}

	declared, err := loaders.LoadDevices(options.Devices, engine.Schemas, engine.staticData(), options.Functions)
	if err != nil {
		return nil, err
	}
	for _, device := range declared {
		driver, found := engine.drivers.Lookup(device.Protocol)
		if !found {
			return nil, fmt.Errorf("device %q: no driver for protocol %q (available: %s)",
				device.Name, device.Protocol, strings.Join(engine.drivers.Protocols(), ", "))
		}
		conn, err := driver.Open(device)
		if err != nil {
			return nil, fmt.Errorf("device %q: %v", device.Name, err)
		}
		engine.Devices = append(engine.Devices, &Device{Device: device, conn: conn, busy: make(chan struct{}, 1)})
	}

	library, err := loaders.LoadTemplates(options.Bindings, options.Functions)
	if err != nil {
		return nil, err
	}
	if engine.Workloads, err = resolvers.LoadWorkloads(options.Workloads, library, engine.Schemas, engine.drivers); err != nil {
		return nil, err
	}
	for _, workload := range engine.Workloads {
		if workload.Protocol == "" {
			continue
		}
		for _, device := range engine.Devices {
			if device.Protocol == workload.Protocol && workload.DeviceSelector.Matches(device.Labels) {
				engine.targets[workload] = append(engine.targets[workload], device)
			}
		}
		if len(engine.targets[workload]) == 0 {
			return nil, fmt.Errorf("workload %s: no %s device matches deviceSelector {%s}",
				workload.File, workload.Protocol, workload.DeviceSelector)
		}
	}

	if engine.Services, err = resolvers.LoadServices(options.Services, engine.Workloads); err != nil {
		return nil, err
	}
	if options.Jobs != nil {
		if engine.Jobs, err = loadJobs(options.Jobs, engine); err != nil {
			return nil, err
		}
	}
	if len(engine.Services) == 0 && len(engine.Jobs) == 0 {
		return nil, fmt.Errorf("no services and no jobs found: nothing to do")
	}
	loaded = true
	return engine, nil
}

// checkDriverSchemas makes sure every kind a driver offers can be validated.
func (e *Engine) checkDriverSchemas() error {
	if !e.Schemas.Has(configs.CoreAPIVersion, configs.ActionKind) {
		return fmt.Errorf("schema for %s %s is missing", configs.CoreAPIVersion, configs.ActionKind)
	}
	for _, protocol := range e.drivers.Protocols() {
		driver, _ := e.drivers.Lookup(protocol)
		for _, kind := range pistons.AllKinds(driver) {
			if !e.Schemas.Has(resources.APIVersionFor(protocol), kind) {
				return fmt.Errorf("schema for %s %s is missing", resources.APIVersionFor(protocol), kind)
			}
		}
	}
	return nil
}

// Targets lists the devices a workload can run on.
func (e *Engine) Targets(workload *resolvers.Workload) []*Device {
	return e.targets[workload]
}

// Close stops the jobs and ends the sessions with all devices.
func (e *Engine) Close() {
	if e.stop != nil {
		e.stop()
		e.running.Wait()
	}
	for _, device := range e.Devices {
		device.conn.Close()
	}
	for _, simulator := range e.Simulators {
		simulator.Stop()
	}
}

// staticData is what the manifests rendered once at startup can refer to.
func (e *Engine) staticData() map[string]interface{} {
	simulators := map[string]interface{}{}
	for _, simulator := range e.Simulators {
		simulators[simulator.Name] = simulator.templateData()
	}
	return map[string]interface{}{
		"Values":    e.Values,
		"ConfigMap": generic(e.ConfigMaps),
		"Secret":    generic(e.Secrets),
		"Simulator": simulators,
	}
}

// pickDevice chooses the device a request runs on. A workload with a single
// target needs no hint; with several, the request must name one.
func (e *Engine) pickDevice(workload *resolvers.Workload, name string) (*Device, error) {
	candidates := e.targets[workload]
	if name != "" {
		for _, device := range candidates {
			if device.Name == name {
				return device, nil
			}
		}
		return nil, &NotFoundError{Message: fmt.Sprintf("workload %q has no device named %q", workload.Metadata.Name, name)}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	names := make([]string, 0, len(candidates))
	for _, device := range candidates {
		names = append(names, device.Name)
	}
	return nil, &InputError{Message: fmt.Sprintf(
		"workload %q can run on %d devices (%s); name one with the %q path or query parameter",
		workload.Metadata.Name, len(candidates), strings.Join(names, ", "), configs.DeviceParam)}
}
