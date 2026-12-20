package loaders

import (
	"fmt"
	"io/fs"

	"sigs.k8s.io/yaml"

	"iot_engine/helpers"
)

// LoadValues merges every values file under fsys into one map, available to
// templates as .Values. Later files win over earlier ones.
func LoadValues(fsys fs.FS) (map[string]interface{}, error) {
	files, err := helpers.ReadFiles(fsys, ".yaml", ".yml")
	if err != nil {
		return nil, err
	}
	values := map[string]interface{}{}
	for _, file := range files {
		var document map[string]interface{}
		if err := yaml.UnmarshalStrict([]byte(file.Content), &document); err != nil {
			return nil, fmt.Errorf("values %s: %v", file.Name, err)
		}
		for key, value := range document {
			values[key] = value
		}
	}
	return values, nil
}
