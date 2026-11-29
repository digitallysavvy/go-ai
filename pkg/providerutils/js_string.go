package providerutils

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// JSString is JavaScript's String(value) for a value decoded from JSON into
// interface{} (encoding/json with float64 numbers, or json.Number): null is
// "null", a number follows Number::toString, an object is "[object Object]"
// and an array joins its elements with "," (null elements are empty). Use it
// where a TS provider passes an unvalidated (`z.any()`) JSON value on and
// later reads it as a string.
func JSString(v interface{}) string {
	return jsString(v, cycleguard.New())
}

// jsString is JSString with the arrays on the current path: an array that
// contains itself reads empty at the repeat, as a null element does.
func jsString(v interface{}, p *cycleguard.Path) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return JSNumberString(x)
	case json.Number:
		if f, ok := JSNumber(string(x)); ok {
			return JSNumberString(f)
		}
		return string(x)
	case []interface{}:
		ref, err := p.Enter(x)
		if err != nil {
			return ""
		}
		defer p.Leave(ref)
		parts := make([]string, len(x))
		for i, el := range x {
			if el != nil {
				parts[i] = jsString(el, p)
			}
		}
		return strings.Join(parts, ",")
	default:
		return "[object Object]"
	}
}

// JSTruthy is JavaScript truthiness for a value decoded from JSON into
// interface{}: null, false, "", 0 and NaN are falsy; every other value,
// including an empty object or array, is truthy.
func JSTruthy(v interface{}) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0 && !math.IsNaN(x)
	case json.Number:
		f, ok := JSNumber(string(x))
		return ok && f != 0
	}
	return true
}
