package iotsdk

import (
	"fmt"
	"math"
	"net"
	"sort"
	"strings"
	"time"
)

// Settings reads typed values out of a device's options or a call's spec,
// and collects everything that is wrong with them:
//
//	options := iotsdk.Read(device.Options)
//	timeout := options.Duration("timeout", 5*time.Second)
//	qos := options.Int("qos", 0, 0, 2)
//	if err := options.Err(); err != nil {
//		return nil, err          // also reports names it was never asked for
//	}
//
// For a spec, end with CallErr instead, so the agent answers 422.
type Settings struct {
	values   map[string]interface{}
	read     map[string]bool
	problems []string
}

// Read starts reading a map of settings.
func Read(values map[string]interface{}) *Settings {
	return &Settings{values: values, read: map[string]bool{}}
}

func (s *Settings) lookup(name string) (interface{}, bool) {
	s.read[name] = true
	value, found := s.values[name]
	return value, found && value != nil
}

func (s *Settings) problem(format string, args ...interface{}) {
	s.problems = append(s.problems, fmt.Sprintf(format, args...))
}

// Has reports whether a setting is present.
func (s *Settings) Has(name string) bool {
	_, found := s.lookup(name)
	return found
}

// String reads text. Plain numbers and booleans are accepted as text too.
func (s *Settings) String(name, fallback string) string {
	value, found := s.lookup(name)
	if !found {
		return fallback
	}
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		if typed == math.Trunc(typed) && math.Abs(typed) < 1e15 {
			return fmt.Sprintf("%d", int64(typed))
		}
		return fmt.Sprintf("%v", typed)
	case bool:
		return fmt.Sprintf("%v", typed)
	}
	s.problem("%s must be text", name)
	return fallback
}

// Required reads text that must be present and not empty.
func (s *Settings) Required(name string) string {
	text := s.String(name, "")
	if text == "" && !s.failed(name) {
		s.problem("%s is required", name)
	}
	return text
}

func (s *Settings) failed(name string) bool {
	for _, problem := range s.problems {
		if strings.HasPrefix(problem, name+" ") {
			return true
		}
	}
	return false
}

// Int reads a whole number within [min, max].
func (s *Settings) Int(name string, fallback, min, max int) int {
	value, found := s.lookup(name)
	if !found {
		return fallback
	}
	number, isNumber := value.(float64)
	if !isNumber || number != math.Trunc(number) || number < float64(min) || number > float64(max) {
		s.problem("%s must be a whole number between %d and %d", name, min, max)
		return fallback
	}
	return int(number)
}

// Float reads a number.
func (s *Settings) Float(name string, fallback float64) float64 {
	value, found := s.lookup(name)
	if !found {
		return fallback
	}
	number, isNumber := value.(float64)
	if !isNumber {
		s.problem("%s must be a number", name)
		return fallback
	}
	return number
}

// Bool reads true or false.
func (s *Settings) Bool(name string, fallback bool) bool {
	value, found := s.lookup(name)
	if !found {
		return fallback
	}
	flag, isBool := value.(bool)
	if !isBool {
		s.problem("%s must be true or false", name)
		return fallback
	}
	return flag
}

// Duration reads "5s" / "250ms" style text, or a number of seconds.
func (s *Settings) Duration(name string, fallback time.Duration) time.Duration {
	value, found := s.lookup(name)
	if !found {
		return fallback
	}
	var duration time.Duration
	switch typed := value.(type) {
	case string:
		parsed, err := time.ParseDuration(typed)
		if err != nil {
			s.problem("%s: %q is not a duration (use for example \"5s\")", name, typed)
			return fallback
		}
		duration = parsed
	case float64:
		duration = time.Duration(typed * float64(time.Second))
	default:
		s.problem("%s must be a duration such as \"5s\"", name)
		return fallback
	}
	if duration < 0 {
		s.problem("%s must not be negative", name)
		return fallback
	}
	return duration
}

// OneOf reads text that must be one of the allowed values.
func (s *Settings) OneOf(name, fallback string, allowed ...string) string {
	text := s.String(name, fallback)
	for _, candidate := range allowed {
		if strings.EqualFold(text, candidate) {
			return candidate
		}
	}
	s.problem("%s must be one of %s; got %q", name, strings.Join(allowed, ", "), text)
	return fallback
}

// Map reads a nested map.
func (s *Settings) Map(name string) map[string]interface{} {
	value, found := s.lookup(name)
	if !found {
		return nil
	}
	nested, isMap := value.(map[string]interface{})
	if !isMap {
		s.problem("%s must be a map", name)
	}
	return nested
}

// Any reads a value of any type.
func (s *Settings) Any(name string) interface{} {
	value, _ := s.lookup(name)
	return value
}

// Err reports everything that was wrong, including settings that are
// present but were never read: most often a misspelled name.
func (s *Settings) Err() error {
	problems := append([]string{}, s.problems...)
	var unknown []string
	for name := range s.values {
		if !s.read[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		known := make([]string, 0, len(s.read))
		for name := range s.read {
			known = append(known, name)
		}
		sort.Strings(known)
		problems = append(problems, fmt.Sprintf("unknown setting(s) %s (known: %s)", strings.Join(unknown, ", "), strings.Join(known, ", ")))
	}
	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(problems, "; "))
}

// CallErr is Err for a call's spec: the agent answers 422.
func (s *Settings) CallErr() error {
	if err := s.Err(); err != nil {
		return CallErrorf("%v", err)
	}
	return nil
}

// HostPort checks that an address is host:port.
func HostPort(address string) error {
	if _, _, err := net.SplitHostPort(address); err != nil {
		return fmt.Errorf("address %q must be host:port", address)
	}
	return nil
}
