package jsonorder

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// The clone model (adversarial.RunCloneModel) for the shared-memo copies of this
// package: never reject, linear, sharing shape kept.

// r117budgetObjects converts a generic tree to the ordered form (*Object,
// []interface{}), once per container (sharing kept), so reorder has a tree to walk.
func r117budgetObjects(v any, memo map[[2]uintptr]any) any {
	switch x := v.(type) {
	case map[string]any:
		if len(x) == 0 {
			return New()
		}
		id := [2]uintptr{reflect.ValueOf(x).Pointer(), 0}
		if got, ok := memo[id]; ok {
			return got
		}
		o := New()
		memo[id] = o
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sortStrings(keys)
		for _, k := range keys {
			o.Set(k, r117budgetObjects(x[k], memo))
		}
		return o
	case []any:
		if len(x) == 0 {
			return x
		}
		id := [2]uintptr{reflect.ValueOf(x).Pointer(), uintptr(len(x))}
		if got, ok := memo[id]; ok {
			return got
		}
		out := make([]any, len(x))
		memo[id] = out
		for i := range x {
			out[i] = r117budgetObjects(x[i], memo)
		}
		return out
	}
	return v
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestR117budgetCloneModel(t *testing.T) {
	for _, a := range []adversarial.CloneAdapter{
		{
			Name:   "jsonorder.Plain",
			Covers: []string{"pkg/internal/jsonorder.plain"},
			Class:  adversarial.ClassJSON,
			Call:   func(v any) (any, error) { return Plain(v), nil },
			// the maps and slices of a plain tree are already plain: returned as they are
			MayAlias: true,
		},
		{
			Name:   "jsonorder.Plain(ordered tree)",
			Covers: []string{"pkg/internal/jsonorder.plain"},
			Class:  adversarial.ClassJSON,
			Call:   func(v any) (any, error) { return Plain(r117budgetObjects(v, map[[2]uintptr]any{})), nil },
		},
		{
			Name:   "jsonorder.reorder",
			Covers: []string{"pkg/internal/jsonorder.reorder", "pkg/internal/jsonorder.reorderWith", "pkg/internal/jsonorder.reorderObject"},
			Class:  adversarial.ClassJSON,
			Call: func(v any) (any, error) {
				tree := r117budgetObjects(v, map[[2]uintptr]any{})
				return Plain(reorder(tree, tree)), nil
			},
		},
		{
			Name:   "jsonorder.nullNonFinite",
			Covers: []string{"pkg/internal/jsonorder.nullNonFinite", "pkg/internal/jsonorder.nonFiniteWalk.walkValue"},
			Class:  adversarial.ClassJSON,
			Call:   func(v any) (any, error) { return nullNonFinite(v), nil },
		},
		{
			Name:   "jsonorder.replaceNonFinite",
			Covers: []string{"pkg/internal/jsonorder.replaceNonFinite", "pkg/internal/jsonorder.replaceWalk.walk"},
			Class:  adversarial.ClassTyped,
			// a value the walk cannot reach through encoding/json's rules (unexported
			// members, funcs) is passed through
			MayAlias: true,
			Call: func(v any) (any, error) {
				n := 0
				out, ok := replaceNonFinite(reflect.ValueOf(&v).Elem(), 1e30, &n, 0)
				if !ok {
					return nil, nil
				}
				return out.Interface(), nil
			},
		},
	} {
		t.Run(a.Name, func(t *testing.T) {
			cfg := adversarial.StandardCloneConfig(a.Class)
			cfg.SetAfter = cycleguard.SetCopiesAfterForTest
			adversarial.RunCloneModel(t, a, cfg).Report(t, a.Name)
		})
	}
}
