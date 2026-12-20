// Command iot_engine is the IoT agent and its tools.
//
//	iot_engine [serve] [flags]     run the agent
//	iot_engine validate [flags]    check the manifests and exit
//	iot_engine tenant create ...   add a tenant
//	iot_engine store ...           find, install and publish packages
//	iot_engine package build ...   turn a folder into a package
//	iot_engine new ...             start a driver, simulator or device package
//
// Run any of them with -h for its flags.
package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"iot_engine/api"
	"iot_engine/configs"
	"iot_engine/platform"
)

// The system spec (schemas of all kinds and the template library) ships
// inside the binary. The -schema and -bindings flags replace it.
//
//go:embed spec
var systemSpec embed.FS

func main() {
	args := os.Args[1:]
	command := "serve"
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		command, args = args[0], args[1:]
	}
	var err error
	switch command {
	case "serve":
		err = serve(args, false)
	case "validate":
		err = serve(args, true)
	case "tenant":
		err = tenantCommand(args)
	case "store":
		err = storeCommand(args)
	case "package":
		err = packageCommand(args)
	case "new":
		err = newCommand(args)
	case "help":
		fmt.Println("commands: serve (default), validate, tenant, store, package, new. Run one with -h for its flags.")
	default:
		err = fmt.Errorf("unknown command %q (try: serve, validate, tenant, store, package, new)", command)
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// platformFlags are the flags shared by serve and validate.
type platformFlags struct {
	schemas, bindings, plugins, tenants                                         *string
	services, workloads, devices, configMaps, secrets, values, jobs, simulators *string
	simulatorsAnyAddress                                                        *bool
	dir                                                                         *string
	set                                                                         *flag.FlagSet
}

func addPlatformFlags(flags *flag.FlagSet) *platformFlags {
	return &platformFlags{
		set: flags,
		dir: flags.String("dir", "", "Folder holding one tenant's manifests in the usual subfolders (devices, workloads, services, ...). "+
			"A shortcut for giving each folder flag below; any of them given as well wins."),
		schemas:  flags.String("schema", "", "Folder with the JSON schemas of all kinds (default: built in)."),
		bindings: flags.String("bindings", "", "Folder with reusable template blocks (default: built in)."),
		plugins:  flags.String("plugins", "installed/drivers", "Folder with installed driver packages."),
		tenants: flags.String("tenants", "", "Run one tenant per subfolder of this folder, with routes under /t/<tenant>/ and API keys. "+
			"Without it the agent runs a single tenant from the folders below."),
		services:             flags.String("services", "userspec/services", "Folder with the OpenAPI service definitions."),
		workloads:            flags.String("workloads", "userspec/workloads", "Folder with the workload manifests."),
		devices:              flags.String("devices", "userspec/devices", "Folder with the Device manifests."),
		configMaps:           flags.String("configmaps", "userspec/configmap", "Folder with the ConfigMap manifests."),
		secrets:              flags.String("secrets", "userspec/secrets", "Folder with the Secret manifests."),
		values:               flags.String("values", "userspec/values", "Folder with the values files."),
		jobs:                 flags.String("jobs", "userspec/jobs", "Folder with the Job manifests."),
		simulators:           flags.String("simulators", "userspec/simulators", "Folder with the Simulator manifests."),
		simulatorsAnyAddress: flags.Bool("simulators-any-address", false, "Let simulators listen on addresses other than 127.0.0.1."),
	}
}

func (f *platformFlags) options() platform.Options {
	options := platform.Options{
		Schemas:              folder(*f.schemas, "spec/schemas"),
		Bindings:             folder(*f.bindings, "spec/protocols"),
		PluginsDir:           *f.plugins,
		TenantsDir:           *f.tenants,
		SimulatorsAnyAddress: *f.simulatorsAnyAddress,
	}
	if *f.tenants == "" {
		dirs := platform.Dirs{
			Services: *f.services, Workloads: *f.workloads, Devices: *f.devices, ConfigMaps: *f.configMaps,
			Secrets: *f.secrets, Values: *f.values, Jobs: *f.jobs, Simulators: *f.simulators,
		}
		if *f.dir != "" {
			// Start from the usual subfolders of -dir; a folder flag that was
			// given on the command line still wins.
			given := map[string]bool{}
			f.set.Visit(func(used *flag.Flag) { given[used.Name] = true })
			usual := platform.DirsUnder(*f.dir)
			for name, pair := range map[string][2]*string{
				"services": {&dirs.Services, &usual.Services}, "workloads": {&dirs.Workloads, &usual.Workloads},
				"devices": {&dirs.Devices, &usual.Devices}, "configmaps": {&dirs.ConfigMaps, &usual.ConfigMaps},
				"secrets": {&dirs.Secrets, &usual.Secrets}, "values": {&dirs.Values, &usual.Values},
				"jobs": {&dirs.Jobs, &usual.Jobs}, "simulators": {&dirs.Simulators, &usual.Simulators},
			} {
				if !given[name] {
					*pair[0] = *pair[1]
				}
			}
		}
		options.Single = &dirs
	}
	return options
}

func serve(args []string, validateOnly bool) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	shared := addPlatformFlags(flags)
	validate := flags.Bool("validate", false, "Load and check every manifest, then exit without serving.")
	adminToken := flags.String("admin-token", os.Getenv("IOT_ADMIN_TOKEN"), "Token for the operator endpoints under /-/ (default: $IOT_ADMIN_TOKEN, or a new one printed at start).")
	if err := flags.Parse(args); err != nil {
		return err
	}

	agent, err := platform.New(shared.options())
	if err != nil {
		return err
	}
	defer agent.Close()

	if validateOnly || *validate {
		for _, tenant := range agent.Tenants() {
			status := tenant.Status()
			prefix := ""
			if agent.MultiTenant() {
				prefix = "/t/" + tenant.Name
				fmt.Printf("tenant %s\n", tenant.Name)
			}
			fmt.Printf("OK: %d device(s), %d workload(s), %d route(s), %d job(s), %d simulator(s)\n",
				len(status.Devices), len(tenant.Engine().Workloads), len(status.Routes), len(status.Jobs), len(status.Simulators))
			for _, route := range status.Routes {
				fmt.Printf("  %-6s %-45s -> %s\n", route.Method, prefix+route.Path, route.Workload)
			}
		}
		return nil
	}

	if *adminToken == "" {
		generated, err := randomKey()
		if err != nil {
			return err
		}
		*adminToken = generated
		fmt.Fprintf(os.Stderr, "\nAdmin token for this run (set IOT_ADMIN_TOKEN to choose your own):\n\n    %s\n\n", generated)
	}
	settings := configs.Configuration()
	address := fmt.Sprintf("%s:%s", settings.AppHostIP, settings.AppHostPort)
	server := &http.Server{Addr: address, Handler: api.NewRouter(agent, *adminToken), ReadHeaderTimeout: 10 * time.Second}
	agent.Start()
	fmt.Fprintf(os.Stderr, "Listening on http://%s  (dashboard: /-/ui)\n", address)

	// Stop cleanly on Ctrl+C or a termination signal, so that plugins and
	// simulators do not outlive the agent.
	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case err := <-stopped:
		return err
	case <-signals:
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(ctx)
	}
}

