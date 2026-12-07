package providerutils_test

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Holder types for ladder positions. Level k+1 holds level k twice through the
// same pointer, so its JSON text is 2^k leaves when the position is visible to
// encoding/json and nothing of it when it is not.
type (
	v3Vis  struct{ L, R any }
	v3Hid  struct{ l, r any }
	v3Dash struct {
		L any `json:"-"`
		R any `json:"-"`
	}
	v3Inner  struct{ L, R any }
	v3Emb    struct{ v3Inner }
	v3EmbPtr struct{ *v3Inner }
	v3Marsh  struct{ L, R any }
	v3PMarsh struct{ L, R any }
	v3Text   struct{ L, R any }
	v3Omit   struct {
		L any `json:"L,omitempty"`
		R any `json:"R,omitempty"`
	}
	v3Zero struct {
		L any `json:"L,omitzero"`
		R any `json:"R,omitzero"`
	}
	v3Renamed struct {
		L any `json:"a"`
		R any `json:"b"`
	}
	// two embedded types with the same promoted names at the same depth:
	// encoding/json drops both.
	v3A    struct{ L, R any }
	v3B    struct{ L, R any }
	v3Conf struct {
		v3A
		v3B
	}
	// an outer field shadows the embedded one: the embedded one is hidden.
	v3Shadow struct {
		v3Inner
		L any
		R any
	}
	v3Slice []any
	v3Map   map[string]any
	v3Arr   [2]any
	v3Func  struct {
		L, R any
		F    func()
		C    chan int
	}
)

func (v3Marsh) MarshalJSON() ([]byte, error)   { return []byte(`{"m":1}`), nil }
func (*v3PMarsh) MarshalJSON() ([]byte, error) { return []byte(`{"m":1}`), nil }
func (v3Text) MarshalText() ([]byte, error)    { return []byte("t"), nil }

type v3Pos struct {
	name    string
	visible bool // the position is part of the JSON text encoding/json writes
	level   func(l, r any) any
}

func v3Positions() []v3Pos {
	return []v3Pos{
		{"exported fields", true, func(p, q any) any { return &v3Vis{p, q} }},
		{"unexported fields", false, func(p, q any) any { return &v3Hid{p, q} }},
		{"json:- fields", false, func(p, q any) any { return &v3Dash{p, q} }},
		{"embedded unexported struct", true, func(p, q any) any { return &v3Emb{v3Inner{p, q}} }},
		{"embedded unexported struct pointer", true, func(p, q any) any { return &v3EmbPtr{&v3Inner{p, q}} }},
		{"value marshaler", false, func(p, q any) any { return &v3Marsh{p, q} }},
		{"pointer marshaler", false, func(p, q any) any { return &v3PMarsh{p, q} }},
		{"text marshaler", false, func(p, q any) any { return &v3Text{p, q} }},
		{"omitempty", true, func(p, q any) any { return &v3Omit{p, q} }},
		{"omitzero", true, func(p, q any) any { return &v3Zero{p, q} }},
		{"renamed", true, func(p, q any) any { return &v3Renamed{p, q} }},
		{"name conflict drops both", false, func(p, q any) any { return &v3Conf{v3A{p, q}, v3B{p, q}} }},
		{"shadowed embedded", true, func(p, q any) any { return &v3Shadow{v3Inner{nil, nil}, p, q} }},
		{"shadowed embedded (hidden side)", false, func(p, q any) any { return &v3Shadow{v3Inner{p, q}, nil, nil} }},
		{"named slice", true, func(p, q any) any { return &v3Slice{p, q} }},
		{"named map", true, func(p, q any) any { return &v3Map{"a": p, "b": q} }},
		{"array", true, func(p, q any) any { return &v3Arr{p, q} }},
		{"func and chan members", true, func(p, q any) any { return &v3Func{L: p, R: q, F: func() {}} }},
	}
}

func v3Ladder(pos v3Pos, k int) any {
	var v any = map[string]any{"leaf": "LEAF"}
	for i := 0; i < k; i++ {
		v = pos.level(v, v)
	}
	return v
}

func v3Leaves(t *testing.T, v any) int {
	t.Helper()
	b, err := jsonstr.StdMarshalOmittingUnsupported(v)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return strings.Count(string(b), "LEAF")
}

func v3Mallocs(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.Mallocs - a.Mallocs
}

