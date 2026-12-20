// Package platform runs the whole agent: the plugins, and one engine per
// tenant.
//
// A tenant is an isolated set of manifests: its own devices, secrets,
// workloads, routes and jobs. Tenants share the drivers and nothing else.
package platform

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/yaml"

	"iot_engine/contrib"
	"iot_engine/engine"
	"iot_engine/helpers"
	"iot_engine/packages"
	"iot_engine/pistons"
	"iot_engine/resolvers"
	"iot_engine/simulators"
)

var log = helpers.Logger("PLATFORM")

// DefaultTenant is the name of the only tenant in single-tenant mode.
const DefaultTenant = "default"

// TenantFile is the manifest that makes a folder a tenant.
const TenantFile = "tenant.yaml"

// Dirs says where one tenant's manifests are.
type Dirs struct {
	Services, Workloads, Devices, ConfigMaps, Secrets, Values, Jobs, Simulators string
}

// DirsUnder returns the conventional folders below root.
func DirsUnder(root string) Dirs {
	return Dirs{
		Services:   filepath.Join(root, "services"),
		Workloads:  filepath.Join(root, "workloads"),
		Devices:    filepath.Join(root, "devices"),
		ConfigMaps: filepath.Join(root, "configmap"),
		Secrets:    filepath.Join(root, "secrets"),
		Values:     filepath.Join(root, "values"),
		Jobs:       filepath.Join(root, "jobs"),
		Simulators: filepath.Join(root, "simulators"),
	}
}

// Options configures the platform.
type Options struct {
	Schemas  fs.FS // JSON schemas of the built-in kinds
	Bindings fs.FS // reusable template blocks

	// PluginsDir holds installed driver packages. Empty means none.
	PluginsDir string

	// Single runs one tenant, with its routes at the root and no API keys.
	// TenantsDir runs one tenant per subfolder, with routes under
	// /t/<tenant>/ and API keys. Set exactly one.
	Single     *Dirs
	TenantsDir string

	// SimulatorsAnyAddress lets simulators listen beyond this machine.
	SimulatorsAnyAddress bool
}

// Platform is the running agent.
type Platform struct {
	options   Options
	schemas   *resolvers.Schemas
	drivers   *pistons.Registry
	kinds     []engine.KindSchema
	Plugins   []*pistons.Plugin
	StartedAt time.Time

	lock    sync.RWMutex
	tenants map[string]*Tenant
}

// MultiTenant reports whether routes live under /t/<tenant>/.
func (p *Platform) MultiTenant() bool { return p.options.Single == nil }

