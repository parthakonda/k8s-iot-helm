package engine

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"sigs.k8s.io/yaml"

	"iot_engine/helpers"
	"iot_engine/loaders"
	"iot_engine/pistons"
	"iot_engine/resolvers"
	"iot_engine/resources"
)

var jobLog = helpers.Logger("JOB")

// Job runs workloads without an HTTP request: on a schedule, or whenever a
// subscription delivers a message. Its pipeline is a chain of workloads;
// each one receives what the one before it produced.
//
//	apiVersion: iot.phz/v1
//	kind: Job
//	metadata:
//	  name: counter-to-broker
//	spec:
//	  trigger:
//	    every: 30s                 # or  cron: "*/5 * * * *"
//	                               # or  subscribe: {selector: {matchLabels: {...}}}
//	  pipeline:
//	    - selector: {matchLabels: {app: lasair, action: sample-data}}
//	    - selector: {matchLabels: {app: broker, action: publish-sample}}
//
// A step sees the previous step's result as .Data.device and .Data.output.
// With a subscribe trigger, the first step sees the message as .Data.output.
// When the first step of a scheduled job matches several devices and names
// none, the job runs once per device.
type Job struct {
	Name     string
	File     string
	Every    time.Duration
	Cron     string
	Source   *JobStep // the subscription, for a subscribe trigger
	Pipeline []*JobStep
	Timeout  time.Duration

	schedule cron.Schedule
	engine   *Engine

	statusLock sync.Mutex
	status     JobStatus
}

// JobStep is one workload in a job.
type JobStep struct {
	Workload *resolvers.Workload
	Device   string                 // optional device name
	Params   map[string]interface{} // fixed inputs
	Data     map[string]interface{}
}

// JobStatus is what a job has done so far.
type JobStatus struct {
	Trigger     string    `json:"trigger"`
	Runs        int64     `json:"runs"`
	Failures    int64     `json:"failures"`
	Dropped     int64     `json:"dropped"` // messages dropped because the pipeline was too slow
	LastRun     time.Time `json:"lastRun,omitempty"`
	LastSuccess time.Time `json:"lastSuccess,omitempty"`
	LastError   string    `json:"lastError,omitempty"`
}

// Status returns a snapshot of the job's status.
func (j *Job) Status() JobStatus {
	j.statusLock.Lock()
	defer j.statusLock.Unlock()
	status := j.status
	status.Trigger = j.describeTrigger()
	return status
}

func (j *Job) describeTrigger() string {
	switch {
	case j.Source != nil:
		return "subscribe " + j.Source.Workload.Metadata.Name
	case j.Cron != "":
		return "cron " + j.Cron
	}
	return "every " + j.Every.String()
}

type jobSpec struct {
	Trigger struct {
		Every     string   `json:"every"`
		Cron      string   `json:"cron"`
		Subscribe *stepRef `json:"subscribe"`
	} `json:"trigger"`
	Pipeline []stepRef `json:"pipeline"`
	Timeout  string    `json:"timeout"`
}

type stepRef struct {
	Selector resources.Selector     `json:"selector"`
	Device   string                 `json:"device"`
	Params   map[string]interface{} `json:"params"`
	Data     map[string]interface{} `json:"data"`
}

