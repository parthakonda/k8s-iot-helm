// Package payload converts between message bodies on the wire and values
// in manifests. Every messaging driver uses the same rules.
package payload

import (
	"encoding/base64"
	"encoding/json"
	"unicode/utf8"
)

// Encode turns a manifest value into bytes: text goes out as it is,
// nothing as an empty body, and anything else as JSON.
func Encode(value interface{}) ([]byte, error) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case string:
		return []byte(typed), nil
	}
	return json.Marshal(value)
}

// Decode turns received bytes into a value: parsed if they are JSON, text
// if they are text, and {"base64": "..."} otherwise.
func Decode(raw []byte) interface{} {
	if len(raw) == 0 {
		return ""
	}
	var parsed interface{}
	if json.Unmarshal(raw, &parsed) == nil {
		return parsed
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	return map[string]interface{}{"base64": base64.StdEncoding.EncodeToString(raw)}
}
