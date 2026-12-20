package loaders

import (
	"fmt"
	"io/fs"

	"iot_engine/configs"
	"iot_engine/resolvers"
)

// LoadConfigMaps reads the ConfigMaps under fsys, keyed by metadata.name and
// available to templates as .ConfigMap.<name>.<key>. A ConfigMap may itself
// use .Values and the template functions (for example env).
func LoadConfigMaps(fsys fs.FS, schemas *resolvers.Schemas, values map[string]interface{}) (map[string]map[string]interface{}, error) {
	manifests, err := LoadManifests(fsys, configs.ConfigMapKind, schemas, map[string]interface{}{"Values": values})
	if err != nil {
		return nil, fmt.Errorf("configmap %v", err)
	}
	configMaps := map[string]map[string]interface{}{}
	for _, item := range manifests {
		configMaps[item.Metadata.Name] = item.Data
	}
	return configMaps, nil
}