// New starts the plugins and loads every tenant. Nothing listens for HTTP
// yet, and no job runs until Start.
func New(options Options) (*Platform, error) {
	if (options.Single == nil) == (options.TenantsDir == "") {
		return nil, fmt.Errorf("choose either single-tenant folders or a tenants folder")
	}
	platform := &Platform{options: options, drivers: pistons.NewRegistry(), tenants: map[string]*Tenant{}, StartedAt: time.Now()}
	var err error
	if platform.schemas, err = resolvers.LoadSchemas(options.Schemas); err != nil {
		return nil, err
	}
	if err := platform.startPlugins(); err != nil {
		platform.Close()
		return nil, err
	}

	if options.Single != nil {
		tenant := &Tenant{Name: DefaultTenant, Public: true, Dirs: *options.Single, platform: platform}
		if err := tenant.load(false); err != nil {
			platform.Close()
			return nil, err
		}
		platform.tenants[tenant.Name] = tenant
		return platform, nil
	}

	entries, err := os.ReadDir(options.TenantsDir)
	if err != nil {
		platform.Close()
		return nil, fmt.Errorf("tenants folder: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		root := filepath.Join(options.TenantsDir, entry.Name())
		tenant, err := platform.readTenant(root)
		if err != nil {
			platform.Close()
			return nil, err
		}
		if err := tenant.load(false); err != nil {
			platform.Close()
			return nil, fmt.Errorf("tenant %s: %v", tenant.Name, err)
		}
		platform.tenants[tenant.Name] = tenant
	}
	if len(platform.tenants) == 0 {
		platform.Close()
		return nil, fmt.Errorf("no tenants found in %s (a tenant is a folder with a %s)", options.TenantsDir, TenantFile)
	}
	return platform, nil
}

func (p *Platform) startPlugins() error {
	if p.options.PluginsDir == "" {
		return nil
	}
	installed, err := packages.ReadAll(p.options.PluginsDir)
	if err != nil {
		return fmt.Errorf("plugins: %v", err)
	}
	for _, pkg := range installed {
		if pkg.Type == packages.TypeSimulator && len(pkg.Command) > 0 {
			simulators.RegisterProgram(pkg)
			log.Infow("simulator program registered", "package", pkg.Name, "protocols", pkg.Protocols)
		}
		if pkg.Type != packages.TypeDriver {
			continue
		}
		// A package whose program is not there cannot run: most often a
		// driver's source folder that has not been built. Say so and go on;
		// a tenant that needs its protocol will fail with a clear message.
		if program, _, err := pkg.Program(); err == nil && filepath.IsAbs(program) {
			if _, missing := os.Stat(program); missing != nil {
				if _, isSource := os.Stat(filepath.Join(pkg.Dir, "main.go")); isSource == nil {
					continue // a driver's source folder, not an installed driver
				}
				log.Warnw("skipping a driver package whose program is missing (not built?)", "package", pkg.Name, "program", program)
				continue
			}
		}
		plugin, err := pistons.StartPlugin(pkg)
		if err != nil {
			return err
		}
		p.Plugins = append(p.Plugins, plugin)
		if err := p.drivers.Add(plugin); err != nil {
			return fmt.Errorf("plugin %s: %v", pkg.Name, err)
		}
		for _, kind := range plugin.Description.Kinds {
			apiVersion, schema := plugin.KindSchema(kind)
			p.kinds = append(p.kinds, engine.KindSchema{APIVersion: apiVersion, Kind: kind.Name, Schema: schema})
		}
		log.Infow("plugin started", "plugin", pkg.Name, "version", pkg.Version, "protocol", plugin.Protocol())
	}
	return nil
}

// Start starts the jobs of every tenant.
func (p *Platform) Start() {
	for _, tenant := range p.Tenants() {
		tenant.Engine().StartJobs()
	}
}

// Close stops every tenant and every plugin.
func (p *Platform) Close() {
	for _, tenant := range p.Tenants() {
		tenant.close()
	}
	for _, plugin := range p.Plugins {
		plugin.Stop()
	}
}

// Tenants lists the tenants by name.
func (p *Platform) Tenants() []*Tenant {
	p.lock.RLock()
	defer p.lock.RUnlock()
	tenants := make([]*Tenant, 0, len(p.tenants))
	for _, tenant := range p.tenants {
		tenants = append(tenants, tenant)
	}
	sort.Slice(tenants, func(i, j int) bool { return tenants[i].Name < tenants[j].Name })
	return tenants
}

// Tenant returns a tenant by name.
func (p *Platform) Tenant(name string) *Tenant {
	p.lock.RLock()
	defer p.lock.RUnlock()
	return p.tenants[name]
}

// Tenant is one isolated set of manifests and its running engine.
type Tenant struct {
	Name        string
	DisplayName string
	// Public tenants need no API key.
	Public bool
	Dirs   Dirs

	platform *Platform
	keys     []apiKey
	allowed  []string // protocols; empty means all

	lock        sync.RWMutex
	engine      *engine.Engine
	reloadError string
	loadedAt    time.Time

	countLock sync.Mutex
	requests  map[int]int64 // by HTTP status
}

type apiKey struct {
	name string
	hash [sha256.Size]byte
}

// readTenant reads <root>/tenant.yaml.
func (p *Platform) readTenant(root string) (*Tenant, error) {
	path := filepath.Join(root, TenantFile)
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: every folder under the tenants folder needs a %s", root, TenantFile)
	}
	var raw map[string]interface{}
	if err := yaml.UnmarshalStrict(content, &raw); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if problems := p.schemas.Validate("iot.phz/v1", "Tenant", raw); len(problems) > 0 {
		return nil, &helpers.ValidationError{Subject: path, Details: problems}
	}
	var document struct {
		Metadata struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Spec struct {
			DisplayName string `json:"displayName"`
			Public      bool   `json:"public"`
			APIKeys     []struct {
				Name   string `json:"name"`
				SHA256 string `json:"sha256"`
			} `json:"apiKeys"`
			AllowedProtocols []string `json:"allowedProtocols"`
		} `json:"spec"`
	}
	if err := yaml.Unmarshal(content, &document); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	if document.Metadata.Name != filepath.Base(root) {
		return nil, fmt.Errorf("%s: metadata.name %q must match the folder name %q", path, document.Metadata.Name, filepath.Base(root))
	}
	tenant := &Tenant{
		Name: document.Metadata.Name, DisplayName: document.Spec.DisplayName, Public: document.Spec.Public,
		Dirs: DirsUnder(root), platform: p, allowed: document.Spec.AllowedProtocols,
	}
	for _, key := range document.Spec.APIKeys {
		decoded, err := hex.DecodeString(key.SHA256)
		if err != nil || len(decoded) != sha256.Size {
			return nil, fmt.Errorf("%s: apiKeys %q: sha256 must be 64 hex digits", path, key.Name)
		}
		entry := apiKey{name: key.Name}
		copy(entry.hash[:], decoded)
		tenant.keys = append(tenant.keys, entry)
	}
	if !tenant.Public && len(tenant.keys) == 0 {
		return nil, fmt.Errorf("%s: a tenant needs at least one entry in spec.apiKeys, or spec.public: true", path)
	}
	return tenant, nil
}