func loadJobs(fsys fs.FS, engine *Engine) ([]*Job, error) {
	manifests, err := loaders.LoadManifests(fsys, "Job", engine.Schemas, map[string]interface{}{
		"Values":    engine.Values,
		"ConfigMap": generic(engine.ConfigMaps),
		"Secret":    generic(engine.Secrets),
	})
	if err != nil {
		return nil, fmt.Errorf("job %v", err)
	}
	var jobs []*Job
	for _, manifest := range manifests {
		job, err := engine.newJob(manifest)
		if err != nil {
			return nil, fmt.Errorf("job %s: %v", manifest.Where, err)
		}
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func (e *Engine) newJob(manifest loaders.Manifest) (*Job, error) {
	encoded, err := yaml.Marshal(manifest.Spec)
	if err != nil {
		return nil, err
	}
	var spec jobSpec
	if err := yaml.Unmarshal(encoded, &spec); err != nil {
		return nil, err
	}
	job := &Job{Name: manifest.Metadata.Name, File: manifest.Where, engine: e, Timeout: time.Minute}
	if spec.Timeout != "" {
		if job.Timeout, err = time.ParseDuration(spec.Timeout); err != nil || job.Timeout <= 0 {
			return nil, fmt.Errorf("spec.timeout %q is not a duration such as \"30s\"", spec.Timeout)
		}
	}

	switch {
	case spec.Trigger.Every != "":
		if job.Every, err = time.ParseDuration(spec.Trigger.Every); err != nil || job.Every <= 0 {
			return nil, fmt.Errorf("spec.trigger.every %q is not a duration such as \"30s\"", spec.Trigger.Every)
		}
	case spec.Trigger.Cron != "":
		job.Cron = spec.Trigger.Cron
		if job.schedule, err = cron.ParseStandard(job.Cron); err != nil {
			return nil, fmt.Errorf("spec.trigger.cron %q: %v", job.Cron, err)
		}
	case spec.Trigger.Subscribe != nil:
		if job.Source, err = e.jobStep(*spec.Trigger.Subscribe, "spec.trigger.subscribe"); err != nil {
			return nil, err
		}
		if !job.Source.Workload.Stream {
			return nil, fmt.Errorf("spec.trigger.subscribe selects workload %q, whose kind %s is not a subscription",
				job.Source.Workload.Metadata.Name, job.Source.Workload.Kind)
		}
	}

	for index, ref := range spec.Pipeline {
		where := fmt.Sprintf("spec.pipeline[%d]", index)
		step, err := e.jobStep(ref, where)
		if err != nil {
			return nil, err
		}
		if step.Workload.Stream {
			return nil, fmt.Errorf("%s selects workload %q, a subscription; subscriptions belong in spec.trigger.subscribe", where, step.Workload.Metadata.Name)
		}
		// Only the first step of a scheduled job fans out over devices.
		fansOut := index == 0 && job.Source == nil
		if !fansOut && step.Device == "" && len(e.targets[step.Workload]) > 1 {
			return nil, fmt.Errorf("%s: workload %q can run on %d devices; name one with \"device\"",
				where, step.Workload.Metadata.Name, len(e.targets[step.Workload]))
		}
		job.Pipeline = append(job.Pipeline, step)
	}
	return job, nil
}

// jobStep resolves a step's selector to exactly one workload.
func (e *Engine) jobStep(ref stepRef, where string) (*JobStep, error) {
	if len(ref.Selector.MatchLabels) == 0 {
		return nil, fmt.Errorf("%s.selector.matchLabels is required", where)
	}
	var matches []*resolvers.Workload
	for _, workload := range e.Workloads {
		if ref.Selector.Matches(workload.Metadata.Labels) {
			matches = append(matches, workload)
		}
	}
	if len(matches) != 1 {
		return nil, fmt.Errorf("%s: the labels %s match %d workloads; a step needs exactly one", where, ref.Selector, len(matches))
	}
	step := &JobStep{Workload: matches[0], Device: ref.Device, Params: ref.Params, Data: ref.Data}
	if step.Device != "" {
		if _, err := e.pickDevice(step.Workload, step.Device); err != nil {
			return nil, fmt.Errorf("%s: %v", where, err)
		}
	}
	return step, nil
}

// StartJobs starts every job. They run until Close.
func (e *Engine) StartJobs() {
	if e.stop != nil || len(e.Jobs) == 0 {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	e.stop = stop
	for _, job := range e.Jobs {
		job := job
		if job.Source == nil {
			e.running.Add(1)
			go func() {
				defer e.running.Done()
				job.runOnSchedule(ctx)
			}()
			continue
		}
		devices := e.targets[job.Source.Workload]
		if job.Source.Device != "" {
			device, _ := e.pickDevice(job.Source.Workload, job.Source.Device)
			devices = []*Device{device}
		}
		for _, device := range devices {
			device := device
			e.running.Add(1)
			go func() {
				defer e.running.Done()
				job.listen(ctx, device)
			}()
		}
	}
}

func (j *Job) runOnSchedule(ctx context.Context) {
	for {
		var wait time.Duration
		if j.schedule != nil {
			now := time.Now()
			wait = j.schedule.Next(now).Sub(now)
		} else {
			wait = j.Every
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		first := j.Pipeline[0]
		names := []string{first.Device}
		if first.Device == "" {
			names = names[:0]
			for _, device := range j.engine.targets[first.Workload] {
				names = append(names, device.Name)
			}
			if len(names) == 0 {
				names = []string{""} // a device-less workload
			}
		}
		for _, name := range names {
			j.runPipeline(ctx, name, nil)
		}
	}
}

// listen keeps one subscription alive, reconnecting with a growing pause.
func (j *Job) listen(ctx context.Context, device *Device) {
	// Messages are queued so that a slow pipeline does not stall the
	// subscription; when the queue is full, new messages are dropped.
	queue := make(chan map[string]interface{}, 256)
	var worker sync.WaitGroup
	worker.Add(1)
	go func() {
		defer worker.Done()
		for message := range queue {
			j.runPipeline(ctx, "", map[string]interface{}{"device": device.Name, "output": message})
		}
	}()
	defer worker.Wait()
	defer close(queue)

	pause := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		err := j.engine.subscribe(ctx, j.Source, device, func(message map[string]interface{}) {
			select {
			case queue <- message:
			default:
				j.statusLock.Lock()
				j.status.Dropped++
				j.statusLock.Unlock()
			}
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			device.record(started, err)
			j.fail(fmt.Errorf("subscription on %s: %w", device.Name, err))
		}
		if time.Since(started) > time.Minute {
			pause = time.Second // it worked for a while: start over
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		if pause < 30*time.Second {
			pause *= 2
		}
	}
}

// runPipeline runs the steps in order. firstDevice names the device of the
// first step; seed is what the first step receives as .Data.
func (j *Job) runPipeline(parent context.Context, firstDevice string, seed map[string]interface{}) {
	ctx, cancel := context.WithTimeout(parent, j.Timeout)
	defer cancel()
	j.statusLock.Lock()
	j.status.Runs++
	j.status.LastRun = time.Now()
	j.statusLock.Unlock()

	carried := seed
	for index, step := range j.Pipeline {
		data := map[string]interface{}{}
		for key, value := range step.Data {
			data[key] = value
		}
		for key, value := range carried {
			data[key] = value
		}
		device := step.Device
		if index == 0 && device == "" {
			device = firstDevice
		}
		result, err := j.engine.Execute(ctx, step.Workload, Request{Method: "JOB", Params: step.Params, Data: data, Device: device})
		if err != nil {
			if parent.Err() == nil {
				j.fail(fmt.Errorf("step %d (%s): %w", index+1, step.Workload.Metadata.Name, err))
			}
			return
		}
		carried = map[string]interface{}{"device": result.Device, "output": result.Output}
	}
	j.statusLock.Lock()
	j.status.LastSuccess = time.Now()
	j.status.LastError = ""
	j.statusLock.Unlock()
}

func (j *Job) fail(err error) {
	j.statusLock.Lock()
	j.status.Failures++
	j.status.LastError = err.Error()
	j.statusLock.Unlock()
	details := []interface{}{"job", j.Name, "error", err.Error()}
	var manifestErr *ManifestError
	var inputErr *InputError
	switch {
	case asError(err, &manifestErr):
		details = append(details, "details", strings.Join(manifestErr.Details, "; "))
	case asError(err, &inputErr):
		details = append(details, "details", strings.Join(inputErr.Details, "; "))
	}
	jobLog.Warnw("job failed", details...)
}

// subscribe renders a subscription workload for one device and hands the
// call to the driver. It blocks until the stream ends.
func (e *Engine) subscribe(ctx context.Context, source *JobStep, device *Device, deliver func(map[string]interface{})) error {
	workload := source.Workload
	params, problems := workload.Inputs.Params.Apply("params", source.Params, false)
	data, dataProblems := workload.Inputs.Data.Apply("data", source.Data, false)
	if problems = append(problems, dataProblems...); len(problems) > 0 {
		return &InputError{Message: "invalid input", Details: problems}
	}
	run := &run{engine: e, workload: workload, ctx: ctx, device: device, listen: true, params: params, data: data}
	document, err := run.render()
	if err != nil {
		return err
	}
	if problems := e.Schemas.Validate(workload.APIVersion, workload.Kind, document); len(problems) > 0 {
		return &ManifestError{Message: fmt.Sprintf("workload %q rendered an invalid %s", workload.Metadata.Name, workload.Kind), Details: problems}
	}
	subscriber, canSubscribe := device.conn.(pistons.Subscriber)
	if !canSubscribe {
		return &ManifestError{Message: fmt.Sprintf("the %s driver cannot subscribe", device.Protocol)}
	}
	spec, _ := document["spec"].(map[string]interface{})
	return subscriber.Subscribe(ctx, pistons.Call{Kind: workload.Kind, Spec: spec, Params: params, Data: data}, deliver)
}