// folder returns the folder given on the command line, or the built-in one.
func folder(path, builtIn string) fs.FS {
	if path != "" {
		return os.DirFS(path)
	}
	embedded, err := fs.Sub(systemSpec, builtIn)
	if err != nil {
		panic(err)
	}
	return embedded
}

func randomKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// tenantCommand: "tenant create".
func tenantCommand(args []string) error {
	if len(args) == 0 || args[0] != "create" {
		return fmt.Errorf("usage: tenant create -tenants <folder> [-public] [-display-name <text>] <name>")
	}
	flags := flag.NewFlagSet("tenant create", flag.ContinueOnError)
	tenants := flags.String("tenants", "tenants", "The tenants folder.")
	public := flags.Bool("public", false, "Serve this tenant's routes without an API key.")
	displayName := flags.String("display-name", "", "A name for people to read.")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("give exactly one tenant name")
	}
	name := flags.Arg(0)
	root := filepath.Join(*tenants, name)
	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("%s already exists", root)
	}
	dirs := platform.DirsUnder(root)
	for _, dir := range []string{dirs.Devices, dirs.Workloads, dirs.Services, dirs.ConfigMaps, dirs.Secrets, dirs.Values, dirs.Jobs, dirs.Simulators} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	manifest := fmt.Sprintf("apiVersion: iot.phz/v1\nkind: Tenant\nmetadata:\n  name: %s\nspec:\n", name)
	if *displayName != "" {
		manifest += fmt.Sprintf("  displayName: %q\n", *displayName)
	}
	key := ""
	if *public {
		manifest += "  public: true\n"
	} else {
		var err error
		if key, err = randomKey(); err != nil {
			return err
		}
		digest := sha256.Sum256([]byte(key))
		manifest += fmt.Sprintf("  apiKeys:\n    - name: initial\n      sha256: %s\n", hex.EncodeToString(digest[:]))
	}
	// The tenant file holds only the hash, but keep it private anyway.
	if err := os.WriteFile(filepath.Join(root, platform.TenantFile), []byte(manifest), 0o600); err != nil {
		return err
	}
	fmt.Printf("Created tenant %s in %s\n", name, root)
	if key != "" {
		fmt.Printf("\nAPI key (shown once; only its SHA-256 is stored):\n\n    %s\n\nUse it as:  curl -H \"Authorization: Bearer <key>\" http://<agent>/t/%s/...\n", key, name)
	}
	return nil
}
