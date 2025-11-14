package contrib

import (
	"text/template"
	"github.com/Masterminds/sprig"
	"github.com/shopspring/decimal"
	"github.com/spf13/cast"
	"math"
	"strconv"
	"strings"
)

func Read(values ...interface{}) interface{} {
	if len(values) == 0 {
		return ""
	}
	if len(values) == 1 {
		return values[0].(interface{})
	}
	if len(values) >= 2 {
		dict := values[0].(map[string]interface{})
		keyToBeRead := values[1].(string)
		valueToBeReturned := dict[keyToBeRead]
		if valueToBeReturned != nil {
			return valueToBeReturned
		}
		if len(values) > 2 {
			return values[2].(interface{})
		}
	}
	return nil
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

func timeToInt(time string) int {
	splittedTime := strings.Split(time, ":")
	hours, _ := strconv.Atoi(splittedTime[0])
	minutes, _ := strconv.Atoi(splittedTime[1])
	seconds, _ := strconv.Atoi(splittedTime[2])
	return 60 * (60 * hours + minutes) + seconds
}

var ContributedFuncMaps = map[string]interface{}{
	"Read": Read,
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
	"divf": func(a interface{}, v ...interface{}) float64 {
		return execDecimalOp(a, v, func(d1, d2 decimal.Decimal) decimal.Decimal { return d1.Div(d2) })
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

func GetAllFuncMaps() map[string]interface{} {
	var ExternalMap map[string]interface{}
	ExternalMap = sprig.GenericFuncMap()
	for k, v := range ContributedFuncMaps {
		ExternalMap[k] = v
	}
	return ExternalMap
}

var FuncMap = template.FuncMap (GetAllFuncMaps())
