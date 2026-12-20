package store

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"iot_engine/packages"
)

// Client reads a store and installs from it.
type Client struct {
	// URL is the store's address, for example http://localhost:8791.
	URL string
	// PublicKey, when set, must have signed the store's index. Without it
	// the client trusts whatever the URL serves, so use https then.
	PublicKey ed25519.PublicKey
	HTTP      *http.Client
}

func (c *Client) get(file string, limit int64) ([]byte, error) {
	base, err := url.Parse(strings.TrimRight(c.URL, "/") + "/")
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") {
		return nil, fmt.Errorf("the store address %q must start with http:// or https://", c.URL)
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	response, err := client.Get(base.JoinPath(file).String())
	if err != nil {
		return nil, fmt.Errorf("the store cannot be reached: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the store answered %s for %s", response.Status, file)
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > limit {
		return nil, fmt.Errorf("%s is larger than expected", file)
	}
	return content, nil
}

// Index downloads the store's index and, if the client has a public key,
// checks its signature.
func (c *Client) Index() (*Index, error) {
	content, err := c.get(IndexFile, 32<<20)
	if err != nil {
		return nil, err
	}
	if c.PublicKey != nil {
		encoded, err := c.get(SignatureFile, 1<<10)
		if err != nil {
			return nil, fmt.Errorf("this store's index is not signed, but a key was given: %v", err)
		}
		signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encoded)))
		if err != nil || !ed25519.Verify(c.PublicKey, content, signature) {
			return nil, fmt.Errorf("the store's index is not signed by the given key; refusing to use it")
		}
	}
	var index Index
	if err := json.Unmarshal(content, &index); err != nil {
		return nil, fmt.Errorf("the store's index cannot be read: %v", err)
	}
	return &index, nil
}

// Search returns the newest usable version of every package that matches
// term (in its name, description or protocols) and kind. Empty arguments
// match everything.
func Search(index *Index, term, kind string) []Entry {
	term = strings.ToLower(term)
	newest := map[string]Entry{}
	for _, entry := range index.Packages {
		if !usableHere(entry) || (kind != "" && entry.Type != kind) {
			continue
		}
		text := strings.ToLower(entry.Name + " " + entry.Description + " " + strings.Join(entry.Protocols, " "))
		if term != "" && !strings.Contains(text, term) {
			continue
		}
		if best, seen := newest[entry.Name]; !seen || CompareVersions(entry.Version, best.Version) > 0 {
			newest[entry.Name] = entry
		}
	}
	found := make([]Entry, 0, len(newest))
	for _, entry := range newest {
		found = append(found, entry)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Name < found[j].Name })
	return found
}

func usableHere(entry Entry) bool {
	return entry.Platform == "" || entry.Platform == runtime.GOOS+"/"+runtime.GOARCH
}

// Find picks the entry for "name" (newest version) or "name@version" that
// runs on this machine.
func Find(index *Index, reference string) (Entry, error) {
	name, version, pinned := strings.Cut(reference, "@")
	var best *Entry
	otherPlatforms := false
	for i := range index.Packages {
		entry := &index.Packages[i]
		if entry.Name != name || (pinned && entry.Version != version) {
			continue
		}
		if !usableHere(*entry) {
			otherPlatforms = true
			continue
		}
		if best == nil || CompareVersions(entry.Version, best.Version) > 0 {
			best = entry
		}
	}
	switch {
	case best != nil:
		return *best, nil
	case otherPlatforms:
		return Entry{}, fmt.Errorf("package %s exists, but not for %s/%s", reference, runtime.GOOS, runtime.GOARCH)
	}
	return Entry{}, fmt.Errorf("the store has no package %s", reference)
}

