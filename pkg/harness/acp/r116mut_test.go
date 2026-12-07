package acp

import (
	"reflect"
	"testing"
)

type r116mutSettings struct {
	Pub  map[string]any
	priv map[string]any
	Arr  [1]map[string]any
	Ptr  *map[string]any
	Any  any
	List []any
	NilM map[string]any
	NilL []any
	NilP *int
	NilI any
}

func r116mutSame(a, b any) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// The settings clone copies every container kind, keeps nil as nil and shares
// unexported fields (they cannot be written through the caller's value).
// Kills clone_settings.go settingsCloner.clone guard / loop / case mutants of
// the nil checks, the array case, the pointer case and the struct case.
func TestR116mutCloneSettingsKinds(t *testing.T) {
	inner := map[string]any{"k": "v"}
	p := map[string]any{"p": 1}
	in := r116mutSettings{
		Pub:  map[string]any{"a": inner},
		priv: map[string]any{"x": 1},
		Arr:  [1]map[string]any{{"arr": 1}},
		Ptr:  &p,
		Any:  map[string]any{"i": 1},
		List: []any{map[string]any{"l": 1}},
	}
	out, err := cloneSettingsValue(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("copy differs: %#v vs %#v", in, out)
	}
	if r116mutSame(in.Pub, out.Pub) || r116mutSame(in.Pub["a"], out.Pub["a"]) {
		t.Error("map not deep copied")
	}
	if r116mutSame(in.Arr[0], out.Arr[0]) {
		t.Error("array element shared")
	}
	if in.Ptr == out.Ptr || r116mutSame(*in.Ptr, *out.Ptr) {
		t.Error("pointer not deep copied")
	}
	if r116mutSame(in.Any, out.Any) {
		t.Error("interface value shared")
	}
	if r116mutSame(in.List, out.List) || r116mutSame(in.List[0], out.List[0]) {
		t.Error("slice not deep copied")
	}
	if !r116mutSame(in.priv, out.priv) {
		t.Error("unexported field must be shared")
	}
	if out.NilM != nil || out.NilL != nil || out.NilP != nil || out.NilI != nil {
		t.Errorf("nil became non-nil: %#v", out)
	}
	// The copy is independent of the caller's value.
	in.Pub["a"].(map[string]any)["k"] = "changed"
	if out.Pub["a"].(map[string]any)["k"] != "v" {
		t.Error("the copy follows the caller's later write")
	}
}

// The copy stops at the depth cap: containers up to depth
// maxSettingsCloneDepth are copied, deeper ones are shared (a stack overflow is
// fatal). Each map level costs one depth (an interface adds no level since
// round 116 verify-budget), so level maxSettingsCloneDepth is the last copied.
// Kills clone_settings.go `depth > maxSettingsCloneDepth` -> `false` / `>=`.
func TestR116mutCloneSettingsDepthCap(t *testing.T) {
	const levels = maxSettingsCloneDepth + 4
	maps := make([]map[string]any, levels)
	for i := levels - 1; i >= 0; i-- {
		maps[i] = map[string]any{}
		if i+1 < levels {
			maps[i]["n"] = maps[i+1]
		}
	}
	out, err := cloneSettingsValue(maps[0])
	if err != nil {
		t.Fatal(err)
	}
	cur := out
	for i := 0; i < levels; i++ {
		shared := r116mutSame(cur, maps[i])
		if want := i > maxSettingsCloneDepth; shared != want {
			t.Fatalf("level %d: shared = %v, want %v", i, shared, want)
		}
		if i+1 < levels {
			cur = cur["n"].(map[string]any)
		}
	}
}
