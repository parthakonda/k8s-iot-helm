package loaders

import (
	"fmt"
	"io/fs"
	"text/template"

	"iot_engine/contrib"
	"iot_engine/helpers"
)

// LoadTemplates parses the reusable template blocks ({{ define "..." }})
// under fsys into one library that every workload can include.
//
// "include", "render" and "reject" need the request they run in, so here they are
// only placeholders; the engine swaps in the real ones for each request.
func LoadTemplates(fsys fs.FS, functions template.FuncMap) (*template.Template, error) {
	if functions == nil {
		functions = contrib.FuncMap
	}
	placeholders := template.FuncMap{
		"include": func(string, interface{}) (string, error) {
			return "", fmt.Errorf("include is only available while a workload is rendered")
		},
		"render": func(string, interface{}) (interface{}, error) {
			return nil, fmt.Errorf("render is only available while a workload is rendered")
		},
		"reject": func(string) (string, error) {
			return "", fmt.Errorf("reject is only available while a workload is rendered")
		},
	}
	library := template.New("library").Option("missingkey=error").Funcs(functions).Funcs(placeholders)
	files, err := helpers.ReadFiles(fsys, ".yaml", ".yml", ".tpl")
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		if _, err := library.New(file.Name).Parse(file.Content); err != nil {
			return nil, fmt.Errorf("template library %s: %v", file.Name, err)
		}
	}
	return library, nil
}