// Authorized reports whether key may call the tenant's routes.
func (t *Tenant) Authorized(key string) bool {
	if t.Public {
		return true
	}
	if key == "" {
		return false
	}
	presented := sha256.Sum256([]byte(key))
	authorized := false
	for _, candidate := range t.keys {
		// Compare every key, in constant time, so that timing tells nothing.
		if subtle.ConstantTimeCompare(presented[:], candidate.hash[:]) == 1 {
			authorized = true
		}
	}
	return authorized
}

func (t *Tenant) options(dryRun bool) engine.Options {
	options := engine.Options{
		Schemas:              t.platform.options.Schemas,
		Bindings:             t.platform.options.Bindings,
		Services:             os.DirFS(t.Dirs.Services),
		Workloads:            os.DirFS(t.Dirs.Workloads),
		Devices:              os.DirFS(t.Dirs.Devices),
		ConfigMaps:           os.DirFS(t.Dirs.ConfigMaps),
		Secrets:              os.DirFS(t.Dirs.Secrets),
		Values:               os.DirFS(t.Dirs.Values),
		Jobs:                 os.DirFS(t.Dirs.Jobs),
		Simulators:           os.DirFS(t.Dirs.Simulators),
		Drivers:              t.platform.drivers,
		KindSchemas:          t.platform.kinds,
		SimulatorsAnyAddress: t.platform.options.SimulatorsAnyAddress,
		DryRun:               dryRun,
	}
	if t.platform.MultiTenant() {
		// One tenant must not read the host's environment, where another
		// tenant's settings may live.
		options.Functions = contrib.SandboxFuncMap()
	}
	if len(t.allowed) > 0 {
		options.Drivers = t.platform.drivers.Only(t.allowed)
	}
	return options
}

func (t *Tenant) load(dryRun bool) error {
	loaded, err := engine.Load(t.options(dryRun))
	if err != nil {
		return err
	}
	if dryRun {
		loaded.Close()
		return nil
	}
	t.lock.Lock()
	t.engine, t.loadedAt, t.reloadError = loaded, time.Now(), ""
	t.lock.Unlock()
	return nil
}

// Reload reads the tenant's manifests again. The new manifests are checked
// first; if they are not valid, the tenant keeps running as it was.
func (t *Tenant) Reload() error {
	if err := t.load(true); err != nil {
		t.lock.Lock()
		t.reloadError = err.Error()
		t.lock.Unlock()
		return err
	}
	// Stop the old engine before starting the new one: both would want the
	// same simulator ports and serial lines. Requests wait meanwhile.
	t.lock.Lock()
	old := t.engine
	t.engine = nil
	if old != nil {
		old.Close()
	}
	loaded, err := engine.Load(t.options(false))
	if err != nil {
		t.reloadError = err.Error()
		t.lock.Unlock()
		return err
	}
	t.engine, t.loadedAt, t.reloadError = loaded, time.Now(), ""
	t.lock.Unlock()
	loaded.StartJobs()
	log.Infow("tenant reloaded", "tenant", t.Name)
	return nil
}

// Engine returns the tenant's running engine, or nil while a reload has
// left it without one.
func (t *Tenant) Engine() *engine.Engine {
	t.lock.RLock()
	defer t.lock.RUnlock()
	return t.engine
}

// Use runs fn with the tenant's engine and keeps a reload from replacing
// it meanwhile. It returns false when the tenant has no engine.
func (t *Tenant) Use(fn func(agent *engine.Engine)) bool {
	t.lock.RLock()
	defer t.lock.RUnlock()
	if t.engine == nil {
		return false
	}
	fn(t.engine)
	return true
}

// Route finds the service for a request.
func (t *Tenant) Route(agent *engine.Engine, method, path string) (*resolvers.Service, map[string]string) {
	var best *resolvers.Service
	var bestParams map[string]string
	for _, service := range agent.Services {
		if service.Method != method {
			continue
		}
		params, matches := service.Match(path)
		if matches && (best == nil || service.Literals() > best.Literals()) {
			best, bestParams = service, params
		}
	}
	return best, bestParams
}

// Count notes one answered request.
func (t *Tenant) Count(status int) {
	t.countLock.Lock()
	defer t.countLock.Unlock()
	if t.requests == nil {
		t.requests = map[int]int64{}
	}
	t.requests[status]++
}

func (t *Tenant) close() {
	t.lock.Lock()
	defer t.lock.Unlock()
	if t.engine != nil {
		t.engine.Close()
		t.engine = nil
	}
}
