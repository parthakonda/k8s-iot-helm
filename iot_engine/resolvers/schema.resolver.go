// Package resolvers loads the schemas, workloads and services and links
// them together.
package resolvers

import (
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/xeipuuv/gojsonschema"

	"iot_engine/helpers"
	"iot_engine/resources"
)

// GVKKeyword is the schema keyword that says which kind a schema describes,
// modelled on Kubernetes' x-kubernetes-group-version-kind:
//
//	"x-iot-group-version-kind": {"group": "modbus.iot.phz", "version": "v1", "kind": "ReadCoil"}
const GVKKeyword = "x-iot-group-version-kind"

// Schemas is the set of kinds the engine knows how to validate. It plays
// the role CustomResourceDefinitions play in Kubernetes.
type Schemas struct {
	compiled map[string]*gojsonschema.Schema
}

// LoadSchemas compiles every *.json schema under fsys.
func LoadSchemas(fsys fs.FS) (*Schemas, error) {
	files, err := helpers.ReadFiles(fsys, ".json")
	if err != nil {
		return nil, err
	}
	schemas := &Schemas{compiled: map[string]*gojsonschema.Schema{}}
	for _, file := range files {
		var document map[string]interface{}
		if err := json.Unmarshal([]byte(file.Content), &document); err != nil {
			return nil, fmt.Errorf("schema %s: %v", file.Name, err)
		}
		gvk, _ := document[GVKKeyword].(map[string]interface{})
		group, _ := gvk["group"].(string)
		version, _ := gvk["version"].(string)
		kind, _ := gvk["kind"].(string)
		if version == "" || kind == "" {
			return nil, fmt.Errorf("schema %s: %q must give at least version and kind", file.Name, GVKKeyword)
		}
		apiVersion := version
		if group != "" {
			apiVersion = group + "/" + version
		}
		key := resources.SchemaKey(apiVersion, kind)
		if _, duplicate := schemas.compiled[key]; duplicate {
			return nil, fmt.Errorf("schema %s: %s %s is already defined by another file", file.Name, apiVersion, kind)
		}
		compiled, err := helpers.CompileSchema(document)
		if err != nil {
			return nil, fmt.Errorf("schema %s: %v", file.Name, err)
		}
		schemas.compiled[key] = compiled
	}
	return schemas, nil
}

// Add registers the schema of one more kind, as a plugin driver does for
// its kinds. A kind that already has a schema keeps it.
func (s *Schemas) Add(apiVersion, kind string, schema map[string]interface{}) error {
	key := resources.SchemaKey(apiVersion, kind)
	if _, exists := s.compiled[key]; exists {
		return nil
	}
	compiled, err := helpers.CompileSchema(schema)
	if err != nil {
		return fmt.Errorf("schema for %s %s: %v", apiVersion, kind, err)
	}
	s.compiled[key] = compiled
	return nil
}

// Has reports whether a schema exists for the kind.
func (s *Schemas) Has(apiVersion, kind string) bool {
	_, found := s.compiled[resources.SchemaKey(apiVersion, kind)]
	return found
}

// Validate checks a document against the schema of its kind and returns one
// line per problem.
func (s *Schemas) Validate(apiVersion, kind string, document interface{}) []string {
	schema, found := s.compiled[resources.SchemaKey(apiVersion, kind)]
	if !found {
		return []string{fmt.Sprintf("no schema is registered for apiVersion %q kind %q", apiVersion, kind)}
	}
	return helpers.Validate(schema, document)
}
