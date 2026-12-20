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

// StreamDriver is a Driver whose devices can also push data: subscriptions,
// change notifications, queues. Its stream kinds cannot be exposed as HTTP
// routes; a Job listens to them.
type StreamDriver interface {
	Driver
	StreamKinds() []string
}

// Subscriber is implemented by the Conn of a StreamDriver. Subscribe hands
// every incoming message to deliver until ctx is done, and returns an error
// if the stream breaks. Unlike Execute it is called without holding the
// device, so it must be safe to run next to Execute.
type Subscriber interface {
	Subscribe(ctx context.Context, call Call, deliver func(message map[string]interface{})) error
}

var (
	builtInLock sync.RWMutex
	builtIn     = map[string]Driver{}
)

// Register makes a built-in driver available to every Registry. Call it
// from init. It panics on a duplicate protocol.
func Register(driver Driver) {
	builtInLock.Lock()
	defer builtInLock.Unlock()
	protocol := strings.ToLower(driver.Protocol())
	if _, exists := builtIn[protocol]; exists {
		panic(fmt.Sprintf("pistons: driver for protocol %q registered twice", protocol))
	}
	builtIn[protocol] = driver
}

// Lookup returns a built-in driver.
func Lookup(protocol string) (Driver, bool) {
	builtInLock.RLock()
	defer builtInLock.RUnlock()
	driver, found := builtIn[strings.ToLower(protocol)]
	return driver, found
}

// Registry is the set of drivers one agent can use: the built-in ones plus
// any plugins added to it.
type Registry struct {
	lock    sync.RWMutex
	drivers map[string]Driver
}

// NewRegistry returns a registry holding the built-in drivers.
func NewRegistry() *Registry {
	builtInLock.RLock()
	defer builtInLock.RUnlock()
	registry := &Registry{drivers: map[string]Driver{}}
	for protocol, driver := range builtIn {
		registry.drivers[protocol] = driver
	}
	return registry
}

// Add makes another driver available, for example a plugin.
func (r *Registry) Add(driver Driver) error {
	r.lock.Lock()
	defer r.lock.Unlock()
	protocol := strings.ToLower(driver.Protocol())
	if _, exists := r.drivers[protocol]; exists {
		return fmt.Errorf("a driver for protocol %q is already registered", protocol)
	}
	r.drivers[protocol] = driver
	return nil
}

// Only returns a registry limited to the given protocols.
func (r *Registry) Only(protocols []string) *Registry {
	r.lock.RLock()
	defer r.lock.RUnlock()
	limited := &Registry{drivers: map[string]Driver{}}
	for _, protocol := range protocols {
		if driver, found := r.drivers[strings.ToLower(protocol)]; found {
			limited.drivers[strings.ToLower(protocol)] = driver
		}
	}
	return limited
}

// Lookup returns the driver of a protocol.
func (r *Registry) Lookup(protocol string) (Driver, bool) {
	r.lock.RLock()
	defer r.lock.RUnlock()
	driver, found := r.drivers[strings.ToLower(protocol)]
	return driver, found
}

// Protocols lists the registered protocols.
func (r *Registry) Protocols() []string {
	r.lock.RLock()
	defer r.lock.RUnlock()
	protocols := make([]string, 0, len(r.drivers))
	for protocol := range r.drivers {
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

// SupportsStream reports whether a driver can subscribe with the given kind.
func SupportsStream(driver Driver, kind string) bool {
	streaming, isStreaming := driver.(StreamDriver)
	if !isStreaming {
		return false
	}
	for _, candidate := range streaming.StreamKinds() {
		if strings.EqualFold(candidate, kind) {
			return true
		}
	}
	return false
}

// AllKinds lists a driver's kinds, stream kinds included.
func AllKinds(driver Driver) []string {
	kinds := append([]string{}, driver.Kinds()...)
	if streaming, isStreaming := driver.(StreamDriver); isStreaming {
		kinds = append(kinds, streaming.StreamKinds()...)
	}
	return kinds
}
