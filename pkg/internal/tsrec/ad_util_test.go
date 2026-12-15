package tsrec

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Helpers shared by the adapter tables (adapters only translate
// representation: they never look at an expected value or a case key).

// jsonable converts a decoded recorder value back to plain JSON values:
// Undefined becomes a missing property (or null in a list).
func jsonable(v interface{}) interface{} {
	switch x := v.(type) {
	case Undefined:
		return nil
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = jsonable(e)
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(x))
		for k, e := range x {
			if _, u := e.(Undefined); u {
				continue
			}
			out[k] = jsonable(e)
		}
		return out
	}
	return v
}

// into converts a decoded recorded argument into a Go value through JSON.
func into(arg interface{}, dst interface{}) error {
	b, err := json.Marshal(jsonable(arg))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// arg returns the i-th argument or Undefined when absent.
func arg(args []interface{}, i int) interface{} {
	if i < len(args) {
		return args[i]
	}
	return Undefined{}
}

// jsRegexSource turns a recorded RegExp into a Go regexp source: the flags
// i, s and m map to their inline forms; g, u, y and d do not change a match
// result of the recorded calls.
func jsRegexSource(r RegexVal) string {
	var fl strings.Builder
	for _, c := range r.Flags {
		switch c {
		case 'i', 's', 'm':
			fl.WriteRune(c)
		}
	}
	if fl.Len() > 0 {
		return "(?" + fl.String() + ")" + r.Source
	}
	return r.Source
}

func argErr(fn string, a interface{}) error { return fmt.Errorf("%s: unexpected argument %T", fn, a) }
