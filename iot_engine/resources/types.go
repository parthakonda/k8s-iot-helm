// Package resources holds the pieces every manifest shares: metadata, label
// selectors and apiVersion handling.
package resources

import (
	"fmt"
	"sort"
	"strings"

	"iot_engine/configs"
)

// Metadata is the metadata block of a manifest.
type Metadata struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels,omitempty"`
}

// Selector picks resources by label, like a Kubernetes label selector.
type Selector struct {
	MatchLabels map[string]string `json:"matchLabels,omitempty"`
}

// Matches reports whether labels carry every label the selector asks for.
// An empty selector matches everything.
func (s Selector) Matches(labels map[string]string) bool {
	for key, value := range s.MatchLabels {
		if labels[key] != value {
			return false
		}
	}
	return true
}

func (s Selector) String() string {
	pairs := make([]string, 0, len(s.MatchLabels))
	for key, value := range s.MatchLabels {
		pairs = append(pairs, key+"="+value)
	}
	sort.Strings(pairs)
	return strings.Join(pairs, ",")
}

// SchemaKey is the lookup key of a kind, case-insensitive.
func SchemaKey(apiVersion, kind string) string {
	return strings.ToLower(apiVersion + "/" + kind)
}

// ProtocolOf returns the protocol an apiVersion addresses:
// "modbus.iot.phz/v1" gives "modbus", the core "iot.phz/v1" gives "".
func ProtocolOf(apiVersion string) (string, error) {
	if apiVersion == configs.CoreAPIVersion {
		return "", nil
	}
	suffix := "." + configs.CoreAPIVersion
	protocol := strings.TrimSuffix(apiVersion, suffix)
	if protocol == apiVersion || protocol == "" || strings.ContainsAny(protocol, "./") {
		return "", fmt.Errorf("apiVersion %q is not valid: expected %q or \"<protocol>%s\"", apiVersion, configs.CoreAPIVersion, suffix)
	}
	return strings.ToLower(protocol), nil
}

// APIVersionFor is the apiVersion of a protocol's workloads.
func APIVersionFor(protocol string) string {
	if protocol == "" {
		return configs.CoreAPIVersion
	}
	return protocol + "." + configs.CoreAPIVersion
}

// SplitDocuments splits a YAML stream on "---" lines and drops empty
// documents.
func SplitDocuments(text string) []string {
	var documents []string
	var current []string
	flush := func() {
		document := strings.Join(current, "\n")
		if strings.TrimSpace(document) != "" {
			documents = append(documents, document)
		}
		current = nil
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimRight(line, " \t\r") == "---" {
			flush()
			continue
		}
		current = append(current, line)
	}
	flush()
	return documents
}
