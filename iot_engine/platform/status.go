package platform

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"iot_engine/engine"
)

// Status is a snapshot of everything the agent runs. It is what the
// dashboard and the monitoring endpoints show.
type Status struct {
	StartedAt     time.Time      `json:"startedAt"`
	UptimeSeconds int64          `json:"uptimeSeconds"`
	MultiTenant   bool           `json:"multiTenant"`
	Protocols     []string       `json:"protocols"`
	Plugins       []PluginStatus `json:"plugins"`
	Tenants       []TenantStatus `json:"tenants"`
}

type PluginStatus struct {
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Protocol string   `json:"protocol"`
	Kinds    []string `json:"kinds"`
	Running  bool     `json:"running"`
}

type TenantStatus struct {
	Name        string                   `json:"name"`
	DisplayName string                   `json:"displayName,omitempty"`
	Public      bool                     `json:"public"`
	Healthy     bool                     `json:"healthy"`
	ReloadError string                   `json:"reloadError,omitempty"`
	LoadedAt    time.Time                `json:"loadedAt"`
	Routes      []RouteStatus            `json:"routes"`
	Requests    map[string]int64         `json:"requests"` // by HTTP status
	Devices     []DeviceStatus           `json:"devices"`
	Jobs        []JobStatus              `json:"jobs"`
	Simulators  []engine.SimulatorStatus `json:"simulators"`
}

type RouteStatus struct {
	Method   string `json:"method"`
	Path     string `json:"path"`
	Workload string `json:"workload"`
}

type DeviceStatus struct {
	Name     string            `json:"name"`
	Protocol string            `json:"protocol"`
	Address  string            `json:"address"`
	Labels   map[string]string `json:"labels,omitempty"`
	engine.DeviceStatus
}

type JobStatus struct {
	Name string `json:"name"`
	engine.JobStatus
}

// Status returns a snapshot of the whole platform.
func (p *Platform) Status() Status {
	status := Status{
		StartedAt: p.StartedAt, UptimeSeconds: int64(time.Since(p.StartedAt).Seconds()),
		MultiTenant: p.MultiTenant(), Protocols: p.drivers.Protocols(),
		Plugins: []PluginStatus{}, Tenants: []TenantStatus{},
	}
	for _, plugin := range p.Plugins {
		status.Plugins = append(status.Plugins, PluginStatus{
			Name: plugin.Package.Name, Version: plugin.Package.Version, Protocol: plugin.Protocol(),
			Kinds: append(plugin.Kinds(), plugin.StreamKinds()...), Running: plugin.Running(),
		})
	}
	for _, tenant := range p.Tenants() {
		status.Tenants = append(status.Tenants, tenant.Status())
	}
	return status
}

// Status returns a snapshot of one tenant.
func (t *Tenant) Status() TenantStatus {
	status := TenantStatus{
		Name: t.Name, DisplayName: t.DisplayName, Public: t.Public, Requests: map[string]int64{},
		Routes: []RouteStatus{}, Devices: []DeviceStatus{}, Jobs: []JobStatus{}, Simulators: []engine.SimulatorStatus{},
	}
	t.countLock.Lock()
	for code, count := range t.requests {
		status.Requests[fmt.Sprintf("%d", code)] = count
	}
	t.countLock.Unlock()

	t.lock.RLock()
	defer t.lock.RUnlock()
	status.ReloadError, status.LoadedAt = t.reloadError, t.loadedAt
	if t.engine == nil {
		return status
	}
	status.Healthy = true
	for _, service := range t.engine.Services {
		status.Routes = append(status.Routes, RouteStatus{Method: service.Method, Path: service.Path, Workload: service.Workload.Metadata.Name})
	}
	for _, device := range t.engine.Devices {
		status.Devices = append(status.Devices, DeviceStatus{
			Name: device.Name, Protocol: device.Protocol, Address: device.Address, Labels: device.Labels, DeviceStatus: device.Status(),
		})
	}
	for _, job := range t.engine.Jobs {
		status.Jobs = append(status.Jobs, JobStatus{Name: job.Name, JobStatus: job.Status()})
	}
	for _, simulator := range t.engine.Simulators {
		status.Simulators = append(status.Simulators, simulator.Status())
	}
	return status
}

