// Package contrib is the template function library available to every
// manifest. It is the place to contribute new helpers.
package contrib

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/shopspring/decimal"
	"github.com/spf13/cast"
)

// Read looks a key up in a map and falls back to an optional default:
//
//	{{ Read .Params "address" 0 }}
//
// With a single argument it returns that argument.
func Read(values ...interface{}) interface{} {
	if len(values) == 0 {
		return ""
	}
	if len(values) == 1 {
		return values[0]
	}
	var fallback interface{}
	if len(values) > 2 {
		fallback = values[2]
	}
	key, ok := values[1].(string)
	if !ok {
		return fallback
	}
	switch dict := values[0].(type) {
	case map[string]interface{}:
		if value, found := dict[key]; found && value != nil {
			return value
		}
	case map[string]string:
		if value, found := dict[key]; found {
			return value
		}
	}
	return fallback
}

func toFloat64(v interface{}) float64 {
	return cast.ToFloat64(v)
}

// performs a float and subsequent decimal.Decimal conversion on inputs,
// and iterates through a and b executing the mathmetical operation f
func execDecimalOp(a interface{}, b []interface{}, f func(d1, d2 decimal.Decimal) decimal.Decimal) float64 {
	prt := decimal.NewFromFloat(toFloat64(a))
	for _, x := range b {
		dx := decimal.NewFromFloat(toFloat64(x))
		prt = f(prt, dx)
	}
	result, _ := prt.Float64()
	return result
}

// timeToInt converts "HH:MM:SS" into a number of seconds.
func timeToInt(value interface{}) (int, error) {
	text := cast.ToString(value)
	parts := strings.Split(text, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("timeToInt: %q is not in HH:MM:SS form", text)
	}
	var numbers [3]int
	for i, part := range parts {
		number, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || number < 0 {
			return 0, fmt.Errorf("timeToInt: %q is not in HH:MM:SS form", text)
		}
		numbers[i] = number
	}
	return 60*(60*numbers[0]+numbers[1]) + numbers[2], nil
}

var ContributedFuncMaps = map[string]interface{}{
	"Read":      Read,
	"timeToInt": timeToInt,
	"add1f": func(i interface{}) float64 {
		return execDecimalOp(i, []interface{}{1}, func(d1, d2 decimal.Decimal) decimal.Decimal { return d1.Add(d2) })
	},
	"addf": func(i ...interface{}) float64 {
		a := interface{}(float64(0))
		return execDecimalOp(a, i, func(d1, d2 decimal.Decimal) decimal.Decimal { return d1.Add(d2) })
	},
	"subf": func(a interface{}, v ...interface{}) float64 {
		return execDecimalOp(a, v, func(d1, d2 decimal.Decimal) decimal.Decimal { return d1.Sub(d2) })
	},
	"divf": func(a interface{}, v ...interface{}) (float64, error) {
		for _, divisor := range v {
			if toFloat64(divisor) == 0 {
				return 0, fmt.Errorf("divf: division by zero")
			}
		}
		return execDecimalOp(a, v, func(d1, d2 decimal.Decimal) decimal.Decimal { return d1.Div(d2) }), nil
	},
	"mulf": func(a interface{}, v ...interface{}) float64 {
		return execDecimalOp(a, v, func(d1, d2 decimal.Decimal) decimal.Decimal { return d1.Mul(d2) })
	},
	"maxf": func(a interface{}, i ...interface{}) float64 {
		aa := toFloat64(a)
		for _, b := range i {
			bb := toFloat64(b)
			aa = math.Max(aa, bb)
		}
		return aa
	},
	"minf": func(a interface{}, i ...interface{}) float64 {
		aa := toFloat64(a)
		for _, b := range i {
			bb := toFloat64(b)
			aa = math.Min(aa, bb)
		}
		return aa
	},
}

// GetAllFuncMaps merges sprig's functions with the contributed ones.
func GetAllFuncMaps() map[string]interface{} {
	functions := sprig.GenericFuncMap()
	for name, function := range ContributedFuncMaps {
		functions[name] = function
	}
	return functions
}

var FuncMap = template.FuncMap(GetAllFuncMaps())

// SandboxFuncMap is FuncMap without the functions that reach outside the
// manifests: the process environment and the network. Use it for tenants
// that must not see the host's settings.
func SandboxFuncMap() template.FuncMap {
	functions := GetAllFuncMaps()
	for _, name := range []string{"env", "expandenv", "getHostByName"} {
		delete(functions, name)
	}
	return template.FuncMap(functions)
}
