package resolvers

import (
	"fmt"
	"io/fs"
	"regexp"
	"sort"
	"strings"

	"github.com/xeipuuv/gojsonschema"
	"sigs.k8s.io/yaml"

	"iot_engine/helpers"
	"iot_engine/resources"
)

// Service is one HTTP route and the workload it exposes. Services are
// written as an OpenAPI document; each operation points at its workload with
// a label selector, the way a Kubernetes Service points at Pods:
//
//	"spec": {"selector": {"matchLabels": {"app": "lasair", "action": "sample-data"}}}
type Service struct {
	File       string
	Method     string // upper case
	Path       string // as in the OpenAPI document: /devices/{device}/info
	RoutePath  string // the same path in router syntax: /devices/:device/info
	Selector   resources.Selector
	Workload   *Workload
	BodySchema *gojsonschema.Schema // from the operation's requestBody, may be nil
}

var (
	httpMethods   = []string{"get", "post", "put", "patch", "delete"}
	pathParameter = regexp.MustCompile(`\{([^{}/]+)\}`)
)

// LoadServices reads every OpenAPI document under fsys and binds each
// operation to exactly one workload.
func LoadServices(fsys fs.FS, workloads []*Workload) ([]*Service, error) {
	files, err := helpers.ReadFiles(fsys, ".json", ".yaml", ".yml")
	if err != nil {
		return nil, err
	}
	var services []*Service
	routes := map[string]string{}
	for _, file := range files {
		var document map[string]interface{}
		if err := yaml.Unmarshal([]byte(file.Content), &document); err != nil {
			return nil, fmt.Errorf("services %s: %v", file.Name, err)
		}
		paths, _ := document["paths"].(map[string]interface{})
		for path, item := range paths {
			operations, _ := item.(map[string]interface{})
			for _, method := range httpMethods {
				operation, found := operations[method].(map[string]interface{})
				if !found {
					continue
				}
				where := fmt.Sprintf("services %s: %s %s", file.Name, strings.ToUpper(method), path)
				service, err := parseService(document, operation, workloads)
				if err != nil {
					return nil, fmt.Errorf("%s: %v", where, err)
				}
				service.File = file.Name
				service.Method = strings.ToUpper(method)
				service.Path = path
				service.RoutePath = pathParameter.ReplaceAllString(path, ":$1")
				route := service.Method + " " + service.RoutePath
				if other, duplicate := routes[route]; duplicate {
					return nil, fmt.Errorf("%s: this route is already defined in %s", where, other)
				}
				routes[route] = file.Name
				services = append(services, service)
			}
		}
	}
	sort.Slice(services, func(i, j int) bool {
		if services[i].Path != services[j].Path {
			return services[i].Path < services[j].Path
		}
		return services[i].Method < services[j].Method
	})
	return services, nil
}

func parseService(document, operation map[string]interface{}, workloads []*Workload) (*Service, error) {
	spec, _ := operation["spec"].(map[string]interface{})
	if _, legacy := spec["matchLabel"]; legacy {
		return nil, fmt.Errorf("spec.matchLabel (a file path) is no longer supported; use spec.selector.matchLabels with the workload's labels")
	}
	selectorBlock, _ := spec["selector"].(map[string]interface{})
	labels, _ := selectorBlock["matchLabels"].(map[string]interface{})
	if len(labels) == 0 {
		return nil, fmt.Errorf("spec.selector.matchLabels is required and must name at least one label")
	}
	service := &Service{Selector: resources.Selector{MatchLabels: map[string]string{}}}
	for key, value := range labels {
		text, isString := value.(string)
		if !isString {
			return nil, fmt.Errorf("spec.selector.matchLabels.%s must be a string", key)
		}
		service.Selector.MatchLabels[key] = text
	}

	var matches []*Workload
	for _, workload := range workloads {
		if service.Selector.Matches(workload.Metadata.Labels) {
			matches = append(matches, workload)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no workload has the labels %s", service.Selector)
	case 1:
		service.Workload = matches[0]
		if service.Workload.Stream {
			return nil, fmt.Errorf("workload %q is a subscription (kind %s) and cannot be an HTTP route; trigger a Job with it instead",
				service.Workload.Metadata.Name, service.Workload.Kind)
		}
	default:
		names := make([]string, 0, len(matches))
		for _, workload := range matches {
			names = append(names, workload.Metadata.Name)
		}
		return nil, fmt.Errorf("the labels %s match %d workloads (%s); a route needs exactly one", service.Selector, len(matches), strings.Join(names, ", "))
	}

	schema, err := bodySchema(document, operation)
	if err != nil {
		return nil, err
	}
	service.BodySchema = schema
	return service, nil
}

// bodySchema compiles the JSON schema of the operation's request body, if
// it declares one. "$ref"s into the same document are resolved.
func bodySchema(document, operation map[string]interface{}) (*gojsonschema.Schema, error) {
	body, _ := operation["requestBody"].(map[string]interface{})
	content, _ := body["content"].(map[string]interface{})
	media, _ := content["application/json"].(map[string]interface{})
	schema, found := media["schema"].(map[string]interface{})
	if !found {
		return nil, nil
	}
	compiled, err := helpers.CompileSchema(map[string]interface{}{
		"allOf":      []interface{}{schema},
		"components": document["components"],
	})
	if err != nil {
		return nil, fmt.Errorf("requestBody schema: %v", err)
	}
	return compiled, nil
}

// Match reports whether a request path fits the service's path, and returns
// the values of its {parameters}.
func (s *Service) Match(path string) (map[string]string, bool) {
	want := strings.Split(strings.Trim(s.Path, "/"), "/")
	got := strings.Split(strings.Trim(path, "/"), "/")
	if len(want) != len(got) {
		return nil, false
	}
	params := map[string]string{}
	for index, segment := range want {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			if got[index] == "" {
				return nil, false
			}
			params[segment[1:len(segment)-1]] = got[index]
			continue
		}
		if segment != got[index] {
			return nil, false
		}
	}
	return params, true
}

// Literals counts the fixed segments of the path. When two services match
// a request, the one with more fixed segments wins.
func (s *Service) Literals() int {
	count := 0
	for _, segment := range strings.Split(strings.Trim(s.Path, "/"), "/") {
		if !strings.HasPrefix(segment, "{") {
			count++
		}
	}
	return count
}
