// Package iotsdk is the SDK for extending the IoT agent: write a driver for
// a new protocol, or a simulator for a device, as a small separate program.
//
// The agent starts the program and talks to it over its standard input and
// output, one JSON message per line. The SDK hides that: implement Driver
// and call Serve.
//
//	func main() { iotsdk.Serve(myDriver{}) }
//
// See README.md in this folder for a walk-through. The wire format is
// documented in PROTOCOL.md for SDKs in other languages.
package iotsdk

import "encoding/json"

// ProtocolVersion is the version of the wire format between the agent and
// a plugin.
const ProtocolVersion = 1

// Wire messages. Every message is one line of JSON.
//
//	request       agent -> plugin   {"id": 7, "method": "execute", "params": {...}}
//	response      plugin -> agent   {"id": 7, "result": {...}}  or  {"id": 7, "error": {...}}
//	notification  plugin -> agent   {"method": "message", "params": {...}}
type Message struct {
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *WireError      `json:"error,omitempty"`
}

// Methods the agent calls.
const (
	MethodDescribe    = "describe"    // -> Description
	MethodOpen        = "open"        // OpenParams -> OpenResult
	MethodExecute     = "execute"     // ExecuteParams -> ExecuteResult
	MethodSubscribe   = "subscribe"   // SubscribeParams -> {} ; then "message" notifications
	MethodUnsubscribe = "unsubscribe" // StreamParams -> {}
	MethodClose       = "close"       // ConnParams -> {}
)

// Notifications a plugin sends.
const (
	NotifyMessage     = "message"     // MessageParams: one message of a stream
	NotifyStreamEnded = "streamEnded" // StreamEndedParams: the stream stopped
	NotifyLog         = "log"         // LogParams: a line for the agent's log
)

// Error kinds, which decide the HTTP status the agent answers with.
const (
	ErrorDevice   = "device"   // the device is unreachable or failed: 502, or 504 with Timeout
	ErrorCall     = "call"     // the call cannot be carried out as asked: 422
	ErrorNotFound = "notFound" // the thing addressed does not exist: 404
	ErrorInternal = "internal" // anything else: 500
)

type WireError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Timeout bool   `json:"timeout,omitempty"`
}

// Description is what a plugin says about itself.
type Description struct {
	ProtocolVersion int    `json:"protocolVersion"`
	Protocol        string `json:"protocol"` // used in apiVersion: "<protocol>.iot.phz/v1"
	Kinds           []Kind `json:"kinds"`
}

// Kind is one operation a driver offers.
type Kind struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Stream marks a kind that delivers messages over time (Subscribe)
	// instead of answering once (Execute).
	Stream bool `json:"stream,omitempty"`
	// Spec is the JSON Schema of the kind's spec: "properties", "required"
	// and so on. The agent validates every workload against it before the
	// driver sees it. Leave it nil to accept any spec.
	Spec map[string]interface{} `json:"spec,omitempty"`
}

// Device is one endpoint, as declared by a Device manifest.
type Device struct {
	Name     string                 `json:"name"`
	Labels   map[string]string      `json:"labels,omitempty"`
	Protocol string                 `json:"protocol"`
	Address  string                 `json:"address"`
	Options  map[string]interface{} `json:"options,omitempty"`
}

// Call is one operation against a device.
type Call struct {
	Kind string                 `json:"kind"`
	Spec map[string]interface{} `json:"spec,omitempty"`
	// The request that triggered the call. Most drivers only need Spec.
	Method string                 `json:"method,omitempty"`
	Params map[string]interface{} `json:"params,omitempty"`
	Data   map[string]interface{} `json:"data,omitempty"`
}

type OpenParams struct {
	Device Device `json:"device"`
}

type OpenResult struct {
	Conn int64 `json:"conn"`
}

type ConnParams struct {
	Conn int64 `json:"conn"`
}

type ExecuteParams struct {
	Conn int64 `json:"conn"`
	Call Call  `json:"call"`
}

type ExecuteResult struct {
	Output interface{} `json:"output"`
}

type SubscribeParams struct {
	Conn   int64 `json:"conn"`
	Stream int64 `json:"stream"` // chosen by the agent, unique per plugin
	Call   Call  `json:"call"`
}

type StreamParams struct {
	Stream int64 `json:"stream"`
}

type MessageParams struct {
	Stream  int64                  `json:"stream"`
	Message map[string]interface{} `json:"message"`
}

type StreamEndedParams struct {
	Stream int64      `json:"stream"`
	Error  *WireError `json:"error,omitempty"`
}

type LogParams struct {
	Level   string `json:"level"` // info, warn or error
	Message string `json:"message"`
}
