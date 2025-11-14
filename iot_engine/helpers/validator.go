package helpers

import (
	"fmt"
	"github.com/xeipuuv/gojsonschema"
)

// ValidationError - exported for better
type ValidationError struct {
	Message []string
	Errors  []gojsonschema.ResultError
}

// Validate - validates the payload against schema
func Validate(schema string, payload string) (bool, ValidationError) {
	schemaLoader := gojsonschema.NewStringLoader(schema)
	documentLoader := gojsonschema.NewStringLoader(payload)
	isError := false
	result, err := gojsonschema.Validate(schemaLoader, documentLoader)
	if err != nil {
		isError = true
		error := ValidationError{
			Message: []string{err.Error()},
		}
		fmt.Println("parse err", err.Error())
		return isError, error // exit on failed parsing
	}

	if result.Valid() {
		error := ValidationError{}
		return false, error // exit on successful validation with NO errors
	}
	isError = true
	error := ValidationError{
		Errors: result.Errors(),
	}
	return isError, error // exit on failed
}
