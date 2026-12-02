package acp

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"reflect"
	"runtime"
	"testing"
)

// r116revbudgetAlloc returns the bytes allocated by f.
func r116revbudgetAlloc(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// Non-overlapping chunks of one array (data[i:i+k], the usual way to chunk a
// slice) have a linear JSON form; the clone must be linear in the elements
// too, not in (windows x capacity).
func TestR116revbudgetCloneChunksOfOneArrayAreLinear(t *testing.T) {
	const n, k = 100000, 100
	data := make([]any, n)
	for i := range data {
		data[i] = "x"
	}
	chunks := make([]any, 0, n/k)
	for i := 0; i < n; i += k {
		chunks = append(chunks, data[i:i+k]) // cap runs to the end of data
	}
	meta := map[string]any{"chunks": chunks}
	bytesAllocated := r116revbudgetAlloc(func() {
		if _, err := cloneSettingsValue(meta); err != nil {
			t.Fatal(err)
		}
	})
	t.Logf("clone of %d elements in %d chunks allocated %d MB", n, n/k, bytesAllocated>>20)
	// linear is about n*16*2 bytes = 3 MB; allow 40x
	if bytesAllocated > 150<<20 {
		t.Fatalf("clone allocated %d MB for a value of %d elements", bytesAllocated>>20, n)
	}
}

// The clone must not share a container with the caller at any depth the
// start accepts: cycleguard.Check accepts nesting up to MaxDepth containers,
// and every map[string]any level costs the cloner two steps (interface, map).
func TestR116revbudgetCloneDepthMatchesTheStartCheck(t *testing.T) {
	const levels = 6000
	root := map[string]any{}
	cur := root
	for i := 0; i < levels; i++ {
		next := map[string]any{}
		cur["n"] = next
		cur = next
	}
	cur["leaf"] = "x"
	if err := rejectCyclicSettings(Settings{SessionMeta: root}); err != nil {
		t.Skipf("the start rejects %d levels: %v", levels, err)
	}
	cp, err := cloneSettingsValue(root)
	if err != nil {
		t.Fatal(err)
	}
	a, b := root, cp
	for i := 0; i < levels; i++ {
		an, bn := a["n"].(map[string]any), b["n"].(map[string]any)
		if reflect.ValueOf(an).Pointer() == reflect.ValueOf(bn).Pointer() {
			t.Fatalf("the clone shares the caller's map at depth %d (accepted by the start check)", i+1)
		}
		a, b = an, bn
	}
}

type r116revbudgetInner struct{ N []int }
type r116revbudgetShape struct {
	P     *r116revbudgetInner
	PP    **r116revbudgetInner
	A     [2]map[string]any
	AnyS  any
	M     map[*r116revbudgetInner]string
	Nil   map[string]any
	NilS  []any
	NilP  *r116revbudgetInner
	NilI  any
	Typed any // typed nil map in an interface
	win   []int
}

func r116revbudgetPtrs(v reflect.Value, seen map[uintptr]bool, out map[uintptr]string, name string) {
	switch v.Kind() {
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if v.IsNil() {
			return
		}
		if v.Kind() != reflect.Slice || v.Len() > 0 {
			out[v.Pointer()] = name
		}
		if seen[v.Pointer()] && v.Kind() != reflect.Slice {
			return
		}
		seen[v.Pointer()] = true
	}
	switch v.Kind() {
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			r116revbudgetPtrs(it.Key(), seen, out, name+".key")
			r116revbudgetPtrs(it.Value(), seen, out, name+"["+"v]")
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			r116revbudgetPtrs(v.Index(i), seen, out, name+"[i]")
		}
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			r116revbudgetPtrs(v.Elem(), seen, out, name+"*")
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				r116revbudgetPtrs(v.Field(i), seen, out, name+"."+v.Type().Field(i).Name)
			}
		}
	}
}

