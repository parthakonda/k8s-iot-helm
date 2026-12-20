// Package loaders reads the resources that exist before any request does:
// values, ConfigMaps, Secrets, Devices and the template library. They are
// rendered once, at startup, the way Helm renders a chart at install time.
package loaders

import (
	"bytes"
	"fmt"
	"io/fs"
	"strings"
	"text/template"

	"sigs.k8s.io/yaml"

	"iot_engine/contrib"
	"iot_engine/helpers"
	"iot_engine/resolvers"
	"iot_engine/resources"
)

// Manifest is the common shape of the resources that are rendered once at
// startup: ConfigMap, Secret, Device, Job, Simulator.
type Manifest struct {
	APIVersion string                 `json:"apiVersion"`
	Kind       string                 `json:"kind"`
	Metadata   resources.Metadata     `json:"metadata"`
	Data       map[string]interface{} `json:"data,omitempty"`
	StringData map[string]interface{} `json:"stringData,omitempty"`
	Spec       map[string]interface{} `json:"spec,omitempty"`

	Where string `json:"-"` // file name, for error messages
}

// LoadManifests renders every YAML file under fsys with data, splits it
// into documents, validates each against the schema of its kind and returns
// the ones of the wanted kind. Any other kind is an error, so that a file
// dropped in the wrong folder does not go unnoticed.
func LoadManifests(fsys fs.FS, kind string, schemas *resolvers.Schemas, data map[string]interface{}, functions template.FuncMap) ([]Manifest, error) {
	files, err := helpers.ReadFiles(fsys, ".yaml", ".yml")
	if err != nil {
		return nil, err
	}
	var manifests []Manifest
	names := map[string]string{}
	for _, file := range files {
		rendered, err := render(file, data, functions)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", file.Name, err)
		}
		for _, document := range resources.SplitDocuments(rendered) {
			var raw map[string]interface{}
			if err := yaml.UnmarshalStrict([]byte(document), &raw); err != nil {
				return nil, fmt.Errorf("%s: %v", file.Name, err)
			}
			if raw == nil {
				continue // only comments
			}
			apiVersion, _ := raw["apiVersion"].(string)
			foundKind, _ := raw["kind"].(string)
			if !strings.EqualFold(foundKind, kind) {
				return nil, fmt.Errorf("%s: expected kind %s here, found %q", file.Name, kind, foundKind)
			}
			if problems := schemas.Validate(apiVersion, foundKind, raw); len(problems) > 0 {
				return nil, &helpers.ValidationError{Subject: file.Name, Details: problems}
			}
			var parsed Manifest
			if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
				return nil, fmt.Errorf("%s: %v", file.Name, err)
			}
			parsed.Where = file.Name
			if other, duplicate := names[parsed.Metadata.Name]; duplicate {
				return nil, fmt.Errorf("%s: %s %q is already defined in %s", file.Name, kind, parsed.Metadata.Name, other)
			}
			names[parsed.Metadata.Name] = file.Name
			manifests = append(manifests, parsed)
		}
	}
	return manifests, nil
}

// render executes a manifest as a template. A reference to something that
// does not exist is an error, not an empty string.
func render(file helpers.File, data map[string]interface{}, functions template.FuncMap) (string, error) {
	if functions == nil {
		functions = contrib.FuncMap
	}
	parsed, err := template.New(file.Name).Option("missingkey=error").Funcs(functions).Parse(file.Content)
	if err != nil {
		return "", err
	}
	var buffer bytes.Buffer
	if err := parsed.Execute(&buffer, data); err != nil {
		return "", err
	}
	return buffer.String(), nil
}
