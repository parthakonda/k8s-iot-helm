package loaders

import (
	"fmt"
	"io/fs"
	"strings"
	"text/template"

	"iot_engine/configs"
	"iot_engine/pistons"
	"iot_engine/resolvers"
)

// LoadDevices reads the Device manifests under fsys:
//
//	apiVersion: iot.phz/v1
//	kind: Device
//	metadata:
//	  name: lasair-01
//	  labels: {model: lasair}
//	spec:
//	  protocol: modbus
//	  address: "{{ .ConfigMap.lasair.host }}:{{ .ConfigMap.lasair.port }}"
//	  options: {slaveId: 238, timeout: 5s}
//
// A Device may use .Values, .ConfigMap and .Secret.
func LoadDevices(fsys fs.FS, schemas *resolvers.Schemas, data map[string]interface{}, functions template.FuncMap) ([]pistons.Device, error) {
	manifests, err := LoadManifests(fsys, configs.DeviceKind, schemas, data, functions)
	if err != nil {
		return nil, fmt.Errorf("device %v", err)
	}
	devices := make([]pistons.Device, 0, len(manifests))
	for _, item := range manifests {
		protocol, _ := item.Spec["protocol"].(string)
		address, _ := item.Spec["address"].(string)
		options, _ := item.Spec["options"].(map[string]interface{})
		devices = append(devices, pistons.Device{
			Name:     item.Metadata.Name,
			Labels:   item.Metadata.Labels,
			Protocol: strings.ToLower(protocol),
			Address:  address,
			Options:  options,
		})
	}
	return devices, nil
}
