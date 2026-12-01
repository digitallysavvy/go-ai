package cycleguard

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
)

// Pool of named struct types the generated types embed. Exported names, no
// methods, so reflect.StructOf can embed them by value and by pointer.
type (
	R108kE0 struct {
		A string
		B string `json:"b"`
	}
	R108kE1 struct {
		A string `json:"a"`
		C string
	}
	R108kE2 struct {
		R108kE0
		D string `json:"-"`
	}
	R108kE3 struct {
		*R108kE0
		E string `json:"e,omitempty"`
	}
	R108kE4 struct {
		R108kE0 `json:"inner"`
		R108kE1
	}
	R108kE5 struct {
		R108kE1
		*R108kE2
	}
	R108kE6 struct {
		A string `json:"-,"` //nolint:staticcheck // malformed or unusual tag on purpose
		B string `json:"-"`
		C string `json:"c d"`  //nolint:staticcheck // malformed or unusual tag on purpose
		D string `json:"x\"y"` //nolint:staticcheck // malformed or unusual tag on purpose
		E string `json:",omitempty"`
		F string `json:"é"`
	}
	R108kE7 struct {
		R108kE6 `json:"-"`
		G       string
	}
	R108kE8 struct {
		R108kE1 `json:"bad tag!"` //nolint:staticcheck // malformed or unusual tag on purpose
		H       string            `json:"c"`
	}
)

var r108kPool = []reflect.Type{
	reflect.TypeOf(R108kE0{}), reflect.TypeOf(R108kE1{}), reflect.TypeOf(R108kE2{}), reflect.TypeOf(R108kE3{}),
	reflect.TypeOf(R108kE4{}), reflect.TypeOf(R108kE5{}), reflect.TypeOf(R108kE6{}), reflect.TypeOf(R108kE7{}), reflect.TypeOf(R108kE8{}),
}

var r108kTags = []string{"", "a", "b", "A", "B", "c", "x y", "a!b", "é", "-", "-,", "a,omitempty", ",omitempty", "bad\"tag", "inner", "e", "C d"}

// r108kRandomType builds a struct type out of named fields and embedded pool
// types (by value or pointer), with random json tags.
func r108kRandomType(rng *rand.Rand) reflect.Type {
	n := 1 + rng.Intn(4)
	var fields []reflect.StructField
	used := map[string]bool{}
	for i := 0; i < n; i++ {
		var f reflect.StructField
		tag := r108kTags[rng.Intn(len(r108kTags))]
		if rng.Intn(3) == 0 {
			tag = ""
		}
		if rng.Intn(2) == 0 {
			pt := r108kPool[rng.Intn(len(r108kPool))]
			f = reflect.StructField{Name: pt.Name(), Type: pt, Anonymous: true}
			if rng.Intn(3) == 0 {
				f.Type = reflect.PointerTo(pt)
			}
		} else {
			name := string(rune('A' + rng.Intn(5)))
			f = reflect.StructField{Name: name, Type: reflect.TypeOf("")}
		}
		if used[f.Name] {
			continue
		}
		used[f.Name] = true
		if tag != "" {
			f.Tag = reflect.StructTag(fmt.Sprintf("json:%q", tag))
		}
		fields = append(fields, f)
	}
	if len(fields) == 0 {
		fields = []reflect.StructField{{Name: "A", Type: reflect.TypeOf("")}}
	}
	return reflect.StructOf(fields)
}

// r108kFill sets every exported field (allocating pointers) to a non-empty
// value, so that omitempty fields are written too.
func r108kFill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		r108kFill(v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				r108kFill(v.Field(i))
			}
		}
	case reflect.String:
		v.SetString("x")
	}
}

func r108kSame(a, b []string) bool {
	return len(a) == 0 && len(b) == 0 || reflect.DeepEqual(a, b)
}