// Metrics renders the status in the Prometheus text format.
func (p *Platform) Metrics() string {
	status := p.Status()
	var out strings.Builder
	metric := func(name, kind, help string) {
		fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
	}
	label := func(pairs ...string) string {
		parts := make([]string, 0, len(pairs)/2)
		for i := 0; i+1 < len(pairs); i += 2 {
			escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(pairs[i+1])
			parts = append(parts, fmt.Sprintf(`%s="%s"`, pairs[i], escaped))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	flag := func(on bool) int {
		if on {
			return 1
		}
		return 0
	}

	metric("iot_uptime_seconds", "gauge", "Seconds since the agent started.")
	fmt.Fprintf(&out, "iot_uptime_seconds %d\n", status.UptimeSeconds)

	metric("iot_plugin_up", "gauge", "1 when the plugin's program is running.")
	for _, plugin := range status.Plugins {
		fmt.Fprintf(&out, "iot_plugin_up%s %d\n", label("plugin", plugin.Name, "protocol", plugin.Protocol), flag(plugin.Running))
	}

	metric("iot_tenant_healthy", "gauge", "1 when the tenant's manifests are loaded.")
	for _, tenant := range status.Tenants {
		fmt.Fprintf(&out, "iot_tenant_healthy%s %d\n", label("tenant", tenant.Name), flag(tenant.Healthy))
	}

	metric("iot_http_requests_total", "counter", "Requests answered, by tenant and HTTP status.")
	for _, tenant := range status.Tenants {
		codes := make([]string, 0, len(tenant.Requests))
		for code := range tenant.Requests {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		for _, code := range codes {
			fmt.Fprintf(&out, "iot_http_requests_total%s %d\n", label("tenant", tenant.Name, "status", code), tenant.Requests[code])
		}
	}

	metric("iot_device_up", "gauge", "1 when the latest call to the device worked, 0 when it failed. Absent before the first call.")
	for _, tenant := range status.Tenants {
		for _, device := range tenant.Devices {
			if device.State != "unknown" {
				fmt.Fprintf(&out, "iot_device_up%s %d\n", label("tenant", tenant.Name, "device", device.Name, "protocol", device.Protocol), flag(device.State == "up"))
			}
		}
	}
	metric("iot_device_calls_total", "counter", "Calls made to the device.")
	for _, tenant := range status.Tenants {
		for _, device := range tenant.Devices {
			fmt.Fprintf(&out, "iot_device_calls_total%s %d\n", label("tenant", tenant.Name, "device", device.Name, "protocol", device.Protocol), device.Calls)
		}
	}
	metric("iot_device_errors_total", "counter", "Calls that failed because of the device.")
	for _, tenant := range status.Tenants {
		for _, device := range tenant.Devices {
			fmt.Fprintf(&out, "iot_device_errors_total%s %d\n", label("tenant", tenant.Name, "device", device.Name, "protocol", device.Protocol), device.Errors)
		}
	}
	metric("iot_device_last_latency_seconds", "gauge", "How long the latest call to the device took.")
	for _, tenant := range status.Tenants {
		for _, device := range tenant.Devices {
			fmt.Fprintf(&out, "iot_device_last_latency_seconds%s %g\n", label("tenant", tenant.Name, "device", device.Name, "protocol", device.Protocol), device.LastLatency)
		}
	}

	metric("iot_job_runs_total", "counter", "Times the job ran.")
	for _, tenant := range status.Tenants {
		for _, job := range tenant.Jobs {
			fmt.Fprintf(&out, "iot_job_runs_total%s %d\n", label("tenant", tenant.Name, "job", job.Name), job.Runs)
		}
	}
	metric("iot_job_failures_total", "counter", "Times the job failed.")
	for _, tenant := range status.Tenants {
		for _, job := range tenant.Jobs {
			fmt.Fprintf(&out, "iot_job_failures_total%s %d\n", label("tenant", tenant.Name, "job", job.Name), job.Failures)
		}
	}
	metric("iot_job_dropped_total", "counter", "Subscription messages dropped because the job's pipeline was too slow.")
	for _, tenant := range status.Tenants {
		for _, job := range tenant.Jobs {
			fmt.Fprintf(&out, "iot_job_dropped_total%s %d\n", label("tenant", tenant.Name, "job", job.Name), job.Dropped)
		}
	}

	metric("iot_simulator_running", "gauge", "1 when the simulator is switched on.")
	for _, tenant := range status.Tenants {
		for _, simulator := range tenant.Simulators {
			fmt.Fprintf(&out, "iot_simulator_running%s %d\n", label("tenant", tenant.Name, "simulator", simulator.Name, "protocol", simulator.Protocol), flag(simulator.Running))
		}
	}
	return out.String()
}