// The count-only pre-pass agrees with the writer: for every position, the
// ladder is counted exactly when its leaves are written (differential against
// the repository encoder), and the encoder's own text agrees with encoding/json
// where that one can write the value.
func TestR116v3JSONExceedsAgreesWithEncoder(t *testing.T) {
	for _, pos := range v3Positions() {
		small := v3Ladder(pos, 5)
		n := v3Leaves(t, small)
		if pos.visible && n != 32 {
			t.Errorf("%s: encoder wrote %d leaves for k=5, want 32", pos.name, n)
		}
		if !pos.visible && n != 0 {
			t.Errorf("%s: encoder wrote %d leaves, want 0 (hidden)", pos.name, n)
		}
		if !strings.Contains(pos.name, "func") { // encoding/json cannot write func members
			if b, err := json.Marshal(small); err == nil {
				if c := strings.Count(string(b), "LEAF"); c != n {
					t.Errorf("%s: encoding/json wrote %d leaves, the repository encoder %d", pos.name, c, n)
				}
			}
		}
		for _, k := range []int{12, 40} {
			got := cycleguard.JSONExceeds(v3Ladder(pos, k), 1<<8)
			if got != pos.visible {
				t.Errorf("%s k=%d: JSONExceeds = %v, the ladder is visible in the JSON text = %v", pos.name, k, got, pos.visible)
			}
		}
		// A plain tree of the same holder at any size is never exceeded.
		var build func(k int) any
		build = func(k int) any {
			if k == 0 {
				return map[string]any{"leaf": "LEAF"}
			}
			return pos.level(build(k-1), build(k-1)) // distinct subtrees: no sharing
		}
		plain := build(9)
		if cycleguard.JSONExceeds(plain, 1<<8) {
			t.Errorf("%s: a plain chain is rejected", pos.name)
		}
	}
}

// Where a walker is blind (the position is hidden from JSONExceeds) it must be
// blind too: the work and allocations of every option entry point stay flat
// from k=8 to k=14 for a hidden ladder, and a visible ladder is cut off at k=40.
func TestR116v3WalkersAgreeWithPrePass(t *testing.T) {
	schema := providerutils.OptionSchema{"n": providerutils.OptNumber}
	entries := map[string]func(v any){
		"CheckOptionCycle": func(v any) { _ = providerutils.CheckOptionCycle("p", map[string]any{"x": v}) },
		"NormalizeOptionsJSON": func(v any) {
			_ = providerutils.NormalizeOptionsJSON(map[string]any{"p": map[string]any{"x": v, "n": 1}})
		},
		"ParseProviderOptions": func(v any) {
			_, _ = providerutils.ParseProviderOptions("p", map[string]any{"p": map[string]any{"x": v, "n": 1}}, schema)
		},
		"CheckProviderOptionsEncodable": func(v any) {
			_ = providerutils.CheckProviderOptionsEncodable(map[string]any{"p": map[string]any{"x": v}}, "p")
		},
		"StdMarshalOmittingUnsupported": func(v any) { _, _ = jsonstr.StdMarshalOmittingUnsupported(map[string]any{"x": v}) },
	}
	for _, pos := range v3Positions() {
		for name, f := range entries {
			if pos.visible {
				if pos.name == "exported fields" || pos.name == "embedded unexported struct pointer" {
					f(v3Ladder(pos, 40)) // returns (the pre-pass cuts it off); a hang fails the package timeout
				}
				continue
			}
			lo, hi := v3Ladder(pos, 8), v3Ladder(pos, 14)
			f(lo)
			a := v3Mallocs(func() { f(lo) })
			b := v3Mallocs(func() { f(hi) })
			if b > 4*a+200 {
				t.Errorf("%s / %s: hidden ladder, allocations grow %d -> %d from k=8 to k=14 (the walker sees what the pre-pass does not)", name, pos.name, a, b)
			}
		}
	}
}

// Acceptance at every new site: a plain tree, and modest sharing (one 200-map
// object referenced from 200 places: 120k repeated units, far under the 2^22
// limit), are never rejected and encode to the same text as encoding/json.
func TestR116v3AcceptsPlainTreesAndModestSharing(t *testing.T) {
	shared := adversarial.SharedObject(200)
	for name, v := range map[string]any{
		"plain 20000 maps": adversarial.PlainTree(20000),
		"modest sharing":   adversarial.Places(shared, 200),
		"shared object":    shared,
	} {
		po := map[string]any{"p": map[string]any{"x": v}}
		if err := providerutils.CheckOptionCycle("p", po["p"]); err != nil {
			t.Errorf("%s: CheckOptionCycle: %v", name, err)
		}
		if err := providerutils.CheckProviderOptionsEncodable(po, "p"); err != nil {
			t.Errorf("%s: CheckProviderOptionsEncodable: %v", name, err)
		}
		if _, err := providerutils.ParseProviderOptions("p", po, providerutils.OptionSchema{}); err != nil {
			t.Errorf("%s: ParseProviderOptions: %v", name, err)
		}
		got, err := jsonstr.StdMarshalOmittingUnsupported(po["p"])
		want, werr := json.Marshal(po["p"])
		if err != nil || werr != nil || string(got) != string(want) {
			t.Errorf("%s: encoder differs from encoding/json: %v %v", name, err, werr)
		}
		norm := providerutils.NormalizeOptionsJSON(po)
		if b, _ := json.Marshal(norm); string(b) != mustJSON(po) {
			t.Errorf("%s: NormalizeOptionsJSON changed the encoded form", name)
		}
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