// r108kWalkedNames are the JSON keys of the fields jsonFields walks for t.
func r108kWalkedNames(t reflect.Type) []string {
	var names []string
	for _, index := range jsonFields(t) {
		sf := t.FieldByIndex(index)
		name, _, _ := strings.Cut(sf.Tag.Get("json"), ",")
		if !validJSONTagName(name) {
			name = ""
		}
		if name == "" {
			name = sf.Name
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func r108kKeys(t *testing.T, v interface{}) []string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%T: %v", v, err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// The set of fields jsonFields walks is the set of keys encoding/json writes,
// on generated struct types (embedded structs and pointers at several depths,
// shadowing, ambiguity, tag rules).
func TestR108kindsJSONFieldsMatchEncodingJSONOnGeneratedTypes(t *testing.T) {
	rng := rand.New(rand.NewSource(108))
	seen := map[reflect.Type]bool{}
	for i := 0; i < 8000; i++ {
		typ := r108kRandomType(rng)
		if seen[typ] {
			continue
		}
		seen[typ] = true
		v := reflect.New(typ).Elem()
		r108kFill(v)
		want := r108kKeys(t, v.Interface())
		if got := r108kWalkedNames(typ); !r108kSame(got, want) {
			t.Fatalf("type %v: jsonFields walks %q, encoding/json writes %q", typ, got, want)
		}
		// A pointer to the struct (addressable fields) writes the same keys.
		if got := r108kKeys(t, v.Addr().Interface()); !r108kSame(got, want) {
			t.Fatalf("type %v: pointer writes %q, value %q", typ, got, want)
		}
	}
	if len(seen) < 5000 {
		t.Fatalf("only %d distinct generated types, want at least 5000", len(seen))
	}
}

type (
	r108kU0 struct{ A, B string }
	r108kU1 struct {
		A string `json:"a"`
	}
	r108kU2 struct {
		r108kU0
		C string
	}
	r108kV0  struct{ r108kU0 }
	r108kAmb struct {
		r108kU0
		r108kU1x
	}
	r108kU1x struct{ A string }
	// Same struct embedded twice at one level through two paths.
	r108kLeft  struct{ r108kU0 }
	r108kRight struct{ r108kU0 }
	r108kTwice struct {
		r108kLeft
		r108kRight
	}
	r108kTwiceTagged struct {
		r108kLeft
		r108kRight
		B string `json:"B"`
	}
	r108kShadow struct {
		r108kU0
		A string
	}
	r108kShadowTag struct {
		r108kU0
		X string `json:"A"`
	}
	r108kTagWins struct {
		r108kU0
		r108kU1
	}
	r108kPtrEmb struct {
		*r108kU0
		C string
	}
	r108kPtrEmbNil struct {
		*r108kU0
		C string
	}
	r108kDash struct {
		A       string `json:"-"`
		B       string `json:"-,"` //nolint:staticcheck // malformed or unusual tag on purpose
		C       string `json:"c"`
		r108kU0 `json:"-"`
	}
	r108kBadTag struct {
		A string `json:"a b"`
		B string `json:"a\"b"` //nolint:staticcheck // malformed tag on purpose
		C string `json:"é"`
		D string `json:"\\"` //nolint:staticcheck // malformed or unusual tag on purpose
		E string `json:"<>"`
	}
	r108kTaggedEmbedded struct {
		r108kU0 `json:"u"`
		C       string
	}
	r108kStr       string
	R108kStr2      string
	R108kIfc       interface{}
	r108kIfc       interface{}
	r108kNonStruct struct {
		r108kStr
		R108kStr2
		R108kIfc
		r108kIfc
		*r108kU0
	}
	R108kExportedEmbedded struct {
		R108kE0
		R108kE1
	}
)

func TestR108kindsJSONFieldsMatchEncodingJSONOnHandWrittenTypes(t *testing.T) {
	cases := []interface{}{
		r108kU2{r108kU0{"a", "b"}, "c"},
		r108kV0{r108kU0{"a", "b"}},
		r108kAmb{r108kU0{"a", "b"}, r108kU1x{"z"}},
		r108kTwice{r108kLeft{r108kU0{"a", "b"}}, r108kRight{r108kU0{"a", "b"}}},
		r108kTwiceTagged{r108kLeft{r108kU0{"a", "b"}}, r108kRight{r108kU0{"a", "b"}}, "B"},
		r108kShadow{r108kU0{"a", "b"}, "A"},
		r108kShadowTag{r108kU0{"a", "b"}, "X"},
		r108kTagWins{r108kU0{"a", "b"}, r108kU1{"t"}},
		r108kPtrEmb{&r108kU0{"a", "b"}, "c"},
		r108kPtrEmbNil{nil, "c"},
		r108kDash{"a", "b", "c", r108kU0{"a", "b"}},
		r108kBadTag{"a", "b", "c", "d", "e"},
		r108kTaggedEmbedded{r108kU0{"a", "b"}, "c"},
		R108kExportedEmbedded{R108kE0{"a", "b"}, R108kE1{"a", "c"}},
		r108kNonStruct{"s", "t", 1, 2, &r108kU0{"a", "b"}},
		R108kE5{R108kE1{"a", "c"}, &R108kE2{R108kE0{"a", "b"}, "d"}},
		R108kE5{R108kE1{"a", "c"}, nil},
		R108kE7{R108kE6{"a", "b", "c", "d", "e", "f"}, "g"},
		R108kE8{R108kE1{"a", "c"}, "h"},
	}
	for _, c := range cases {
		typ := reflect.TypeOf(c)
		want := r108kKeys(t, c)
		got := r108kWalkedNames(typ)
		// A nil embedded pointer writes none of its fields, and the walk
		// skips it at the value (FieldByIndexErr), so compare the types'
		// fields only for values with every embedded pointer set.
		if strings.Contains(fmt.Sprintf("%#v", c), "(nil)") || strings.Contains(fmt.Sprintf("%#v", c), "nil}") {
			if len(got) < len(want) {
				t.Errorf("%T: walks %q, fewer than json writes %q", c, got, want)
			}
			continue
		}
		if !r108kSame(got, want) {
			t.Errorf("%T: jsonFields walks %q, encoding/json writes %q", c, got, want)
		}
	}
}

// Check follows exactly the fields json writes: a cycle through a dropped
// field is not a cycle, one through a written field is.
func TestR108kindsCheckFollowsWrittenFieldsOnGeneratedTypes(t *testing.T) {
	rng := rand.New(rand.NewSource(1080))
	var cyclicCases, acyclicCases int
	n := r111gIterations(3000, 1000)
	for i := 0; i < n; i++ {
		inner := r108kRandomType(rng)
		// outer has one interface field that json writes only if not shadowed
		// or tagged away; put a self-cycle in it and ask both sides.
		outer := reflect.StructOf([]reflect.StructField{
			{Name: "Inner", Type: inner, Anonymous: true},
			{Name: "Self", Type: reflect.TypeOf((*interface{})(nil)).Elem(), Tag: reflect.StructTag(fmt.Sprintf("json:%q", r108kTags[rng.Intn(len(r108kTags))]))},
		})
		ptr := reflect.New(outer)
		r108kFill(ptr.Elem().Field(0))
		ptr.Elem().Field(1).Set(ptr)
		_, jsonErr := json.Marshal(ptr.Interface())
		cyclic := jsonErr != nil && strings.Contains(jsonErr.Error(), "cycle")
		checkErr := Check(ptr.Interface())
		if cyclic != (checkErr == ErrCycle) {
			t.Fatalf("type %v: json cycle=%v (%v), Check=%v", outer, cyclic, jsonErr, checkErr)
		}
		if cyclic {
			cyclicCases++
		} else {
			acyclicCases++
		}
	}
	if cyclicCases < n/30 || acyclicCases < n/30 { // 100 of 3000
		t.Fatalf("cases: %d cyclic, %d acyclic, want both well represented", cyclicCases, acyclicCases)
	}
}

// The per-type cache is safe when 16 goroutines resolve a type for the first
// time at once (run with -race).
func TestR108kindsJSONFieldsCacheConcurrentFirstUse(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for round := 0; round < 60; round++ {
		typ := r108kRandomType(rng)
		var wg sync.WaitGroup
		results := make([][][]int, 16)
		start := make(chan struct{})
		for g := range results {
			wg.Add(1)
			go func(g int) {
				defer wg.Done()
				<-start
				results[g] = jsonFields(typ)
			}(g)
		}
		close(start)
		wg.Wait()
		for g := 1; g < len(results); g++ {
			if !reflect.DeepEqual(results[0], results[g]) {
				t.Fatalf("type %v: goroutine %d got %v, goroutine 0 got %v", typ, g, results[g], results[0])
			}
		}
	}
}
