// Package packages describes what the store distributes: a folder (or a
// .tar.gz of one) with a package.yaml that says what is inside.
package packages

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"sigs.k8s.io/yaml"
)

// Package types.
const (
	// TypeDriver is a program that adds a protocol (see the SDK).
	TypeDriver = "driver"
	// TypeDevice is a set of manifests for one device model: its Device,
	// workloads and routes. No code.
	TypeDevice = "device"
	// TypeSimulator is a set of Simulator manifests, or a program that
	// simulates a device.
	TypeSimulator = "simulator"
	// TypeApp is anything else that runs next to the agent: a dashboard, an
	// edge manager, a monitoring tool.
	TypeApp = "app"
)

// ManifestFile is the file that makes a folder a package.
const ManifestFile = "package.yaml"

// Package is the content of package.yaml:
//
//	apiVersion: iot.phz/v1
//	kind: Package
//	metadata:
//	  name: mqtt-driver
//	spec:
//	  type: driver
//	  version: 1.0.0
//	  description: Publish to and subscribe from MQTT brokers
//	  command: ["./mqtt-driver"]
type Package struct {
	Name string `json:"name"`
	Spec
	// Dir is where the package is unpacked. Not part of package.yaml.
	Dir string `json:"-"`
}

// Spec is the spec block of package.yaml.
type Spec struct {
	Type        string `json:"type"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	License     string `json:"license,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	// Command starts a driver, simulator or app program. A first element
	// beginning with "./" is relative to the package folder.
	Command []string `json:"command,omitempty"`
	// Protocols a driver adds, or a device / simulator package needs.
	Protocols []string `json:"protocols,omitempty"`
	// Requires lists packages that must be installed first, by name.
	Requires []string `json:"requires,omitempty"`
	// Platform is "<os>/<arch>" for a package with a compiled program, and
	// empty for one that runs anywhere.
	Platform string `json:"platform,omitempty"`
}

var (
	validName    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	validVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)
)

// Parse reads and checks the content of a package.yaml.
func Parse(content []byte) (*Package, error) {
	var document struct {
		APIVersion string `json:"apiVersion"`
		Kind       string `json:"kind"`
		Metadata   struct {
			Name string `json:"name"`
		} `json:"metadata"`
		Spec Spec `json:"spec"`
	}
	if err := yaml.UnmarshalStrict(content, &document); err != nil {
		return nil, err
	}
	if document.APIVersion != "iot.phz/v1" || document.Kind != "Package" {
		return nil, fmt.Errorf("expected apiVersion iot.phz/v1 and kind Package")
	}
	pkg := &Package{Name: document.Metadata.Name, Spec: document.Spec}
	if !validName.MatchString(pkg.Name) {
		return nil, fmt.Errorf("metadata.name %q must be lower-case letters, digits and dashes", pkg.Name)
	}
	if !validVersion.MatchString(pkg.Version) {
		return nil, fmt.Errorf("spec.version %q must look like 1.2.3", pkg.Version)
	}
	switch pkg.Type {
	case TypeDriver:
		if len(pkg.Command) == 0 {
			return nil, fmt.Errorf("a driver package needs spec.command")
		}
	case TypeDevice, TypeSimulator, TypeApp:
	default:
		return nil, fmt.Errorf("spec.type %q must be driver, device, simulator or app", pkg.Type)
	}
	return pkg, nil
}

// Read loads the package unpacked in dir.
func Read(dir string) (*Package, error) {
	content, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, err
	}
	pkg, err := Parse(content)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Join(dir, ManifestFile), err)
	}
	pkg.Dir = dir
	return pkg, nil
}

// Program returns the executable and arguments of the package's command,
// with a "./" program resolved against the package folder.
func (p *Package) Program() (string, []string, error) {
	if len(p.Command) == 0 {
		return "", nil, fmt.Errorf("package %s has no command", p.Name)
	}
	program := p.Command[0]
	if strings.HasPrefix(program, "./") || strings.HasPrefix(program, "../") {
		absolute, err := filepath.Abs(filepath.Join(p.Dir, program))
		if err != nil {
			return "", nil, err
		}
		program = absolute
	}
	return program, p.Command[1:], nil
}

// ReadAll loads every package found directly under dir. A dir that does not
// exist holds no packages.
func ReadAll(dir string) ([]*Package, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var found []*Package
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		folder := filepath.Join(dir, entry.Name())
		if _, err := os.Stat(filepath.Join(folder, ManifestFile)); err != nil {
			continue
		}
		pkg, err := Read(folder)
		if err != nil {
			return nil, err
		}
		found = append(found, pkg)
	}
	return found, nil
}
