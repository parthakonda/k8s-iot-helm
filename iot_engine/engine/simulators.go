package engine

import (
	"fmt"
	"io/fs"
	"net"
	"sync"

	"iot_engine/loaders"
	"iot_engine/simulators"
)

// Simulator is a stand-in for a device that the agent itself runs:
//
//	apiVersion: iot.phz/v1
//	kind: Simulator
//	metadata:
//	  name: lasair-sim
//	spec:
//	  protocol: modbus
//	  listen: 127.0.0.1:0          # port 0 picks a free one
//	  autoStart: true              # the default
//	  config:
//	    inputRegisters:
//	      - {address: 204, registers: 7, string: "SN12345"}
//
// A Device can then point at it, whatever port it got:
//
//	address: {{ .Simulator.lasair-sim.address }}    # use: index .Simulator "lasair-sim"
//
// Simulators start before the Devices are read.
type Simulator struct {
	Name     string
	Protocol string
	Listen   string
	Config   map[string]interface{}

	lock     sync.Mutex
	instance simulators.Instance
	address  string // the last address it listened on
}

// SimulatorStatus describes a simulator for the status API.
type SimulatorStatus struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Running  bool   `json:"running"`
	Address  string `json:"address,omitempty"`
}

// Status returns a snapshot.
func (s *Simulator) Status() SimulatorStatus {
	s.lock.Lock()
	defer s.lock.Unlock()
	return SimulatorStatus{Name: s.Name, Protocol: s.Protocol, Running: s.instance != nil, Address: s.address}
}

// Start starts the simulator if it is not running. A simulator that was
// given a free port keeps it when it is started again.
func (s *Simulator) Start() error {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.instance != nil {
		return nil
	}
	listen := s.Listen
	if s.address != "" {
		listen = s.address
	}
	instance, err := simulators.Start(s.Protocol, listen, s.Config)
	if err != nil {
		return fmt.Errorf("simulator %q: %v", s.Name, err)
	}
	s.instance, s.address = instance, instance.Addr()
	return nil
}

// Stop stops the simulator, as if the device were switched off.
func (s *Simulator) Stop() {
	s.lock.Lock()
	defer s.lock.Unlock()
	if s.instance != nil {
		s.instance.Close()
		s.instance = nil
	}
}

func (s *Simulator) templateData() map[string]interface{} {
	status := s.Status()
	host, port, _ := net.SplitHostPort(status.Address)
	return map[string]interface{}{"address": status.Address, "host": host, "port": port, "protocol": s.Protocol}
}

func (e *Engine) loadSimulators(fsys fs.FS, anyAddress, dryRun bool) error {
	manifests, err := loaders.LoadManifests(fsys, "Simulator", e.Schemas, map[string]interface{}{
		"Values":    e.Values,
		"ConfigMap": generic(e.ConfigMaps),
		"Secret":    generic(e.Secrets),
	}, e.functions)
	if err != nil {
		return fmt.Errorf("simulator %v", err)
	}
	for _, manifest := range manifests {
		protocol, _ := manifest.Spec["protocol"].(string)
		listen, _ := manifest.Spec["listen"].(string)
		if listen == "" {
			listen = "127.0.0.1:0"
		}
		host, _, err := net.SplitHostPort(listen)
		if err != nil {
			return fmt.Errorf("simulator %s: spec.listen %q must be host:port", manifest.Where, listen)
		}
		if ip := net.ParseIP(host); !anyAddress && (ip == nil || !ip.IsLoopback()) {
			return fmt.Errorf("simulator %s: spec.listen must be on 127.0.0.1; listening on %q is not allowed here", manifest.Where, host)
		}
		config, _ := manifest.Spec["config"].(map[string]interface{})
		simulator := &Simulator{Name: manifest.Metadata.Name, Protocol: protocol, Listen: listen, Config: config}
		e.Simulators = append(e.Simulators, simulator)
		// Start even a simulator with autoStart: false once, so that a bad
		// config fails now and Devices can learn its address.
		if err := simulator.Start(); err != nil {
			return err
		}
		autoStart, given := manifest.Spec["autoStart"].(bool)
		if dryRun || (given && !autoStart) {
			simulator.Stop()
		}
	}
	return nil
}

// Simulator returns a simulator by name.
func (e *Engine) Simulator(name string) *Simulator {
	for _, simulator := range e.Simulators {
		if simulator.Name == name {
			return simulator
		}
	}
	return nil
}
