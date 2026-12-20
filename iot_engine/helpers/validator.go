package helpers

import (
	"fmt"
	"strings"

	"github.com/xeipuuv/gojsonschema"
)

// ValidationError lists everything that is wrong with one document.
type ValidationError struct {
	Subject string
	Details []string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Subject, strings.Join(e.Details, "; "))
}

// CompileSchema compiles a JSON schema held as a Go value.
func CompileSchema(schema interface{}) (*gojsonschema.Schema, error) {
	return gojsonschema.NewSchema(gojsonschema.NewGoLoader(schema))
}

// Validate checks a document against a compiled schema and returns one line
// per problem, or nil when the document is valid.
func Validate(schema *gojsonschema.Schema, document interface{}) []string {
	return ValidateAt("", schema, document)
}

// ValidateAt is Validate with every line prefixed by where the document
// sits: "data.volume: Must be greater than 0", "data: volume is required".
func ValidateAt(where string, schema *gojsonschema.Schema, document interface{}) []string {
	result, err := schema.Validate(gojsonschema.NewGoLoader(document))
	if err != nil {
		return []string{err.Error()}
	}
	if result.Valid() {
		return nil
	}
	details := make([]string, 0, len(result.Errors()))
	for _, problem := range result.Errors() {
		field := problem.Field()
		switch {
		case field == "(root)":
			field = where
		case where != "":
			field = where + "." + field
		}
		if field == "" {
			details = append(details, problem.Description())
			continue
		}
		details = append(details, fmt.Sprintf("%s: %s", field, problem.Description()))
	}
	return details
}
