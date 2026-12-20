package configs

// API groups. A workload's apiVersion is "<protocol>.iot.phz/v1", core
// resources (Device, device-less Action) use "iot.phz/v1" and ConfigMap /
// Secret use plain "v1", the way Kubernetes does.
const (
	Group          = "iot.phz"
	Version        = "v1"
	CoreAPIVersion = Group + "/" + Version
)

// Kinds the engine itself understands. Every other kind belongs to a driver.
const (
	DeviceKind    = "Device"
	ConfigMapKind = "ConfigMap"
	SecretKind    = "Secret"
	ActionKind    = "Action"
)

// DeviceParam is the reserved path / query parameter that picks one device
// when a workload targets several.
const DeviceParam = "device"

// MaxBodyBytes caps the size of a request body.
const MaxBodyBytes = 1 << 20
