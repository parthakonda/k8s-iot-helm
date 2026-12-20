// Package pistons holds the protocol drivers. A driver turns a rendered
// workload (kind + spec) into traffic on the wire.
//
// Adding a protocol means adding one file here that implements Driver and
// calls Register from init, plus the JSON schemas of its kinds. The engine
// itself does not change.
package pistons

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Device is one physical (or logical) endpoint, as declared by a Device
// manifest.
type Device struct {
	Name     string
	Labels   map[string]string
	Protocol string
	Address  string
	Options  map[string]interface{}
}

// Call is one operation against a device.
type Call struct {
	Kind string                 // as written in the manifest; matched case-insensitively
	Spec map[string]interface{} // rendered and schema-validated spec

	// The request that triggered the call. Most drivers only need Spec;
	// the database driver maps Method, Params and Data onto CRUD.
	Method string
	Params map[string]interface{}
	Data   map[string]interface{}
}

// Conn is the session with one device. The engine never runs two calls on
// the same Conn at once, so implementations need no locking of their own.
// A Conn connects on first use and reconnects after a failure.
type Conn interface {
	Execute(ctx context.Context, call Call) (interface{}, error)
	Close() error
}

// Driver implements one protocol.
type Driver interface {
	// Protocol is the name used in a Device's spec.protocol and in the
	// apiVersion of workloads: "<protocol>.iot.phz/v1".
	Protocol() string
	// Kinds lists the workload kinds the driver can execute.
	Kinds() []string
	// Open checks the device's settings and returns its Conn. It must not
	// touch the network, so that an offline device does not stop startup.
	Open(device Device) (Conn, error)
}

var (
	registryLock sync.RWMutex
	registry     = map[string]Driver{}
)

// Register makes a driver available. It panics on a duplicate protocol.
func Register(driver Driver) {
	registryLock.Lock()
	defer registryLock.Unlock()
	protocol := strings.ToLower(driver.Protocol())
	if _, exists := registry[protocol]; exists {
		panic(fmt.Sprintf("pistons: driver for protocol %q registered twice", protocol))
	}
	registry[protocol] = driver
}

// Lookup returns the driver of a protocol.
func Lookup(protocol string) (Driver, bool) {
	registryLock.RLock()
	defer registryLock.RUnlock()
	driver, found := registry[strings.ToLower(protocol)]
	return driver, found
}

// Protocols lists the registered protocols.
func Protocols() []string {
	registryLock.RLock()
	defer registryLock.RUnlock()
	protocols := make([]string, 0, len(registry))
	for protocol := range registry {
		protocols = append(protocols, protocol)
	}
	sort.Strings(protocols)
	return protocols
}

// Supports reports whether a driver executes the given kind.
func Supports(driver Driver, kind string) bool {
	for _, candidate := range driver.Kinds() {
		if strings.EqualFold(candidate, kind) {
			return true
		}
	}
	return false
}
