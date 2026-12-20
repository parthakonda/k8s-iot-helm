package main

import (
	_ "embed"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed templates/driver.go.txt
var goDriverTemplate string

//go:embed templates/simulator.go.txt
var goSimulatorTemplate string

//go:embed templates/driver.py.txt
var pythonDriverTemplate string

//go:embed templates/iotsdk.py
var pythonSDK string

const sdkModule = "github.com/parthakonda/k8s-iot-helm/sdk/go"

var scaffoldName = regexp.MustCompile(`^[a-z][a-z0-9]{1,30}$`)

// newCommand: "new driver|simulator|device <name>" writes a working
// starting point for an extension.
func newCommand(args []string) error {
	usage := fmt.Errorf("usage: new driver|simulator|device [-dir <folder>] [-lang go|python] [-sdk <path to sdk/go>] <name>")
	if len(args) == 0 {
		return usage
	}
	flags := flag.NewFlagSet("new "+args[0], flag.ContinueOnError)
	dir := flags.String("dir", ".", "Folder to create the new folder in.")
	language := flags.String("lang", "go", "Language for a driver: go or python.")
	sdk := flags.String("sdk", "", "Path to a local copy of the Go SDK (sdk/go). Without it the SDK is fetched from "+sdkModule+".")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return usage
	}
	name := flags.Arg(0)
	if !scaffoldName.MatchString(name) {
		return fmt.Errorf("the name %q must be lower-case letters and digits, starting with a letter (it becomes the protocol in apiVersion)", name)
	}

	files := map[string]string{}
	var folder, next string
	fill := func(template string) string { return strings.ReplaceAll(template, "NAME", name) }
	goModule := func(module string) (string, error) {
		content := fmt.Sprintf("module %s\n\ngo 1.21\n\nrequire %s v0.0.0\n", module, sdkModule)
		if *sdk != "" {
			absolute, err := filepath.Abs(*sdk)
			if err != nil {
				return "", err
			}
			if _, err := os.Stat(filepath.Join(absolute, "go.mod")); err != nil {
				return "", fmt.Errorf("-sdk %s is not the Go SDK folder (no go.mod there)", *sdk)
			}
			content += fmt.Sprintf("\nreplace %s => %s\n", sdkModule, absolute)
		}
		return content, nil
	}
	fetchSDK := ""
	if *sdk == "" {
		fetchSDK = "go get " + sdkModule + "@main\n  "
	}

	switch args[0] {
	case "driver":
		folder = name + "-driver"
		manifest := fmt.Sprintf("apiVersion: iot.phz/v1\nkind: Package\nmetadata:\n  name: %s\nspec:\n  type: driver\n  version: 0.1.0\n  description: Driver for the %s protocol\n  protocols: [%s]\n", folder, name, name)
		switch *language {
		case "go":
			module, err := goModule(folder)
			if err != nil {
				return err
			}
			files["main.go"], files["go.mod"] = fill(goDriverTemplate), module
			files["package.yaml"] = manifest + fmt.Sprintf("  command: [\"./%s\"]\n  # platform: linux/amd64   # set this when you publish a compiled program\n", folder)
			next = fmt.Sprintf("  cd %s\n  %sgo build -o %s .\n", filepath.Join(*dir, folder), fetchSDK, folder)
		case "python":
			files["driver.py"], files["iotsdk.py"] = fill(pythonDriverTemplate), pythonSDK
			files["package.yaml"] = manifest + "  command: [\"python3\", \"driver.py\"]\n"
			next = ""
		default:
			return fmt.Errorf("-lang must be go or python")
		}
		next += fmt.Sprintf("  iot_engine package build %s        # makes store/packages/%s-0.1.0.tar.gz\n", filepath.Join(*dir, folder), folder)
		next += fmt.Sprintf("\nor, to try it straight away, copy the folder into the agent's drivers folder (installed/drivers) and add a Device with protocol: %s\n", name)

	case "simulator":
		folder = name + "-simulator"
		module, err := goModule(folder)
		if err != nil {
			return err
		}
		files["main.go"], files["go.mod"] = fill(goSimulatorTemplate), module
		files["package.yaml"] = fmt.Sprintf("apiVersion: iot.phz/v1\nkind: Package\nmetadata:\n  name: %s\nspec:\n  type: simulator\n  version: 0.1.0\n  description: Simulator for %s devices\n  protocols: [%s]\n  command: [\"./%s\"]\n", folder, name, name, folder)
		next = fmt.Sprintf("  cd %s\n  %sgo build -o %s .\n\nthen copy the folder into the agent's drivers folder (installed/drivers) and add a Simulator with protocol: %s\n", filepath.Join(*dir, folder), fetchSDK, folder, name)

	case "device":
		// A device package is manifests only: it works on top of drivers
		// that already exist. As generated it describes a text device and
		// brings a simulator of it, so it runs as soon as it is installed.
		folder = name
		files["package.yaml"] = fmt.Sprintf("apiVersion: iot.phz/v1\nkind: Package\nmetadata:\n  name: %s\nspec:\n  type: device\n  version: 0.1.0\n  description: Manifests for the %s device\n  protocols: [telnet]\n", name, name)
		files["simulators/"+name+".yaml"] = fmt.Sprintf("# A stand-in for the real device. Remove it, and change the Device's\n# address, when you have the hardware.\napiVersion: iot.phz/v1\nkind: Simulator\nmetadata:\n  name: %s-sim\nspec:\n  protocol: telnet\n  config:\n    replies:\n      \"ID?\": \"%s v1.0\"\n      \"READ?\": \"23.5 C\"\n    default: \"ERR\"\n", name, name)
		files["devices/"+name+".yaml"] = fmt.Sprintf("apiVersion: iot.phz/v1\nkind: Device\nmetadata:\n  name: %s-01\n  labels:\n    model: %s\nspec:\n  protocol: telnet\n  address: {{ (index .Simulator \"%s-sim\").address | quote }}\n  options:\n    timeout: 5s\n", name, name, name)
		for action, command := range map[string]string{"identify": "ID?", "read": "READ?"} {
			files["workloads/"+action+".yaml"] = fmt.Sprintf("apiVersion: telnet.iot.phz/v1\nkind: Read\nmetadata:\n  name: %s-%s\n  labels:\n    package: %s\n    action: %s\ndeviceSelector:\n  matchLabels:\n    model: %s\nspec:\n  command:\n    value: %q\n", name, action, name, action, name, command)
		}
		files["services/"+name+".json"] = fmt.Sprintf("{\n  \"openapi\": \"3.0.0\",\n  \"info\": {\"title\": \"%s\", \"version\": \"0.1.0\"},\n  \"paths\": {\n    \"/%s/identify\": {\"get\": {\"spec\": {\"selector\": {\"matchLabels\": {\"package\": \"%s\", \"action\": \"identify\"}}}}},\n    \"/%s/read\": {\"get\": {\"spec\": {\"selector\": {\"matchLabels\": {\"package\": \"%s\", \"action\": \"read\"}}}}}\n  }\n}\n", name, name, name, name, name)
		next = fmt.Sprintf("  iot_engine package build %s        # makes store/packages/%s-0.1.0.tar.gz\n", filepath.Join(*dir, folder), name)

	default:
		return usage
	}

	root := filepath.Join(*dir, folder)
	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("%s already exists", root)
	}
	for file, content := range files {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("Created %s\n\nNext:\n%s", root, next)
	return nil
}
