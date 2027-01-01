package ai

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// naportsPublished is one message a diagnostic subscriber received, with
// every string reachable from it collected at publication time.
type naportsPublished struct {
	Type      telemetry.DiagnosticEventType
	AIVersion string
	Event     interface{}
	Walked    string
}

// naportsWalkStrings appends every string reachable from v: struct fields
// (unexported too, except the Settings field), map keys and values, slice and array elements, pointers,
// interfaces, and the Error text of every error met on the way.
func naportsWalkStrings(v reflect.Value, seen map[uintptr]bool, depth int, out *[]string) {
	if depth > 40 || !v.IsValid() {
		return
	}
	if v.CanInterface() {
		if err, ok := v.Interface().(error); ok && err != nil && (v.Kind() != reflect.Pointer || !v.IsNil()) {
			*out = append(*out, err.Error())
			for u := errors.Unwrap(err); u != nil; u = errors.Unwrap(u) {
				*out = append(*out, u.Error())
			}
		}
	}
	switch v.Kind() {
	case reflect.String:
		*out = append(*out, v.String())
	case reflect.Pointer:
		if v.IsNil() {
			return
		}
		if seen[v.Pointer()] {
			return
		}
		seen[v.Pointer()] = true
		naportsWalkStrings(v.Elem(), seen, depth+1, out)
	case reflect.Interface:
		if !v.IsNil() {
			naportsWalkStrings(v.Elem(), seen, depth+1, out)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			// Settings is the caller's own telemetry configuration, not event
			// data; it is the same value the caller passed in.
			if v.Type().Field(i).Name == "Settings" {
				continue
			}
			naportsWalkStrings(v.Field(i), seen, depth+1, out)
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			naportsWalkStrings(iter.Key(), seen, depth+1, out)
			naportsWalkStrings(iter.Value(), seen, depth+1, out)
		}
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return
		}
		if v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			*out = append(*out, string(v.Bytes()))
			return
		}
		for i := 0; i < v.Len(); i++ {
			naportsWalkStrings(v.Index(i), seen, depth+1, out)
		}
	}
}

func naportsWalk(v interface{}) string {
	var out []string
	naportsWalkStrings(reflect.ValueOf(v), map[uintptr]bool{}, 0, &out)
	return strings.Join(out, "\n")
}

// naportsSubscribe records every message published on the process-wide
// diagnostic channel until the returned function is called.
func naportsSubscribe(t *testing.T) (snapshot func() []naportsPublished) {
	t.Helper()
	var mu sync.Mutex
	var got []naportsPublished
	unsub := telemetry.SubscribeDiagnostic(func(_ context.Context, m telemetry.DiagnosticMessage) error {
		w := naportsWalk(m.Event)
		mu.Lock()
		got = append(got, naportsPublished{Type: m.Type, AIVersion: m.AIVersion, Event: m.Event, Walked: w})
		mu.Unlock()
		return nil
	})
	t.Cleanup(unsub)
	return func() []naportsPublished {
		mu.Lock()
		defer mu.Unlock()
		return append([]naportsPublished(nil), got...)
	}
}

func naportsOfType(msgs []naportsPublished, types ...telemetry.DiagnosticEventType) []naportsPublished {
	var out []naportsPublished
	for _, m := range msgs {
		for _, ty := range types {
			if m.Type == ty {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

func naportsTypes(msgs []naportsPublished) []string {
	seen := map[string]bool{}
	for _, m := range msgs {
		seen[string(m.Type)] = true
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// naportsField reads a struct field of an event (value or pointer) by name.
func naportsField(event interface{}, name string) (reflect.Value, bool) {
	v := reflect.ValueOf(event)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	f := v.FieldByName(name)
	return f, f.IsValid()
}
