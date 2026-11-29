package schemakinds_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/schemakinds"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Model of the round-107 defect (L58 L59): a sanitizer whose guard checks the
// value it was given (the wrapper) while the walk recurses into the map the
// wrapper resolves to. The harness must kill the defective model on every
// cyclic wrapper kind and accept the fixed one; if either stops being true,
// the wrapper kinds or the runner no longer catch the class.

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

func resolve(v any) any {
	if isNilValue(v) {
		return nil
	}
	switch x := v.(type) {
	case schema.Schema:
		if val := x.Validator(); !isNilValue(val) {
			return val.JSONSchema()
		}
		return nil
	case schema.Validator:
		return x.JSONSchema()
	}
	return v
}

// plainHasCycle sees only maps and slices; any other value is "no cycle" (the
// `default: return false` of the round-106 guard).
func plainHasCycle(v any, path map[uintptr]bool) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map, reflect.Slice:
		if rv.IsNil() || rv.Len() == 0 {
			return false
		}
		id := rv.Pointer()
		if path[id] {
			return true
		}
		path[id] = true
		defer delete(path, id)
		if rv.Kind() == reflect.Map {
			it := rv.MapRange()
			for it.Next() {
				if plainHasCycle(it.Value().Interface(), path) {
					return true
				}
			}
		} else {
			for i := 0; i < rv.Len(); i++ {
				if plainHasCycle(rv.Index(i).Interface(), path) {
					return true
				}
			}
		}
	}
	return false
}

// deep resolves wrappers at every level and recurses with no guard.
func deep(v any) int {
	v = resolve(v)
	n := 1
	switch x := v.(type) {
	case map[string]any:
		for _, c := range x {
			n += deep(c)
		}
	case []any:
		for _, c := range x {
			n += deep(c)
		}
	}
	return n
}

func defectiveSanitize(v any) (any, error) {
	if plainHasCycle(v, map[uintptr]bool{}) { // guard looks at the wrapper
		return nil, errors.New("value contains a reference cycle")
	}
	return deep(v), nil // walk recurses into the resolved map
}

func fixedSanitize(v any) (any, error) {
	if err := guardedDeep(v, map[uintptr]bool{}); err != nil {
		return nil, err
	}
	return deep(v), nil
}

// guardedDeep resolves each value first and guards the value it then walks.
func guardedDeep(v any, path map[uintptr]bool) error {
	v = resolve(v)
	rv := reflect.ValueOf(v)
	if (rv.Kind() != reflect.Map && rv.Kind() != reflect.Slice) || rv.IsNil() || rv.Len() == 0 {
		return nil
	}
	id := rv.Pointer()
	if path[id] {
		return errors.New("value contains a reference cycle")
	}
	path[id] = true
	defer delete(path, id)
	if rv.Kind() == reflect.Map {
		for it := rv.MapRange(); it.Next(); {
			if err := guardedDeep(it.Value().Interface(), path); err != nil {
				return err
			}
		}
		return nil
	}
	for i := 0; i < rv.Len(); i++ {
		if err := guardedDeep(rv.Index(i).Interface(), path); err != nil {
			return err
		}
	}
	return nil
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "selftest/schema.defectiveSanitize",
		Kinds: []string{
			"schema-simple-cyclic-map", "schema-simple-cyclic-two-branch", "schema-custom-cyclic-map", "schema-in-map-cyclic-map",
			"schema-in-slice-cyclic-map", "schema-as-validator-interface-cyclic-map", "schema-validator-cyclic-map",
			"schema-simple-ordinary", "schema-typed-nil-simple", "schema-ordered-ordinary",
		},
		Call: func(v any) (any, error) { return defectiveSanitize(v) },
	})
	adversarial.Register(adversarial.Entry{
		Name: "selftest/schema.fixedSanitize", Groups: []string{adversarial.GroupSchema},
		OnCycle: adversarial.CycleError, ErrContains: "reference cycle",
		Call: func(v any) (any, error) { return fixedSanitize(v) },
	})
}

func TestAdversarialChild(t *testing.T) {
	schemakinds.Register()
	adversarial.RunChild(t)
}

func TestHarnessCatchesGuardOnWrapperDefect(t *testing.T) {
	schemakinds.Register()
	t.Parallel()
	opts := adversarial.RunOptions{PerKind: 2 * time.Second}
	def, _ := adversarial.Lookup("selftest/schema.defectiveSanitize")
	rep, err := adversarial.Run(def, opts)
	if err != nil {
		t.Fatal(err)
	}
	crashed := map[string]bool{}
	for _, c := range rep.Crashes {
		if c.Reason != "stack overflow" {
			t.Errorf("kind %q: crash reason %q, want stack overflow", c.Kind, c.Reason)
		}
		crashed[c.Kind] = true
	}
	for _, kn := range []string{
		"schema-simple-cyclic-map", "schema-simple-cyclic-two-branch", "schema-validator-cyclic-map",
		"schema-custom-cyclic-map", "schema-in-map-cyclic-map", "schema-in-slice-cyclic-map",
		"schema-as-validator-interface-cyclic-map",
	} {
		if !crashed[kn] {
			t.Errorf("defective sanitizer (guard on the wrapper, walk on the resolved map) was NOT caught on kind %q; crashes: %v", kn, crashed)
		}
	}

	fixed, _ := adversarial.Lookup("selftest/schema.fixedSanitize")
	rep, err = adversarial.Run(fixed, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Crashes) != 0 {
		t.Fatalf("fixed sanitizer crashed: %+v", rep.Crashes)
	}
	for _, k := range fixed.KindsFor() {
		if err := adversarial.Verify(fixed, k, rep.Outcomes[k.Name]); err != nil {
			t.Errorf("fixed sanitizer: %v", err)
		}
	}
	if !strings.Contains(string(rep.Canonical()), "schema-simple-cyclic-map") {
		t.Error("report lacks the wrapper kinds")
	}
}
