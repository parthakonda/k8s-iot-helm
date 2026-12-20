package simulators

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Instance is a running simulator.
type Instance interface {
	// Addr is the address the simulator listens on.
	Addr() string
	// Close stops it.
	Close()
}

// Factory starts a simulator of one protocol from the settings in a
// Simulator manifest.
type Factory func(listen string, config map[string]interface{}) (Instance, error)

var (
	factoryLock sync.RWMutex
	factories   = map[string]Factory{}
)

// Register makes a kind of simulator available under a protocol name.
func Register(protocol string, factory Factory) {
	factoryLock.Lock()
	defer factoryLock.Unlock()
	factories[strings.ToLower(protocol)] = factory
}

// Start starts a simulator of the given protocol.
func Start(protocol, listen string, config map[string]interface{}) (Instance, error) {
	factoryLock.RLock()
	factory, found := factories[strings.ToLower(protocol)]
	factoryLock.RUnlock()
	if !found {
		return nil, fmt.Errorf("no simulator for protocol %q (available: %s)", protocol, strings.Join(Protocols(), ", "))
	}
	return factory(listen, config)
}

// Protocols lists the protocols that can be simulated.
func Protocols() []string {
	factoryLock.RLock()
	defer factoryLock.RUnlock()
	names := make([]string, 0, len(factories))
	for name := range factories {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func init() {
	Register("modbus", modbusFromConfig)
	// One text simulator serves every line-based protocol.
	for _, protocol := range []string{"telnet", "scpi", "line"} {
		Register(protocol, lineFromConfig)
	}
	Register("http", httpFromConfig)
}
