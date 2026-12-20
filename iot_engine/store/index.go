// Package store is the package store: an index of packages (drivers,
// device packages, simulators, apps), a server that hosts it, and the
// client that installs from it.
//
// A store is just files - index.json, index.json.sig and the archives - so
// it can also be hosted on any static web server.
package store

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"iot_engine/packages"
)

// A store is a folder with this layout, served over HTTP as it is:
//
//	index.json        what the store offers
//	index.json.sig    signature of index.json (optional)
//	packages/         the archives
const (
	IndexFile     = "index.json"
	SignatureFile = "index.json.sig"
	PackagesDir   = "packages"
)

// Index lists everything a store offers.
type Index struct {
	APIVersion string    `json:"apiVersion"`
	Kind       string    `json:"kind"`
	Generated  time.Time `json:"generated"`
	Packages   []Entry   `json:"packages"`
}

// Entry is one package archive in a store.
type Entry struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Author      string   `json:"author,omitempty"`
	License     string   `json:"license,omitempty"`
	Homepage    string   `json:"homepage,omitempty"`
	Protocols   []string `json:"protocols,omitempty"`
	Requires    []string `json:"requires,omitempty"`
	Platform    string   `json:"platform,omitempty"`
	File        string   `json:"file"`
	SHA256      string   `json:"sha256"`
	Size        int64    `json:"size"`
}

// BuildIndex reads every archive in dir/packages and writes dir/index.json. With a
// private key it also writes index.json.sig, which lets clients check that
// the index - and through its checksums every archive - is the publisher's.
func BuildIndex(dir string, privateKey ed25519.PrivateKey) (*Index, error) {
	files, err := filepath.Glob(filepath.Join(dir, PackagesDir, "*.tar.gz"))
	if err != nil {
		return nil, err
	}
	index := &Index{APIVersion: "iot.phz/v1", Kind: "StoreIndex", Generated: time.Now().UTC().Truncate(time.Second), Packages: []Entry{}}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		pkg, err := packages.ReadArchive(content)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", filepath.Base(file), err)
		}
		if filepath.Base(file) != pkg.FileName() {
			return nil, fmt.Errorf("%s: the archive of %s %s must be named %s", filepath.Base(file), pkg.Name, pkg.Version, pkg.FileName())
		}
		digest := sha256.Sum256(content)
		index.Packages = append(index.Packages, Entry{
			Name: pkg.Name, Type: pkg.Type, Version: pkg.Version, Description: pkg.Description, Author: pkg.Author,
			License: pkg.License, Homepage: pkg.Homepage, Protocols: pkg.Protocols, Requires: pkg.Requires, Platform: pkg.Platform,
			File: filepath.Base(file), SHA256: hex.EncodeToString(digest[:]), Size: int64(len(content)),
		})
	}
	sort.Slice(index.Packages, func(i, j int) bool {
		a, b := index.Packages[i], index.Packages[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if order := CompareVersions(a.Version, b.Version); order != 0 {
			return order > 0 // newest first
		}
		return a.Platform < b.Platform
	})
	encoded, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return nil, err
	}
	encoded = append(encoded, '\n')
	if err := os.WriteFile(filepath.Join(dir, IndexFile), encoded, 0o644); err != nil {
		return nil, err
	}
	signaturePath := filepath.Join(dir, SignatureFile)
	if privateKey == nil {
		os.Remove(signaturePath) // an old signature would not match the new index
		return index, nil
	}
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, encoded))
	return index, os.WriteFile(signaturePath, []byte(signature+"\n"), 0o644)
}

// GenerateKey makes a signing key pair. The private key signs the index;
// the public key is what users pass to "store install -key".
func GenerateKey() (public, private string, err error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(publicKey), base64.StdEncoding.EncodeToString(privateKey), nil
}

// ParsePrivateKey reads a key made by GenerateKey.
func ParsePrivateKey(text string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("not a store signing key")
	}
	return ed25519.PrivateKey(raw), nil
}

// ParsePublicKey reads a key made by GenerateKey.
func ParsePublicKey(text string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("not a store public key")
	}
	return ed25519.PublicKey(raw), nil
}

// CompareVersions orders two versions of the form 1.2.3[-pre]. It returns
// a positive number when a is newer.
func CompareVersions(a, b string) int {
	parse := func(version string) ([3]int, string) {
		core, pre, _ := strings.Cut(version, "-")
		var numbers [3]int
		for index, part := range strings.SplitN(core, ".", 3) {
			numbers[index], _ = strconv.Atoi(part)
		}
		return numbers, pre
	}
	first, firstPre := parse(a)
	second, secondPre := parse(b)
	for index := range first {
		if first[index] != second[index] {
			return first[index] - second[index]
		}
	}
	switch {
	case firstPre == secondPre:
		return 0
	case firstPre == "": // a release is newer than its pre-releases
		return 1
	case secondPre == "":
		return -1
	}
	return strings.Compare(firstPre, secondPre)
}
