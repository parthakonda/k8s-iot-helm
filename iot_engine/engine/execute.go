package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"text/template"
	"time"

	"sigs.k8s.io/yaml"

	"iot_engine/configs"
	"iot_engine/pistons"
	"iot_engine/resolvers"
)

// Request is what a caller supplies.
type Request struct {
	Method string
	Params map[string]interface{} // query string and path parameters
	Data   map[string]interface{} // JSON body
	Device string                 // optional device name
}

// StepResult is the outcome of one step of an Action.
type StepResult struct {
	Name   string      `json:"name,omitempty"`
	Kind   string      `json:"kind"`
	Output interface{} `json:"output"`
}

// Result is what a workload returns.
type Result struct {
	Device string       `json:"device,omitempty"`
	Output interface{}  `json:"output"`
	Steps  []StepResult `json:"steps,omitempty"`
}

// Execute runs one workload for one request.
func (e *Engine) Execute(ctx context.Context, workload *resolvers.Workload, request Request) (*Result, error) {
	params, problems := workload.Inputs.Params.Apply("params", request.Params, true)
	data, dataProblems := workload.Inputs.Data.Apply("data", request.Data, false)
	if problems = append(problems, dataProblems...); len(problems) > 0 {
		return nil, &InputError{Message: "invalid input", Details: problems}
	}

	if workload.Stream {
		return nil, &ManifestError{Message: fmt.Sprintf("workload %q is a subscription (kind %s); it can only trigger a Job", workload.Metadata.Name, workload.Kind)}
	}
	run := &run{engine: e, workload: workload, ctx: ctx, method: request.Method, params: params, data: data}
	result := &Result{}
	if workload.Protocol != "" {
		device, err := e.pickDevice(workload, request.Device)
		if err != nil {
			return nil, err
		}
		// Hold the device for the whole workload: "render" reads from it
		// while the template runs, and the steps of an Action belong together.
		if err := device.acquire(ctx); err != nil {
			return nil, err
		}
		defer device.release()
		run.device = device
		result.Device = device.Name
	}

	document, err := run.render()
	if err != nil {
		return nil, err
	}
	spec, _ := document["spec"].(map[string]interface{})

	if !workload.IsAction() {
		if problems := e.Schemas.Validate(workload.APIVersion, workload.Kind, document); len(problems) > 0 {
			return nil, &ManifestError{Message: fmt.Sprintf("workload %q rendered an invalid %s", workload.Metadata.Name, workload.Kind), Details: problems}
		}
		if result.Output, err = run.call(workload.Kind, spec); err != nil {
			return nil, err
		}
		return result, nil
	}

	// An Action: run the steps in order, then answer with spec.return.
	if problems := e.Schemas.Validate(configs.CoreAPIVersion, configs.ActionKind, map[string]interface{}{
		"apiVersion": configs.CoreAPIVersion, "kind": configs.ActionKind, "spec": spec,
	}); len(problems) > 0 {
		return nil, &ManifestError{Message: fmt.Sprintf("workload %q rendered an invalid %s", workload.Metadata.Name, configs.ActionKind), Details: problems}
	}
	steps, _ := spec["steps"].([]interface{})
	for index, item := range steps {
		step, _ := item.(map[string]interface{})
		name, _ := step["name"].(string)
		kind, _ := step["kind"].(string)
		stepSpec, _ := step["spec"].(map[string]interface{})
		output, err := run.validatedCall(kind, stepSpec)
		if err != nil {
			return nil, fmt.Errorf("step %d (%s): %w", index+1, firstNonEmpty(name, kind), err)
		}
		result.Steps = append(result.Steps, StepResult{Name: name, Kind: kind, Output: output})
	}
	result.Output = spec["return"]
	return result, nil
}

// run is the state of one request.
type run struct {
	engine   *Engine
	workload *resolvers.Workload
	device   *Device // nil for a device-less Action
	listen   bool    // rendering a subscription: the device may not be called
	ctx      context.Context
	method   string
	params   map[string]interface{}
	data     map[string]interface{}
}

