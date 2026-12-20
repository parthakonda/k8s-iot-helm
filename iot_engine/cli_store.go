package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"iot_engine/packages"
	"iot_engine/store"
)

func defaultStore() string {
	if address := os.Getenv("IOT_STORE"); address != "" {
		return address
	}
	return "http://localhost:8791"
}

const storeUsage = `usage: store <command> [flags]

  search [term]        list what a store offers
  install <name>       download, verify and install a package (name or name@version)
  uninstall <name>     remove an installed package
  list                 show what is installed
  serve                host a store folder, with a web page
  index                rebuild index.json of a store folder
  publish <archive>    upload a package to a store
  keygen               make a key pair for signing a store's index`

func storeCommand(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s", storeUsage)
	}
	flags := flag.NewFlagSet("store "+args[0], flag.ContinueOnError)
	address := flags.String("store", defaultStore(), "Address of the store (default: $IOT_STORE).")
	publicKey := flags.String("key", os.Getenv("IOT_STORE_KEY"), "The store's public key. With it, the index must be signed by that key (default: $IOT_STORE_KEY).")
	plugins := flags.String("plugins", "installed/drivers", "Folder for driver packages.")
	apps := flags.String("apps", "installed/apps", "Folder for app packages.")
	into := flags.String("into", "userspec", "Manifest folder that receives device and simulator packages: userspec, or a tenant's folder.")
	kind := flags.String("type", "", "Only this type: driver, device, simulator or app.")
	dir := flags.String("dir", "store", "The store folder (serve, index).")
	listen := flags.String("listen", "127.0.0.1:8791", "Address to serve the store on.")
	signingKey := flags.String("signing-key", "", "File with the private key that signs the index (serve, index).")
	token := flags.String("token", os.Getenv("IOT_STORE_TOKEN"), "Publish token (default: $IOT_STORE_TOKEN).")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	target := store.Target{Plugins: *plugins, Apps: *apps, Tenant: *into}
	client := &store.Client{URL: *address}
	if *publicKey != "" {
		key, err := store.ParsePublicKey(*publicKey)
		if err != nil {
			return err
		}
		client.PublicKey = key
	}
	loadSigningKey := func() ([]byte, error) {
		if *signingKey == "" {
			return nil, nil
		}
		content, err := os.ReadFile(*signingKey)
		if err != nil {
			return nil, err
		}
		return store.ParsePrivateKey(string(content))
	}

	switch args[0] {
	case "search":
		index, err := client.Index()
		if err != nil {
			return err
		}
		found := store.Search(index, flags.Arg(0), *kind)
		if len(found) == 0 {
			fmt.Println("No packages found.")
			return nil
		}
		for _, entry := range found {
			fmt.Printf("%-28s %-10s %-10s %s\n", entry.Name, entry.Version, entry.Type, entry.Description)
		}
		return nil

	case "install":
		if flags.NArg() != 1 {
			return fmt.Errorf("give exactly one package: name or name@version")
		}
		index, err := client.Index()
		if err != nil {
			return err
		}
		return installWithRequirements(client, index, flags.Arg(0), target, map[string]bool{})

	case "uninstall":
		if flags.NArg() != 1 {
			return fmt.Errorf("give exactly one package name")
		}
		if err := store.Uninstall(flags.Arg(0), target); err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("%s is not installed", flags.Arg(0))
			}
			return err
		}
		fmt.Printf("Removed %s. Restart the agent, or reload the tenant, for it to take effect.\n", flags.Arg(0))
		return nil

	case "list":
		installed, err := store.Installed(target)
		if err != nil {
			return err
		}
		if len(installed) == 0 {
			fmt.Println("Nothing is installed.")
		}
		for _, receipt := range installed {
			fmt.Printf("%-28s %-10s %-10s %s\n", receipt.Name, receipt.Version, receipt.Type, strings.Join(receipt.Folders, ", "))
		}
		return nil

	case "index":
		key, err := loadSigningKey()
		if err != nil {
			return err
		}
		index, err := store.BuildIndex(*dir, key)
		if err != nil {
			return err
		}
		signed := "not signed"
		if key != nil {
			signed = "signed"
		}
		fmt.Printf("%s: %d archive(s), %s\n", filepath.Join(*dir, store.IndexFile), len(index.Packages), signed)
		return nil

	case "serve":
		key, err := loadSigningKey()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(*dir, store.PackagesDir), 0o755); err != nil {
			return err
		}
		if _, err := store.BuildIndex(*dir, key); err != nil {
			return err
		}
		publishing := "publishing is off (no -token)"
		if *token != "" {
			publishing = "publishing is on"
		}
		fmt.Fprintf(os.Stderr, "Store %s on http://%s  (%s)\n", *dir, *listen, publishing)
		server := &http.Server{Addr: *listen, ReadHeaderTimeout: 10 * time.Second,
			Handler: &store.Server{Dir: *dir, PublishToken: *token, PrivateKey: key}}
		return server.ListenAndServe()

	case "publish":
		if flags.NArg() != 1 {
			return fmt.Errorf("give exactly one archive (make one with \"package build\")")
		}
		content, err := os.ReadFile(flags.Arg(0))
		if err != nil {
			return err
		}
		request, err := http.NewRequest(http.MethodPost, strings.TrimRight(*address, "/")+"/publish", bytes.NewReader(content))
		if err != nil {
			return err
		}
		request.Header.Set("Authorization", "Bearer "+*token)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<16))
		if response.StatusCode != http.StatusCreated {
			return fmt.Errorf("the store answered %s: %s", response.Status, strings.TrimSpace(string(body)))
		}
		fmt.Println(strings.TrimSpace(string(body)))
		return nil

	case "keygen":
		public, private, err := store.GenerateKey()
		if err != nil {
			return err
		}
		file := "store-signing.key"
		// Never replace an existing key: everything signed with it would
		// stop verifying.
		handle, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if os.IsExist(err) {
				return fmt.Errorf("%s already exists; move it away first if you really want a new key", file)
			}
			return err
		}
		_, err = handle.WriteString(private + "\n")
		if closeErr := handle.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		fmt.Printf("Private key written to %s - keep it secret; use it with -signing-key.\nPublic key, to give to your users (store install -key ...):\n\n    %s\n", file, public)
		return nil
	}
	return fmt.Errorf("unknown store command %q\n%s", args[0], storeUsage)
}

