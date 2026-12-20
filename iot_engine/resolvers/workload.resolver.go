package resolvers

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"text/template"

	"sigs.k8s.io/yaml"

	"iot_engine/configs"
	"iot_engine/helpers"
	"iot_engine/pistons"
	"iot_engine/resources"
)

// Workload is one operation a device can perform, written as a manifest:
//
//	apiVersion: modbus.iot.phz/v1          # which protocol
//	kind: ReadInputRegister                # which operation
//	metadata:
//	  name: lasair-serial-number
//	  labels: {app: lasair, action: serial-number}
//	deviceSelector:                        # which devices it runs on
//	  matchLabels: {model: lasair}
//	inputs: ...                            # what the request may carry
//	spec:                                  # rendered per request
//	  start: {{ .Params.address }}
//
// Everything above "spec:" is static and is read once at startup. The spec
// is a Go template that is parsed once and rendered for every request.
type Workload struct {
	File           string
	APIVersion     string
	Kind           string
	Protocol       string // "" for a device-less core Action
	Metadata       resources.Metadata
	DeviceSelector resources.Selector
	Inputs         Inputs
	Template       *template.Template
	// Stream is true for a kind that delivers messages over time. Such a
	// workload is the trigger of a Job; it cannot be an HTTP route.
	Stream bool
}

// IsAction reports whether the workload is a list of steps instead of a
// single driver call.
func (w *Workload) IsAction() bool {
	return strings.EqualFold(w.Kind, configs.ActionKind)
}

type workloadHead struct {
	APIVersion     string             `json:"apiVersion"`
	Kind           string             `json:"kind"`
	Metadata       resources.Metadata `json:"metadata"`
	DeviceSelector resources.Selector `json:"deviceSelector"`
	Inputs         struct {
		Params map[string]map[string]interface{} `json:"params"`
		Data   map[string]map[string]interface{} `json:"data"`
	} `json:"inputs"`
}

var specLine = regexp.MustCompile(`(?m)^spec:`)

// LoadWorkloads reads every workload under fsys. library holds the reusable
// template blocks (spec/protocols) that workloads may include.
func LoadWorkloads(fsys fs.FS, library *template.Template, schemas *Schemas, drivers *pistons.Registry) ([]*Workload, error) {
	files, err := helpers.ReadFiles(fsys, ".yaml", ".yml")
	if err != nil {
		return nil, err
	}
	var workloads []*Workload
	names := map[string]string{}
	for _, file := range files {
		workload, err := parseWorkload(file, library, schemas, drivers)
		if err != nil {
			return nil, fmt.Errorf("workload %s: %v", file.Name, err)
		}
		if other, duplicate := names[workload.Metadata.Name]; duplicate {
			return nil, fmt.Errorf("workload %s: metadata.name %q is already used by %s", file.Name, workload.Metadata.Name, other)
		}
		names[workload.Metadata.Name] = file.Name
		workloads = append(workloads, workload)
	}
	return workloads, nil
}

func parseWorkload(file helpers.File, library *template.Template, schemas *Schemas, drivers *pistons.Registry) (*Workload, error) {
	location := specLine.FindStringIndex(file.Content)
	if location == nil {
		return nil, fmt.Errorf("no top-level \"spec:\" found")
	}
	headText := file.Content[:location[0]]
	if strings.Contains(headText, "{{") {
		return nil, fmt.Errorf("template expressions are only allowed from \"spec:\" down; apiVersion, kind, metadata, deviceSelector and inputs must be static")
	}
	var head workloadHead
	if err := yaml.UnmarshalStrict([]byte(headText), &head); err != nil {
		return nil, fmt.Errorf("%v (allowed above \"spec:\": apiVersion, kind, metadata, deviceSelector, inputs)", err)
	}
	if head.Metadata.Name == "" {
		return nil, fmt.Errorf("metadata.name is required")
	}
	if head.Kind == "" {
		return nil, fmt.Errorf("kind is required")
	}
	protocol, err := resources.ProtocolOf(head.APIVersion)
	if err != nil {
		return nil, err
	}

	workload := &Workload{
		File:           file.Name,
		APIVersion:     head.APIVersion,
		Kind:           head.Kind,
		Protocol:       protocol,
		Metadata:       head.Metadata,
		DeviceSelector: head.DeviceSelector,
	}
	if protocol == "" {
		if !workload.IsAction() {
			return nil, fmt.Errorf("apiVersion %s only has the device-less kind %s; a %s needs a protocol, as in \"modbus.%s\"",
				configs.CoreAPIVersion, configs.ActionKind, head.Kind, configs.CoreAPIVersion)
		}
		if len(head.DeviceSelector.MatchLabels) > 0 {
			return nil, fmt.Errorf("a %s %s talks to no device, so it cannot have a deviceSelector", configs.CoreAPIVersion, configs.ActionKind)
		}
	} else {
		driver, found := drivers.Lookup(protocol)
		if !found {
			return nil, fmt.Errorf("no driver for protocol %q (available: %s)", protocol, strings.Join(drivers.Protocols(), ", "))
		}
		if !workload.IsAction() {
			workload.Stream = pistons.SupportsStream(driver, head.Kind)
			if !workload.Stream && !pistons.Supports(driver, head.Kind) {
				return nil, fmt.Errorf("protocol %q has no kind %q (available: %s, %s)",
					protocol, head.Kind, strings.Join(pistons.AllKinds(driver), ", "), configs.ActionKind)
			}
			if !schemas.Has(head.APIVersion, head.Kind) {
				return nil, fmt.Errorf("no schema is registered for apiVersion %q kind %q", head.APIVersion, head.Kind)
			}
		}
	}

	if workload.Inputs.Params, err = NewInputSet("inputs.params", head.Inputs.Params); err != nil {
		return nil, err
	}
	if workload.Inputs.Data, err = NewInputSet("inputs.data", head.Inputs.Data); err != nil {
		return nil, err
	}

	// Parse once; each request renders a clone.
	scoped, err := library.Clone()
	if err != nil {
		return nil, err
	}
	if workload.Template, err = scoped.New(file.Name).Parse(file.Content); err != nil {
		return nil, err
	}
	return workload, nil
}
