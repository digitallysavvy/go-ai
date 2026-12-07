package codemode

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// toJSONPayload JSON-encodes a Go value produced outside the sandbox (a
// host tool's output) for delivery into JavaScript, enforcing a byte-size
// limit. It mirrors TypeScript's toJsonPayload/toStrictJsonPayload
// (code-mode/src/utils/serialization.ts), including JSON.stringify's
// undefined-omission and Date-to-ISO-string semantics, approximated in Go
// as described on compactUndefined and encodeJSONValue.
//
// A nil value returns "" (mirroring TS's `value === undefined` shortcut);
// fromJSONPayload treats "" as the reverse.
func toJSONPayload(value interface{}, maxBytes int, label string) (string, error) {
	if value == nil {
		return "", nil
	}

	encoded, err := marshalJSCompatible(value)
	if err != nil {
		return "", NewError(
			fmt.Sprintf("%s is not JSON-serializable: %s", label, err.Error()),
			"CODE_MODE_SERIALIZATION_ERROR",
			nil,
		)
	}

	if err := assertJSONPayloadSize(encoded, maxBytes, label); err != nil {
		return "", err
	}
	return encoded, nil
}

// fromJSONPayload decodes a JSON payload produced by toJSONPayload (or read
// from the sandbox) back into a Go value. "" decodes to nil, mirroring
// TypeScript's fromJsonPayload.
func fromJSONPayload(valueJSON string) (interface{}, error) {
	if valueJSON == "" {
		return nil, nil
	}
	var v interface{}
	if err := json.Unmarshal([]byte(valueJSON), &v); err != nil {
		return nil, NewError(fmt.Sprintf("invalid JSON payload: %s", err.Error()), "CODE_MODE_PROTOCOL_ERROR", nil)
	}
	return v, nil
}

// assertJSONPayloadSize mirrors TypeScript's assertJsonPayloadSize.
func assertJSONPayloadSize(valueJSON string, maxBytes int, label string) error {
	bytes := len([]byte(valueJSON))
	if maxBytes > 0 && bytes > maxBytes {
		return NewError(
			fmt.Sprintf("%s exceeds the %d byte size limit.", label, maxBytes),
			"CODE_MODE_SERIALIZATION_ERROR",
			map[string]interface{}{"bytes": bytes, "maxBytes": maxBytes},
		)
	}
	return nil
}

// errCircularReference is returned by jsCompatibleValue when a
// map[string]interface{} or []interface{} contains itself, directly or
// transitively. Go, unlike encoding/json on plain interface{} graphs, does
// not detect this on its own and would otherwise recurse until the stack
// overflows (a fatal, unrecoverable Go runtime error -- not a panic
// classifySandboxFailure/recover could catch), so jsCompatibleValue tracks
// the current ancestor chain itself.
var errCircularReference = errors.New("circular reference")

// marshalJSCompatible encodes a Go value the way JavaScript's
// JSON.stringify would encode the equivalent value for the cases the
// ported TypeScript test suite exercises for host tool outputs:
//
//   - time.Time (and *time.Time) values encode as their ECMA-262
//     Date#toISOString() form ("1970-01-01T00:00:00.000Z"), not Go's
//     RFC3339Nano.
//   - map[string]interface{} entries whose value is nil encode as JSON
//     `null`, as in TS (a decoded JSON null stays null). Go has no
//     `undefined`, so a nil map value is never dropped; only a whole
//     result that is nil is treated as `undefined` (toJSONPayload).
//   - a map or slice that contains itself (directly or transitively)
//     fails with errCircularReference, mirroring JSON.stringify's
//     "Converting circular structure to JSON" TypeError.
//
// Every other Go value encodes via encoding/json, which already matches
// JSON.stringify for plain JSON-shaped data (objects, arrays, strings,
// finite numbers, bools, null).
func marshalJSCompatible(value interface{}) (string, error) {
	// The conversion copies, and the encoding below writes, every path through
	// a container the value reaches more than once: a value that repeats shared
	// containers past the budget is refused instead of hanging.
	if cycleguard.JSONExceeds(value, cycleguard.WorkLimit) {
		return "", NewError(
			fmt.Sprintf("host tool output is too large: its JSON form repeats shared containers (more than %d values inside them).", cycleguard.WorkLimit),
			"CODE_MODE_SERIALIZATION_ERROR", nil,
		)
	}
	converted, err := jsCompatibleValue(value, map[uintptr]bool{})
	if err != nil {
		return "", err
	}
	// jsonstr: JSON.stringify text, so the byte-size limit counts '<', '>' and
	// '&' as one byte, not as a six-byte escape.
	data, err := jsonstr.Marshal(converted)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// jsCompatibleValue converts value for encoding (see marshalJSCompatible).
// A container the value reaches along several paths is converted once and the
// copy keeps the sharing, so the work is linear in the distinct containers.
func jsCompatibleValue(value interface{}, ancestors map[uintptr]bool) (interface{}, error) {
	c := jsConverter{ancestors: ancestors, done: map[cycleguard.Ref]interface{}{}}
	return c.convert(value)
}

type jsConverter struct {
	ancestors map[uintptr]bool
	done      map[cycleguard.Ref]interface{} // finished containers
}

func (c *jsConverter) convert(value interface{}) (interface{}, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case time.Time:
		return jsDateJSON(v), nil
	case *time.Time:
		if v == nil {
			return nil, nil
		}
		return jsDateJSON(*v), nil
	case map[string]interface{}:
		if len(v) == 0 {
			return map[string]interface{}{}, nil
		}
		ptr := reflect.ValueOf(v).Pointer()
		if c.ancestors[ptr] {
			return nil, errCircularReference
		}
		id, _ := cycleguard.RefOf(v)
		if done, ok := c.done[id]; ok {
			return done, nil
		}
		c.ancestors[ptr] = true
		defer delete(c.ancestors, ptr)

		out := make(map[string]interface{}, len(v))
		for k, val := range v {
			converted, err := c.convert(val)
			if err != nil {
				return nil, err
			}
			out[k] = converted
		}
		c.done[id] = out
		return out, nil
	case []interface{}:
		if len(v) == 0 {
			return []interface{}{}, nil
		}
		ptr := reflect.ValueOf(v).Pointer()
		if c.ancestors[ptr] {
			return nil, errCircularReference
		}
		id, _ := cycleguard.RefOf(v)
		if done, ok := c.done[id]; ok {
			return done, nil
		}
		c.ancestors[ptr] = true
		defer delete(c.ancestors, ptr)

		out := make([]interface{}, len(v))
		for i, val := range v {
			converted, err := c.convert(val)
			if err != nil {
				return nil, err
			}
			out[i] = converted
		}
		c.done[id] = out
		return out, nil
	default:
		return value, nil
	}
}

// jsDateJSON is JavaScript's Date#toJSON: the Date#toISOString form (UTC,
// millisecond precision, a year outside 0..9999 in the expanded
// "+010000-..." / "-000001-..." form), or JSON null for an Invalid Date (a
// time outside the ECMAScript range), in any position and without error.
func jsDateJSON(t time.Time) interface{} {
	s, ok := jsdate.ISOString(t)
	if !ok {
		return nil
	}
	return s
}
