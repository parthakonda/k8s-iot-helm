// Package engine ties everything together: it loads the manifests, and for
// every request it renders the workload, validates it, finds the device and
// hands the call to the device's driver.
package engine

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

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
}

// Device is a declared device together with its live session.
type Device struct {
	pistons.Device
	conn pistons.Conn
	// busy serialises access: one workload at a time per device, so the
	// steps of two requests never interleave on the wire.
	busy chan struct{}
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

	targets map[*resolvers.Workload][]*Device
}

// Load reads and cross-checks every manifest. It fails on the first
// problem, so a bad manifest stops the agent at startup instead of
// surfacing on a request. It does not connect to any device.
func Load(options Options) (*Engine, error) {
	engine := &Engine{targets: map[*resolvers.Workload][]*Device{}}
	var err error

	if engine.Schemas, err = resolvers.LoadSchemas(options.Schemas); err != nil {
		return nil, err
	}
	if err = engine.checkDriverSchemas(); err != nil {
		return nil, err
	}
	if engine.Values, err = loaders.LoadValues(options.Values); err != nil {
		return nil, err
	}
	if engine.ConfigMaps, err = loaders.LoadConfigMaps(options.ConfigMaps, engine.Schemas, engine.Values); err != nil {
		return nil, err
	}
	if engine.Secrets, err = loaders.LoadSecrets(options.Secrets, engine.Schemas, engine.Values); err != nil {
		return nil, err
	}

	declared, err := loaders.LoadDevices(options.Devices, engine.Schemas, map[string]interface{}{
		"Values":    engine.Values,
		"ConfigMap": generic(engine.ConfigMaps),
		"Secret":    generic(engine.Secrets),
	})
	if err != nil {
		return nil, err
	}
	for _, device := range declared {
		driver, found := pistons.Lookup(device.Protocol)
		if !found {
			return nil, fmt.Errorf("device %q: no driver for protocol %q (available: %s)",
				device.Name, device.Protocol, strings.Join(pistons.Protocols(), ", "))
		}
		conn, err := driver.Open(device)
		if err != nil {
			return nil, fmt.Errorf("device %q: %v", device.Name, err)
		}
		engine.Devices = append(engine.Devices, &Device{Device: device, conn: conn, busy: make(chan struct{}, 1)})
	}

	library, err := loaders.LoadTemplates(options.Bindings)
	if err != nil {
		return nil, err
	}
	if engine.Workloads, err = resolvers.LoadWorkloads(options.Workloads, library, engine.Schemas); err != nil {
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
	if len(engine.Services) == 0 {
		return nil, fmt.Errorf("no services found: nothing to expose")
	}
	return engine, nil
}

// checkDriverSchemas makes sure every kind a driver offers can be validated.
func (e *Engine) checkDriverSchemas() error {
	if !e.Schemas.Has(configs.CoreAPIVersion, configs.ActionKind) {
		return fmt.Errorf("schema for %s %s is missing", configs.CoreAPIVersion, configs.ActionKind)
	}
	for _, protocol := range pistons.Protocols() {
		driver, _ := pistons.Lookup(protocol)
		for _, kind := range driver.Kinds() {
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

// Close ends the sessions with all devices.
func (e *Engine) Close() {
	for _, device := range e.Devices {
		device.conn.Close()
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