// installWithRequirements installs a package after the packages it requires.
func installWithRequirements(client *store.Client, index *store.Index, reference string, target store.Target, seen map[string]bool) error {
	entry, err := store.Find(index, reference)
	if err != nil {
		return err
	}
	if seen[entry.Name] {
		return nil
	}
	seen[entry.Name] = true
	for _, required := range entry.Requires {
		if err := installWithRequirements(client, index, required, target, seen); err != nil {
			return fmt.Errorf("%s requires %s: %v", entry.Name, required, err)
		}
	}
	content, err := client.Download(entry)
	if err != nil {
		return err
	}
	pkg, places, err := store.Install(content, target)
	if err != nil {
		return err
	}
	fmt.Printf("Installed %s %s (%s) into %s\n", pkg.Name, pkg.Version, pkg.Type, strings.Join(places, ", "))
	if client.PublicKey == nil && pkg.Type != packages.TypeDevice {
		fmt.Fprintln(os.Stderr, "note: this store's index was not checked against a key (-key). Only install programs from a store you trust.")
	}
	return nil
}

// packageCommand: "package build".
func packageCommand(args []string) error {
	if len(args) == 0 || args[0] != "build" {
		return fmt.Errorf("usage: package build [-o <folder>] <package folder>")
	}
	flags := flag.NewFlagSet("package build", flag.ContinueOnError)
	out := flags.String("o", filepath.Join("store", store.PackagesDir), "Folder to write the archive to.")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return fmt.Errorf("give exactly one package folder")
	}
	archive, checksum, err := packages.Build(flags.Arg(0), *out)
	if err != nil {
		return err
	}
	fmt.Printf("%s\nsha256 %s\n", archive, checksum)
	return nil
}