// Download fetches an entry's archive and checks it against the index.
func (c *Client) Download(entry Entry) ([]byte, error) {
	if entry.File != filepath.Base(entry.File) || !strings.HasSuffix(entry.File, ".tar.gz") {
		return nil, fmt.Errorf("the index names an unsafe file %q", entry.File)
	}
	content, err := c.get("packages/"+entry.File, packages.MaxArchiveBytes)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(content)
	if hex.EncodeToString(digest[:]) != entry.SHA256 {
		return nil, fmt.Errorf("%s does not match its checksum in the index; refusing to install it", entry.File)
	}
	pkg, err := packages.ReadArchive(content)
	if err != nil {
		return nil, err
	}
	if pkg.Name != entry.Name || pkg.Version != entry.Version || pkg.Type != entry.Type {
		return nil, fmt.Errorf("%s is not what the index says it is", entry.File)
	}
	return content, nil
}

// Target says where packages are installed.
type Target struct {
	// Plugins receives programs: drivers and simulator programs.
	Plugins string
	// Apps receives app packages.
	Apps string
	// Tenant is the manifest root that receives device packages and
	// simulator manifests: a tenant's folder, or "userspec".
	Tenant string
}

// manifestFolders are the parts of a device package, and where each goes
// below the tenant root.
var manifestFolders = []string{"devices", "workloads", "services", "configmap", "secrets", "values", "jobs", "simulators"}

// Receipt records an installed device package, so it can be removed again.
type Receipt struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Version string   `json:"version"`
	Folders []string `json:"folders"`
}

func receiptPath(tenant, name string) string {
	return filepath.Join(tenant, ".packages", name+".json")
}

// Install unpacks a verified archive in the right place for its type and
// returns where it went.
func Install(content []byte, target Target) (*packages.Package, []string, error) {
	pkg, err := packages.ReadArchive(content)
	if err != nil {
		return nil, nil, err
	}
	switch pkg.Type {
	case packages.TypeSimulator:
		if len(pkg.Command) == 0 {
			break // manifests only: handled below
		}
		fallthrough // a simulator program lives with the drivers
	case packages.TypeDriver, packages.TypeApp:
		root := target.Plugins
		if pkg.Type == packages.TypeApp {
			root = target.Apps
		}
		if root == "" {
			return nil, nil, fmt.Errorf("no folder given for %s packages", pkg.Type)
		}
		dest := filepath.Join(root, pkg.Name)
		if err := replaceFolder(content, dest); err != nil {
			return nil, nil, err
		}
		return pkg, []string{dest}, nil
	}

	// A device or simulator package is manifests: each of its folders
	// lands in the matching folder of the tenant, under the package's name.
	if target.Tenant == "" {
		return nil, nil, fmt.Errorf("say which tenant folder (or userspec) receives the %s package, with -into", pkg.Type)
	}
	staging, err := os.MkdirTemp("", "iot-package-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(staging)
	unpacked := filepath.Join(staging, "package")
	if err := packages.Extract(content, unpacked); err != nil {
		return nil, nil, err
	}
	if err := Uninstall(pkg.Name, target); err != nil && !os.IsNotExist(err) {
		return nil, nil, err
	}
	receipt := Receipt{Name: pkg.Name, Type: pkg.Type, Version: pkg.Version}
	for _, folder := range manifestFolders {
		source := filepath.Join(unpacked, folder)
		if info, err := os.Stat(source); err != nil || !info.IsDir() {
			continue
		}
		dest := filepath.Join(target.Tenant, folder, pkg.Name)
		if _, err := os.Stat(dest); err == nil {
			// Uninstall above removed what an earlier install put here, so
			// this is somebody's own folder.
			return nil, nil, fmt.Errorf("%s already exists and was not installed by the store; refusing to replace it", dest)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, nil, err
		}
		if err := copyFolder(source, dest); err != nil {
			return nil, nil, err
		}
		receipt.Folders = append(receipt.Folders, filepath.Join(folder, pkg.Name))
	}
	if len(receipt.Folders) == 0 {
		return nil, nil, fmt.Errorf("package %s holds no manifests (expected folders such as devices/ and workloads/)", pkg.Name)
	}
	encoded, _ := json.MarshalIndent(receipt, "", "  ")
	if err := os.MkdirAll(filepath.Dir(receiptPath(target.Tenant, pkg.Name)), 0o755); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(receiptPath(target.Tenant, pkg.Name), append(encoded, '\n'), 0o644); err != nil {
		return nil, nil, err
	}
	installed := make([]string, 0, len(receipt.Folders))
	for _, folder := range receipt.Folders {
		installed = append(installed, filepath.Join(target.Tenant, folder))
	}
	return pkg, installed, nil
}

// Uninstall removes an installed package by name.
func Uninstall(name string, target Target) error {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") {
		return fmt.Errorf("%q is not a package name", name)
	}
	removed := false
	for _, root := range []string{target.Plugins, target.Apps} {
		if root == "" {
			continue
		}
		dir := filepath.Join(root, name)
		if _, err := os.Stat(filepath.Join(dir, packages.ManifestFile)); err == nil {
			if !installedByStore(dir) {
				return fmt.Errorf("%s was not installed by the store; refusing to remove it", dir)
			}
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			removed = true
		}
	}
	if target.Tenant != "" {
		if content, err := os.ReadFile(receiptPath(target.Tenant, name)); err == nil {
			var receipt Receipt
			if err := json.Unmarshal(content, &receipt); err != nil {
				return err
			}
			for _, folder := range receipt.Folders {
				// Only ever remove <kind>/<package name> below the tenant.
				parent, leaf := filepath.Split(filepath.Clean(folder))
				if leaf != name || !contains(manifestFolders, filepath.Clean(parent)) {
					continue
				}
				if err := os.RemoveAll(filepath.Join(target.Tenant, folder)); err != nil {
					return err
				}
			}
			os.Remove(receiptPath(target.Tenant, name))
			removed = true
		}
	}
	if !removed {
		return os.ErrNotExist
	}
	return nil
}

