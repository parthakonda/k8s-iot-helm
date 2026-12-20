package loaders

import (
	"encoding/base64"
	"fmt"
	"io/fs"
	"text/template"

	"iot_engine/configs"
	"iot_engine/resolvers"
)

// decodeMap replaces every base64 string in the map, at any depth, with its
// decoded text.
func decodeMap(values map[string]interface{}, path string) error {
	for key, value := range values {
		switch typed := value.(type) {
		case map[string]interface{}:
			if err := decodeMap(typed, path+key+"."); err != nil {
				return err
			}
		case string:
			decoded, err := base64.StdEncoding.DecodeString(typed)
			if err != nil {
				// Never echo the value: it is a secret.
				return fmt.Errorf("data.%s%s is not valid base64 (use stringData for plain text)", path, key)
			}
			values[key] = string(decoded)
		}
	}
	return nil
}

// LoadSecrets reads the Secrets under fsys, keyed by metadata.name and
// available to templates as .Secret.<name>.<key>. As in Kubernetes, "data"
// holds base64 values and "stringData" holds plain text; stringData wins.
func LoadSecrets(fsys fs.FS, schemas *resolvers.Schemas, values map[string]interface{}, functions template.FuncMap) (map[string]map[string]interface{}, error) {
	manifests, err := LoadManifests(fsys, configs.SecretKind, schemas, map[string]interface{}{"Values": values}, functions)
	if err != nil {
		return nil, fmt.Errorf("secret %v", err)
	}
	secrets := map[string]map[string]interface{}{}
	for _, item := range manifests {
		decoded := item.Data
		if decoded == nil {
			decoded = map[string]interface{}{}
		}
		if err := decodeMap(decoded, ""); err != nil {
			return nil, fmt.Errorf("secret %s: %v", item.Where, err)
		}
		for key, value := range item.StringData {
			decoded[key] = value
		}
		secrets[item.Metadata.Name] = decoded
	}
	return secrets, nil
}