func TestR116revbudgetCloneSharesNoContainerWithTheCaller(t *testing.T) {
	in := &r116revbudgetInner{N: []int{1, 2, 3}}
	pin := &in
	arr := [4]int{1, 2, 3, 4}
	shared := map[string]any{"k": []any{1, 2}}
	v := r116revbudgetShape{
		P: in, PP: pin,
		A:     [2]map[string]any{shared, shared},
		AnyS:  []any{shared, in, arr[:2], arr[1:3]},
		M:     map[*r116revbudgetInner]string{in: "a", {N: []int{9}}: "b"},
		Typed: map[string]int(nil),
		win:   arr[:],
	}
	cp, err := cloneSettingsValue(&v)
	if err != nil {
		t.Fatal(err)
	}
	orig, clone := map[uintptr]string{}, map[uintptr]string{}
	r116revbudgetPtrs(reflect.ValueOf(&v), map[uintptr]bool{}, orig, "v")
	r116revbudgetPtrs(reflect.ValueOf(cp), map[uintptr]bool{}, clone, "c")
	for p, n := range clone {
		if o, ok := orig[p]; ok {
			t.Errorf("clone container %s is the caller's %s", n, o)
		}
	}
	if cp.Nil != nil || cp.NilS != nil || cp.NilP != nil || cp.NilI != nil {
		t.Errorf("typed nils changed: %#v", cp)
	}
	if m, ok := cp.Typed.(map[string]int); !ok || m != nil {
		t.Errorf("typed nil map in an interface: %#v", cp.Typed)
	}
	// windows of one array: window [1:3] sees the elements of [:2] it overlaps
	// as copies; both are cap == len
	if s := cp.AnyS.([]any); cap(s[2].([]int)) != 2 || cap(s[3].([]int)) != 2 {
		t.Errorf("window capacity: %d %d", cap(s[2].([]int)), cap(s[3].([]int)))
	}
	if cp.A[0]["k"].([]any)[0] != 1 || reflect.ValueOf(cp.A[0]).Pointer() != reflect.ValueOf(cp.A[1]).Pointer() {
		t.Errorf("sharing inside the value is not kept")
	}
	if len(cp.win) > 0 && &cp.win[0] != &v.win[0] {
		t.Errorf("unexported field must be shared as documented")
	}
}

// Every setting that is encoded on the way to the agent (the bridge
// environment, the identity digest, the initialize request) is held to the
// shared-container budget, not only the ones named "digested".
func TestR116revbudgetEveryEncodedSettingIsBudgeted(t *testing.T) {
	for _, l := range adversarial.Ladders[:3] {
		ladder := l.Build(60)
		for name, set := range map[string]func(*Settings){
			"clientCapabilities": func(s *Settings) { s.ClientCapabilities = map[string]any{"x": ladder} },
			"providerAuthentication": func(s *Settings) {
				s.ProviderAuthentication = &ProviderAuthentication{GatewayEnv: map[string]any{"x": ladder}}
			},
		} {
			var s Settings
			set(&s)
			if err := rejectCyclicSettings(s); err == nil {
				t.Errorf("%s: a 60-level %s ladder passed the start check (its JSON form is 2^60 values)", name, l.Name)
			}
		}
	}
}

// Prefix windows a[:1]..a[:n] of one array: the copy is linear, the windows
// alias each other in the copy as in the original, and the start check sees
// them as one container (so it rejects them for the same JSON size).
func TestR116revbudgetPrefixWindowsLinearAliasedAndOneContainer(t *testing.T) {
	const n = 3000 // n*(n+1)/2 = 4.5M values of JSON: past the budget
	data := make([]any, n)
	for i := range data {
		data[i] = "x"
	}
	for _, capped := range []bool{false, true} {
		windows := make([]any, n)
		for i := range windows {
			if capped {
				windows[i] = data[: i+1 : i+1]
			} else {
				windows[i] = data[:i+1]
			}
		}
		meta := map[string]any{"w": windows}
		var cp map[string]any
		alloc := r116revbudgetAlloc(func() {
			var err error
			if cp, err = cloneSettingsValue(meta); err != nil {
				t.Fatal(err)
			}
		})
		if mb := alloc >> 20; mb > 20 { // linear: n windows of headers and n elements
			t.Errorf("capped=%v: clone allocated %d MB", capped, mb)
		}
		cw := cp["w"].([]any)
		if !capped {
			a, b := cw[1].([]any), cw[n-1].([]any)
			if &a[0] != &b[0] {
				t.Errorf("prefix windows do not alias in the clone")
			}
		}
		oe, ce := rejectCyclicSettings(Settings{SessionMeta: meta}), rejectCyclicSettings(Settings{SessionMeta: cp})
		if (oe == nil) != (ce == nil) {
			t.Errorf("capped=%v: the start check differs: original %v, clone %v", capped, oe, ce)
		}
		if capped {
			continue // distinct capacities are distinct containers (as the round-115 test pins)
		}
		if ce == nil {
			t.Errorf("clone of %d prefix windows accepted: they are not seen as one container", n)
		}
		o1, _ := encodeNoEscape(meta)
		o2, _ := encodeNoEscape(cp)
		if string(o1) != string(o2) {
			t.Errorf("JSON of the clone differs from the original")
		}
	}
}
