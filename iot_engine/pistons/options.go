package pistons

import (
	"fmt"
	"math"
	"net"
	"sort"
	"strings"
	"time"
)

// checkOptions rejects option names a driver does not know, so that a typo
// in a Device manifest fails at startup.
func checkOptions(device Device, allowed ...string) error {
	known := map[string]bool{}
	for _, name := range allowed {
		known[name] = true
	}
	var unknown []string
	for name := range device.Options {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	sort.Strings(allowed)
	return fmt.Errorf("unknown option(s) %s for protocol %q (known: %s)",
		strings.Join(unknown, ", "), device.Protocol, strings.Join(allowed, ", "))
}

func optString(options map[string]interface{}, key, fallback string) (string, error) {
	value, found := options[key]
	if !found || value == nil {
		return fallback, nil
	}
	switch typed := value.(type) {
	case string:
		return typed, nil
	case float64:
		if typed == math.Trunc(typed) {
			return fmt.Sprintf("%d", int64(typed)), nil
		}
		return fmt.Sprintf("%v", typed), nil
	case bool:
		return fmt.Sprintf("%v", typed), nil
	}
	return "", fmt.Errorf("option %q must be a string", key)
}

func optInt(options map[string]interface{}, key string, fallback, min, max int) (int, error) {
	value, found := options[key]
	if !found || value == nil {
		return fallback, nil
	}
	number, ok := value.(float64)
	if !ok || number != math.Trunc(number) || number < float64(min) || number > float64(max) {
		return 0, fmt.Errorf("option %q must be a whole number between %d and %d", key, min, max)
	}
	return int(number), nil
}

// optDuration accepts "5s" / "250ms" style strings, or a number of seconds.
func optDuration(options map[string]interface{}, key string, fallback time.Duration) (time.Duration, error) {
	value, found := options[key]
	if !found || value == nil {
		return fallback, nil
	}
	var duration time.Duration
	switch typed := value.(type) {
	case string:
		parsed, err := time.ParseDuration(typed)
		if err != nil {
			return 0, fmt.Errorf("option %q: %q is not a duration (use for example \"5s\")", key, typed)
		}
		duration = parsed
	case float64:
		duration = time.Duration(typed * float64(time.Second))
	default:
		return 0, fmt.Errorf("option %q must be a duration such as \"5s\"", key)
	}
	if duration < 0 {
		return 0, fmt.Errorf("option %q must not be negative", key)
	}
	return duration, nil
}

// specInt reads a whole number from a rendered spec.
func specInt(spec map[string]interface{}, key string, min, max int64) (int64, error) {
	value, found := spec[key]
	if !found || value == nil {
		return 0, callErrorf("spec.%s is required", key)
	}
	number, ok := value.(float64)
	if !ok || number != math.Trunc(number) || number < float64(min) || number > float64(max) {
		return 0, callErrorf("spec.%s must be a whole number between %d and %d, got %v", key, min, max, value)
	}
	return int64(number), nil
}

func specString(spec map[string]interface{}, key, fallback string) (string, error) {
	value, found := spec[key]
	if !found || value == nil {
		return fallback, nil
	}
	text, ok := value.(string)
	if !ok {
		return "", callErrorf("spec.%s must be a string, got %v", key, value)
	}
	return text, nil
}

// checkHostPort makes sure a device's address is host:port.
func checkHostPort(device Device) error {
	if _, _, err := net.SplitHostPort(device.Address); err != nil {
		return fmt.Errorf("address %q must be host:port for protocol %s", device.Address, device.Protocol)
	}
	return nil
}