// render executes the workload template and parses the result.
func (r *run) render() (map[string]interface{}, error) {
	scoped, err := r.workload.Template.Clone()
	if err != nil {
		return nil, err
	}
	scoped.Funcs(template.FuncMap{
		// include renders a library block to text, as in Helm:
		//   {{ include "WriteCoil" (dict "start" 8 "data" 1) | nindent 6 }}
		"include": func(name string, data interface{}) (string, error) {
			var buffer bytes.Buffer
			if err := scoped.ExecuteTemplate(&buffer, name, data); err != nil {
				return "", err
			}
			return buffer.String(), nil
		},
		// render renders a library block and runs it on the device right
		// away, returning the device's answer:
		//   serial: {{ render "ReadInputRegister" (dict "start" 204 "quantity" 7) | toJson }}
		"render": func(name string, data interface{}) (interface{}, error) {
			var buffer bytes.Buffer
			if err := scoped.ExecuteTemplate(&buffer, name, data); err != nil {
				return nil, err
			}
			var fragment struct {
				Kind string                 `json:"kind"`
				Spec map[string]interface{} `json:"spec"`
			}
			if err := yaml.UnmarshalStrict(buffer.Bytes(), &fragment); err != nil {
				return nil, fmt.Errorf("block %q is not a valid step (it needs kind and spec): %v", name, err)
			}
			return r.validatedCall(fragment.Kind, fragment.Spec)
		},
		// reject refuses a request that each input passed on its own but
		// that makes no sense as a whole; the caller gets a 400:
		//   {{ if not $written }}{{ reject "give at least one setting" }}{{ end }}
		"reject": func(message string) (string, error) {
			return "", &InputError{Message: message}
		},
	})

	device := map[string]interface{}{}
	if r.device != nil {
		device = map[string]interface{}{
			"name": r.device.Name, "labels": r.device.Labels,
			"protocol": r.device.Protocol, "address": r.device.Address,
		}
	}
	var buffer bytes.Buffer
	err = scoped.ExecuteTemplate(&buffer, r.workload.File, map[string]interface{}{
		"Params":    r.params,
		"Data":      r.data,
		"Values":    r.engine.Values,
		"ConfigMap": generic(r.engine.ConfigMaps),
		"Secret":    generic(r.engine.Secrets),
		"Device":    device,
	})
	if err != nil {
		// A failure inside "render" is the device's or the call's, not the
		// template's: pass it on as it is.
		var deviceErr *pistons.DeviceError
		var callErr *pistons.CallError
		var manifestErr *ManifestError
		var inputErr *InputError
		switch {
		case errors.As(err, &inputErr):
			return nil, inputErr
		case errors.As(err, &deviceErr):
			return nil, deviceErr
		case errors.As(err, &callErr):
			return nil, callErr
		case errors.As(err, &manifestErr):
			return nil, manifestErr
		case r.ctx.Err() != nil:
			return nil, r.ctx.Err()
		}
		return nil, &ManifestError{Message: fmt.Sprintf("workload %q failed to render: %v", r.workload.Metadata.Name, err)}
	}

	var document map[string]interface{}
	if err := yaml.UnmarshalStrict(buffer.Bytes(), &document); err != nil {
		return nil, &ManifestError{Message: fmt.Sprintf("workload %q rendered invalid YAML: %v", r.workload.Metadata.Name, err)}
	}
	return document, nil
}

// validatedCall checks a step (kind + spec) against the schema of its kind
// and runs it. Steps and "render" go through here.
func (r *run) validatedCall(kind string, spec map[string]interface{}) (interface{}, error) {
	if r.listen {
		return nil, &ManifestError{Message: fmt.Sprintf("workload %q is a subscription and cannot call the device while it is rendered", r.workload.Metadata.Name)}
	}
	if r.device == nil {
		return nil, &ManifestError{Message: fmt.Sprintf(
			"workload %q talks to no device (apiVersion %s), so it cannot run a %s step; use \"<protocol>.%s\" instead",
			r.workload.Metadata.Name, configs.CoreAPIVersion, firstNonEmpty(kind, "device"), configs.CoreAPIVersion)}
	}
	if strings.EqualFold(kind, configs.ActionKind) {
		return nil, &ManifestError{Message: "an Action cannot be a step of another Action"}
	}
	document := map[string]interface{}{"apiVersion": r.workload.APIVersion, "kind": kind, "spec": spec}
	if problems := r.engine.Schemas.Validate(r.workload.APIVersion, kind, document); len(problems) > 0 {
		return nil, &ManifestError{Message: fmt.Sprintf("workload %q has an invalid %s step", r.workload.Metadata.Name, kind), Details: problems}
	}
	return r.call(kind, spec)
}

// call hands one operation to the device's driver.
func (r *run) call(kind string, spec map[string]interface{}) (interface{}, error) {
	started := time.Now()
	output, err := r.device.conn.Execute(r.ctx, pistons.Call{
		Kind:   kind,
		Spec:   spec,
		Method: r.method,
		Params: r.params,
		Data:   r.data,
	})
	r.device.record(started, err)
	return output, err
}

// generic widens a map of maps to the plain map type that the template
// functions (keys, values, dig, ...) expect.
func generic(named map[string]map[string]interface{}) map[string]interface{} {
	widened := make(map[string]interface{}, len(named))
	for name, value := range named {
		widened[name] = value
	}
	return widened
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
