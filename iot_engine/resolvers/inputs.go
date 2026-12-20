package resolvers

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/xeipuuv/gojsonschema"

	"iot_engine/helpers"
)

// Inputs is what a workload accepts from a request:
//
//	inputs:
//	  params:                      # query string and path parameters
//	    address: {type: integer, minimum: 0, default: 0}
//	  data:                        # JSON body
//	    volume:  {type: number, required: true}
//
// Each field is a JSON Schema for the value, plus two extra keys: "required"
// and "default". Fields that are not declared are passed through untouched.
type Inputs struct {
	Params *InputSet
	Data   *InputSet
}

// InputSet is one group of declared fields.
type InputSet struct {
	schema   *gojsonschema.Schema
	types    map[string]string
	defaults map[string]interface{}
}

// NewInputSet compiles the declaration of one group. where is used in error
// messages ("inputs.params").
func NewInputSet(where string, fields map[string]map[string]interface{}) (*InputSet, error) {
	set := &InputSet{types: map[string]string{}, defaults: map[string]interface{}{}}
	properties := map[string]interface{}{}
	required := []interface{}{}
	for name, declaration := range fields {
		property := map[string]interface{}{}
		for keyword, value := range declaration {
			switch keyword {
			case "required":
				flag, isBool := value.(bool)
				if !isBool {
					return nil, fmt.Errorf("%s.%s.required must be true or false", where, name)
				}
				if flag {
					required = append(required, name)
				}
			case "default":
				set.defaults[name] = value
			default:
				property[keyword] = value
			}
		}
		if declared, isString := property["type"].(string); isString {
			set.types[name] = declared
		}
		properties[name] = property
	}
	schema, err := helpers.CompileSchema(map[string]interface{}{
		"type":       "object",
		"properties": properties,
		"required":   required,
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %v", where, err)
	}
	set.schema = schema

	// A default that breaks its own rule is a mistake in the manifest. The
	// defaults are checked without the "required" list, since required
	// fields have no default by nature.
	lenient, err := helpers.CompileSchema(map[string]interface{}{"type": "object", "properties": properties})
	if err != nil {
		return nil, fmt.Errorf("%s: %v", where, err)
	}
	if problems := helpers.Validate(lenient, set.defaults); len(problems) > 0 {
		return nil, fmt.Errorf("%s: a default value breaks its own rule: %s", where, strings.Join(problems, "; "))
	}
	return set, nil
}

// Apply fills defaults, converts text to the declared type when fromText is
// set (query and path parameters are always text) and validates the values.
// It returns the values to render with and one line per problem.
func (s *InputSet) Apply(where string, values map[string]interface{}, fromText bool) (map[string]interface{}, []string) {
	result := make(map[string]interface{}, len(values))
	for name, value := range values {
		result[name] = value
	}
	if s == nil {
		return result, nil
	}
	var problems []string
	for name, declared := range s.types {
		text, isText := result[name].(string)
		if !fromText || !isText {
			continue
		}
		converted, err := convert(text, declared)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s.%s: %v", where, name, err))
			continue
		}
		result[name] = converted
	}
	for name, value := range s.defaults {
		if _, present := result[name]; !present {
			result[name] = value
		}
	}
	if len(problems) == 0 {
		problems = append(problems, helpers.ValidateAt(where, s.schema, result)...)
	}
	// Whole numbers should render as "8", not "8.0" or "8e+06".
	for name, declared := range s.types {
		if number, isFloat := result[name].(float64); isFloat && declared == "integer" && number == math.Trunc(number) && math.Abs(number) < 1<<53 {
			result[name] = int64(number)
		}
	}
	sort.Strings(problems)
	return result, problems
}

func convert(text, declared string) (interface{}, error) {
	switch declared {
	case "integer":
		number, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a whole number", text)
		}
		return float64(number), nil
	case "number":
		number, err := strconv.ParseFloat(text, 64)
		if err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, fmt.Errorf("%q is not a number", text)
		}
		return number, nil
	case "boolean":
		flag, err := strconv.ParseBool(text)
		if err != nil {
			return nil, fmt.Errorf("%q is not true or false", text)
		}
		return flag, nil
	}
	return text, nil
}