// Installed lists what is installed in the target.
func Installed(target Target) ([]Receipt, error) {
	var found []Receipt
	for _, root := range []string{target.Plugins, target.Apps} {
		if root == "" {
			continue
		}
		installed, err := packages.ReadAll(root)
		if err != nil {
			return nil, err
		}
		for _, pkg := range installed {
			found = append(found, Receipt{Name: pkg.Name, Type: pkg.Type, Version: pkg.Version, Folders: []string{pkg.Dir}})
		}
	}
	if target.Tenant != "" {
		files, _ := filepath.Glob(filepath.Join(target.Tenant, ".packages", "*.json"))
		for _, file := range files {
			content, err := os.ReadFile(file)
			if err != nil {
				return nil, err
			}
			var receipt Receipt
			if json.Unmarshal(content, &receipt) == nil {
				found = append(found, receipt)
			}
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Name < found[j].Name })
	return found, nil
}

// installedMarker is left in every folder the store installs. Only folders
// that carry it are ever replaced or removed, so that an install can never
// overwrite something else that happens to have the same name - such as a
// package's own source folder.
const installedMarker = ".installed-by-store"

func installedByStore(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, installedMarker))
	return err == nil
}

// replaceFolder unpacks an archive at dest, replacing what was there only
// once the new content is in place.
func replaceFolder(content []byte, dest string) error {
	if _, err := os.Stat(dest); err == nil && !installedByStore(dest) {
		return fmt.Errorf("%s already exists and was not installed by the store; refusing to replace it. Install into another folder, or move it away", dest)
	}
	fresh := dest + ".new"
	os.RemoveAll(fresh)
	if err := packages.Extract(content, fresh); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(fresh, installedMarker), []byte("Installed by \"store install\". Remove with \"store uninstall\".\n"), 0o644); err != nil {
		os.RemoveAll(fresh)
		return err
	}
	if err := os.RemoveAll(dest); err != nil {
		os.RemoveAll(fresh)
		return err
	}
	return os.Rename(fresh, dest)
}

func copyFolder(source, dest string) error {
	return filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(source, path)
		target := filepath.Join(dest, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
