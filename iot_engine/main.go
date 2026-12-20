package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"iot_engine/api"
	"iot_engine/engine"
)

// The system spec (schemas of all kinds and the template library) ships
// inside the binary. The -schema and -bindings flags replace it.
//
//go:embed spec
var systemSpec embed.FS

func main() {
	schemas := flag.String("schema", "", "Folder with the JSON schemas of all kinds (default: built in).")
	bindings := flag.String("bindings", "", "Folder with reusable template blocks (default: built in).")
	services := flag.String("services", "userspec/services", "Folder with the OpenAPI service definitions.")
	workloads := flag.String("workloads", "userspec/workloads", "Folder with the workload manifests.")
	devices := flag.String("devices", "userspec/devices", "Folder with the Device manifests.")
	configMaps := flag.String("configmaps", "userspec/configmap", "Folder with the ConfigMap manifests.")
	secrets := flag.String("secrets", "userspec/secrets", "Folder with the Secret manifests.")
	values := flag.String("values", "userspec/values", "Folder with the values files.")
	validate := flag.Bool("validate", false, "Load and check every manifest, then exit without serving.")
	flag.Parse()

	agent, err := engine.Load(engine.Options{
		Schemas:    folder(*schemas, "spec/schemas"),
		Bindings:   folder(*bindings, "spec/protocols"),
		Services:   os.DirFS(*services),
		Workloads:  os.DirFS(*workloads),
		Devices:    os.DirFS(*devices),
		ConfigMaps: os.DirFS(*configMaps),
		Secrets:    os.DirFS(*secrets),
		Values:     os.DirFS(*values),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	defer agent.Close()

	if *validate {
		fmt.Printf("OK: %d device(s), %d workload(s), %d route(s)\n", len(agent.Devices), len(agent.Workloads), len(agent.Services))
		for _, service := range agent.Services {
			fmt.Printf("  %-6s %-45s -> %s\n", service.Method, service.Path, service.Workload.Metadata.Name)
		}
		return
	}
	if err := api.Start(agent); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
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
