package cycleguard

import (
	"reflect"
	"runtime"
	"testing"
	"unsafe"
)

// Identity of boxed values (round 116, M1): boxid.go. The rules of
// boxIdentity, the layout self-check, the walks that use it.

type bxTwo struct{ A, B any }       // 32 bytes (64-bit), pointer-holding, boxed
type bxPtr struct{ P *int }         // one word: pointer-shaped
type bxZP struct{ P *struct{} }     // one word: a pointer to a zero-size value
type bxByte struct{ B byte }        // one byte: boxed from a static table
type bxZero struct{}                // zero size
type bxFree struct{ A, B, C int64 } // 24 bytes, no pointer
type bxFreeStr struct {
	S string
	N int64
} // a string reaches no container
type bxNil struct {
	P *int
	M map[string]any
	S []any
	I any
}
type bxM interface{ bxM() }

func (bxTwo) bxM() {}

// The layout self-check: the data word boxWord reads is the one the
// reflect package reports (Value.InterfaceData, deprecated and used here only to
// check the assumption of boxid.go), is shared by copies of an interface, is the
// pointer itself for a pointer, and differs between two boxes. It fails loudly
// if the layout of interface values ever changes on a Go version or
// architecture.
func TestR116budgetboxLayoutSelfCheck(t *testing.T) {
	t.Logf("GOARCH word size %d bytes, eface %d bytes", wordSize, unsafe.Sizeof(any(nil)))
	if unsafe.Sizeof(any(nil)) != 2*wordSize || unsafe.Sizeof(bxM(nil)) != 2*wordSize {
		t.Fatalf("an interface value is %d / %d bytes, the layout assumption is two words (%d)", unsafe.Sizeof(any(nil)), unsafe.Sizeof(bxM(nil)), 2*wordSize)
	}
	if wordSize != int(unsafe.Sizeof(uintptr(0))) {
		t.Fatalf("wordSize %d != uintptr size %d", wordSize, unsafe.Sizeof(uintptr(0)))
	}
	x1, x2 := 1, 2
	values := []any{
		bxTwo{A: &x1, B: &x2}, bxTwo{A: "s", B: 4}, [3]any{1, 2, 3}, [2]map[string]any{{"k": 1}, {"k": 2}},
		bxFree{1, 2, 3}, bxNil{}, struct{ A, B, C, D, E any }{1, 2, 3, 4, 5}, [40]*int{&x1}, bxFreeStr{"a", 1},
	}
	for _, v := range values {
		a := v      // one box
		b := a      // the interface copied: the same box
		c := any(v) // (e) the same dynamic value converted again: a new box
		_ = c
		e := a // via another variable
		id := func(x any) uintptr {
			//nolint:staticcheck // SA1019: test-only use, to check the layout assumption of boxid.go
			return reflect.ValueOf(&x).Elem().InterfaceData()[1]
		}
		if got, want := boxWord(a), id(a); got != want {
			t.Errorf("%T: boxWord %#x, InterfaceData %#x: the interface layout assumption is broken", v, got, want)
		}
		if boxWord(a) != boxWord(b) || boxWord(a) != boxWord(e) {
			t.Errorf("%T: copies of one interface give different words", v)
		}
		if boxWord(a) == 0 {
			t.Errorf("%T: zero data word", v)
		}
	}
	// control by pointer equality, independent of the word: a pointer is stored in
	// the data word as it is
	p := &x1
	if got := boxWord(any(p)); got != reflect.ValueOf(p).Pointer() {
		t.Errorf("a pointer in an interface: word %#x, pointer %#x", got, reflect.ValueOf(p).Pointer())
	}
	// the data word moves with the box, not the variable: two boxes of equal content differ
	v := bxTwo{A: &x1, B: &x2}
	first, second := any(v), any(v)
	if boxWord(first) == boxWord(second) {
		t.Errorf("two conversions of one value share a box")
	}
	// a non-empty interface: the data word is at the same place and survives the
	// conversion to the empty one
	var m bxM = bxTwo{A: &x1, B: &x2}
	var viaM any = m
	//nolint:staticcheck // SA1019: test-only use, to check the layout assumption of boxid.go
	if got, want := boxWord(viaM), reflect.ValueOf(&m).Elem().InterfaceData()[1]; got != want {
		t.Errorf("iface: data word %#x after conversion to eface, %#x in the iface", got, want)
	}
	rv := reflect.ValueOf(&m).Elem()
	if rv.Kind() != reflect.Interface {
		t.Fatalf("kind %v", rv.Kind())
	}
	if x, ref, ok := boxIdentityOf(rv); !ok || boxWord(x) != ref.ptr || ref.ptr != boxWord(viaM) {
		t.Errorf("boxIdentityOf an iface value: ok=%v ref=%v, want the word of the box %#x", ok, ref, boxWord(viaM))
	}
	// the word read through a reflect.Value of interface kind is the box's: the
	// same box in two slots of a struct, a slice and a map
	box := any(bxTwo{A: &x1, B: &x2})
	holder := struct{ A, B any }{box, box}
	hv := reflect.ValueOf(holder)
	_, r1, ok1 := boxIdentityOf(hv.Field(0))
	_, r2, ok2 := boxIdentityOf(hv.Field(1))
	if !ok1 || !ok2 || r1 != r2 {
		t.Errorf("the same box in two fields: %v %v ok=%v %v", r1, r2, ok1, ok2)
	}
	sv := reflect.ValueOf([]any{box, box})
	_, r3, _ := boxIdentityOf(sv.Index(1))
	mv := reflect.ValueOf(map[string]any{"k": box})
	_, r4, _ := boxIdentityOf(mv.MapIndex(reflect.ValueOf("k")))
	if r1 != r3 || r1 != r4 {
		t.Errorf("the same box read from a field, a slice and a map: %v %v %v", r1, r3, r4)
	}
}

// The soundness rules of boxIdentity, one case each.
func TestR116budgetboxIdentityRules(t *testing.T) {
	x := 1
	tbl := []struct {
		name string
		v    any
		ok   bool
	}{
		{"struct with pointers, more than a word", bxTwo{A: &x, B: 1}, true},
		{"array of maps", [2]map[string]any{{"k": 1}, {"k": 2}}, true},
		{"array of interfaces", [3]any{1, 2, 3}, true},
		{"(a) pointer", &bxTwo{A: 1}, false},
		{"(a) map", map[string]any{"a": 1}, false},
		{"(a) slice", []any{1, 2}, false},
		{"(a) string", "a long enough string to be boxed somewhere", false},
		{"(a) int", int64(1) << 40, false},
		{"(a) func", func() {}, false},
		{"(b) zero-size struct", bxZero{}, false},
		{"(b) zero-size array", [0]*int{}, false},
		{"(c) pointer-shaped struct (stored in the word)", bxPtr{&x}, false},
		{"(c) array of one pointer", [1]*int{&x}, false},
		{"(c) byte-sized struct", bxByte{7}, false},
		{"(c) one word holding a pointer to a zero-size value", bxZP{new(struct{})}, false},
		{"(c) one-word struct of an interface-free scalar", struct{ N uintptr }{9}, false},
		{"(d) pointer-free, 24 bytes", bxFree{1, 2, 3}, false},
		{"(d) pointer-free array", [64]int64{3: 7}, false},
		{"(d) string and a scalar (a string reaches no container)", bxFreeStr{"a", 1}, false},
		{"(f) every pointer, map, slice and interface nil (a zero value)", bxNil{}, false},
		{"(f) a nil array of pointers", [3]*int{}, false},
		{"(f) a live one: a non-nil interface field", bxNil{I: 5}, true},
		{"(f) a live one: a non-empty slice", bxNil{S: []any{1}}, true},
		{"(f) an empty slice and an empty map are not live", bxNil{S: []any{}, M: map[string]any{}}, false},
		{"(f) a live one: a non-nil map", bxNil{M: map[string]any{"a": 1}}, true},
		{"(f) a live one: a pointer", bxNil{P: &x}, true},
		{"nil interface", nil, false},
	}
	for _, c := range tbl {
		ref, ok := boxIdentity(c.v)
		if ok != c.ok {
			t.Errorf("%s: identity ok=%v, want %v", c.name, ok, c.ok)
		}
		if ok && (ref.ptr == 0 || ref.typ != reflect.TypeOf(c.v)) {
			t.Errorf("%s: ref %+v", c.name, ref)
		}
	}
	// (e) the same box seen through two interface values is one identity; two
	// separate boxes of equal content are two
	a := any(bxTwo{A: &x, B: 1})
	b := a
	r1, _ := boxIdentity(a)
	r2, _ := boxIdentity(b)
	if r1 != r2 {
		t.Errorf("(e) one box, two interface values: %v != %v", r1, r2)
	}
	c := any(bxTwo{A: &x, B: 1})
	r3, _ := boxIdentity(c)
	if r1 == r3 {
		t.Errorf("(e) two boxes of equal content share an identity")
	}
	// the type is part of the identity: a struct and an array that start at one
	// address are two
	if (Ref{ptr: 1, typ: reflect.TypeOf(bxTwo{})}) == (Ref{ptr: 1, typ: reflect.TypeOf([2]any{})}) {
		t.Errorf("identity ignores the type")
	}
}

// A static (compile-time constant) box is shared by every conversion at its
// source line, and the zero value of a type has one box: the reason of rule
// (f). The rule keeps them out; the test shows the premise holds on this
// toolchain (a premise that stops holding is harmless: the rule is then
// merely cautious).
func TestR116budgetboxConstantBoxesPremise(t *testing.T) {
	s := make([]any, 3)
	for i := range s {
		s[i] = bxNil{}
	}
	t.Logf("zero values of a type with pointers share a box: %v (words %#x %#x)", boxWord(s[0]) == boxWord(s[1]), boxWord(s[0]), boxWord(s[1]))
	if _, ok := boxIdentity(s[0]); ok {
		t.Errorf("a zero value has an identity")
	}
}

// The walks: a ladder of boxed values of every kind (a Go-built "level k =
// {a: below, b: below}" with struct and array VALUES) is rejected after bounded
// work by CountJSON, whatever its depth. At the production limit.
type bxLadderRung struct{ A, B any }
type bxLadderArr [3]any
type bxLadderM struct{ A, B bxM }

func (bxLadderM) bxM() {}

func bxBuildLadder(kind string, depth int) any {
	var cur any = "leaf"
	for i := 0; i < depth; i++ {
		switch kind {
		case "struct":
			cur = bxLadderRung{cur, cur}
		case "array":
			cur = bxLadderArr{cur, cur, cur}
		case "iface": // the box sits in a non-empty interface
			var m bxM
			if mm, ok := cur.(bxM); ok {
				m = mm
			} else {
				m = bxLadderM{}
			}
			cur = bxLadderM{m, m}
		case "ptrs": // two different pointers to interface variables that hold one box
			a, b := cur, cur
			cur = struct{ P, Q *any }{&a, &b}
		case "mapped": // boxes held as map values
			cur = bxLadderRung{map[string]any{"k": cur}, map[string]any{"k": cur}}
		case "slice": // boxes held as slice elements
			cur = [2]any{[]any{cur}, []any{cur}}
		}
	}
	return cur
}

func TestR116budgetboxLadderRejectedAfterBoundedWork(t *testing.T) {
	// a small limit for the kinds (the model runs the same at 1 to 1,000), the production
	// limit once
	defer SetStepBoundForTest(3 * WorkLimit)()
	if b := NewBudget(WorkLimit); !b.CountJSON(bxBuildLadder("struct", 64)) || b.Total() > 2*WorkLimit {
		t.Errorf("production limit: struct ladder of depth 64: not rejected, or %d units of work", b.Total())
	}
	defer SetWorkLimitForTest(50_000)()
	for _, kind := range []string{"struct", "array", "iface", "ptrs", "mapped", "slice"} {
		for _, depth := range []int{17, 64, 200} {
			b := NewBudget(WorkLimit)
			if !b.CountJSON(bxBuildLadder(kind, depth)) {
				t.Errorf("%s ladder of depth %d was accepted", kind, depth)
				continue
			}
			if b.Total() > 2*b.Limit()+100000 {
				t.Errorf("%s ladder of depth %d: %d units of work before the rejection (limit %d)", kind, depth, b.Total(), b.Limit())
			}
		}
	}
}

// The same at a small limit, through Check: a pure check is linear in the
// distinct boxes (its done memo), not exponential.
func TestR116budgetboxCheckIsLinearInDistinctBoxes(t *testing.T) {
	defer SetStepBoundForTest(1 << 20)()
	for _, kind := range []string{"struct", "array", "iface", "ptrs", "mapped", "slice"} {
		v := bxBuildLadder(kind, 200)
		func() {
			// the step bound turns a walk that does not end into a panic
			defer func() {
				if r := recover(); r != nil {
					if !IsStepBound(r) {
						panic(r)
					}
					t.Errorf("%s ladder of depth 200: Check passed the step bound (not linear in the distinct boxes)", kind)
				}
			}()
			w := cycleWalk{path: New(), done: map[Ref]struct{}{}, json: true, bound: int(stepBound.Load())}
			if w.walk(reflect.ValueOf(v)) {
				t.Errorf("%s: %v", kind, w.err)
			}
			if w.steps > 200*60 {
				t.Errorf("%s ladder of depth 200: Check took %d steps (linear is about 200 times a constant)", kind, w.steps)
			}
			if err := Check(v); err != nil {
				t.Errorf("%s: Check: %v", kind, err)
			}
		}()
	}
}

// A plain tree of boxed values is never rejected, at any size: boxes of every
// kind and size class, 5 million byte-sized and pointer-free ones in one slice
// included (they have no identity), and the zero-value boxes of a type with
// pointers (one shared box, no identity), and distinct live ones (one box
// each).
func TestR116budgetboxPlainTreesOfBoxesNeverRejected(t *testing.T) {
	n := 5_000_000
	if r111gRace {
		n = 600_000
	}
	cases := map[string]func(i int) any{
		"byte-sized":                             func(i int) any { return bxByte{byte(i)} },
		"one-word pointer":                       func(i int) any { return bxPtr{new(int)} },
		"zero-size":                              func(i int) any { return bxZero{} },
		"one word, pointer to a zero-size value": func(i int) any { return bxZP{new(struct{})} },
		"pointer-free constant":                  func(i int) any { return bxFree{1, 2, 3} },
		"pointer-free constant 128":              func(i int) any { return [16]int64{1, 2, 3} },
		"pointer-free 24":                        func(i int) any { return bxFree{int64(i), 2, 3} },
		"pointer-free array":                     func(i int) any { return [4]int64{int64(i)} },
		"string and scalar":                      func(i int) any { return bxFreeStr{"a", int64(i)} },
		"zero value":                             func(i int) any { return bxNil{} },
		"distinct live":                          func(i int) any { return bxTwo{A: i, B: "s"} },
	}
	for name, mk := range cases {
		m := n
		switch name {
		case "distinct live", "one-word pointer": // a heap box (a pointer) and a recorded identity each
			m = n / 5
		}
		s := make([]any, m)
		for i := range s {
			s[i] = mk(i)
		}
		b := NewBudget(WorkLimit)
		if b.CountJSON(s) {
			t.Errorf("%s: a plain slice of %d boxed values was rejected (repeated %d of %d units)", name, m, b.Repeated(), b.Total())
		}
		if b.Reentered() {
			t.Errorf("%s: the budget re-entered a container of a plain tree", name)
		}
	}
}

// Boxes behind a second interface, as map values and slice elements, a
// non-empty interface: the same box twice is a re-entry; distinct boxes are not.
func TestR116budgetboxSharedBoxesAreReEntries(t *testing.T) {
	defer SetWorkLimitForTest(100)()
	x := 1
	box := bxTwo{A: "a", B: "text"}
	one := any(box) // one box, copied into every place below
	var viaM bxM = bxTwo{A: "a", B: "text"}
	for name, v := range map[string][]any{
		"slice elements":      {one, one},
		"two slots of one":    {struct{ A, B any }{one, one}},
		"map values":          {map[string]any{"a": one, "b": one}},
		"behind a pointer":    {func() any { i := one; return struct{ P, Q *any }{&i, &i} }()},
		"behind two pointers": {func() any { i, j := one, one; return struct{ P, Q *any }{&i, &j} }()},
		"non-empty iface":     {struct{ A, B bxM }{viaM, viaM}},
		"pointers to copies":  {func() any { i, j := any(box), any(box); return struct{ P, Q *any }{&i, &j} }()},
	} {
		same := name != "pointers to copies" // two conversions of one value: two boxes
		b := NewBudget(WorkLimit)
		b.Work(10) // past the probe (1 at a limit of 100)
		b.CountJSON(v)
		if got := b.Reentered(); got != same {
			t.Errorf("%s: re-entered=%v, want %v", name, got, same)
		}
	}
	// the work inside the box is the repeated work: a box of 150 units met twice at limit 100
	big := make([]any, 150)
	for i := range big {
		big[i] = i
	}
	wide := bxTwo{A: big, B: &x}
	b := NewBudget(WorkLimit)
	if !b.CountJSON([]any{wide, wide}) {
		t.Errorf("the same box with 150 units inside met twice at a limit of 100 was not rejected (repeated %d)", b.Repeated())
	}
	b = NewBudget(WorkLimit)
	wide2 := bxTwo{A: big, B: &x} // another box over the same slice: the slice is met twice, that is the re-entry
	if !b.CountJSON([]any{wide, wide2}) {
		t.Errorf("two boxes over one slice of 150 values: not rejected (repeated %d)", b.Repeated())
	}
	// two distinct boxes with distinct contents are a plain tree
	big2 := make([]any, 150)
	b = NewBudget(WorkLimit)
	if b.CountJSON([]any{bxTwo{A: big, B: &x}, bxTwo{A: big2, B: &x}}) {
		t.Errorf("a plain tree of two boxes was rejected")
	}
}

// A box with an unexported field in the way has no identity (Interface is not
// allowed on it) and is walked as before: the same bound as without the rule.
func TestR116budgetboxUnexportedFieldHasNoIdentity(t *testing.T) {
	type hold struct {
		hidden any
		X      any
	}
	x := 1
	box := any(bxTwo{A: &x, B: 2})
	v := reflect.ValueOf(hold{hidden: box, X: box})
	if _, _, ok := boxIdentityOf(v.Field(0)); ok {
		t.Errorf("an unexported field gave an identity")
	}
	if _, _, ok := boxIdentityOf(v.Field(1)); !ok {
		t.Errorf("an exported field gave none")
	}
}

// Enter(any) takes a box root; the budget keeps the interface values of the
// identities it recorded (the address must not be reused while it is remembered).
func TestR116budgetboxEnterRootAndKeep(t *testing.T) {
	defer SetWorkLimitForTest(1)()
	x := 1
	box := any(bxTwo{A: &x, B: 2})
	b := NewBudget(WorkLimit)
	b.Work(5) // past the probe
	t1 := b.Enter(box)
	b.Leave(t1)
	t2 := b.Enter(box)
	if !t2.revisit || !b.Reentered() {
		t.Errorf("the same box entered twice is not a re-entry")
	}
	b.Leave(t2)
	if len(b.boxes) != 2 {
		t.Errorf("kept %d boxes, want 2", len(b.boxes))
	}
	// temporary boxes (a fresh conversion each time) are never mistaken for one
	// another even when the allocator reuses their memory: the budget keeps them
	b = NewBudget(WorkLimit)
	b.Work(10)
	for i := 0; i < 10000; i++ {
		tok := b.Enter(bxTwo{A: &x, B: i})
		b.Leave(tok)
	}
	if b.Reentered() {
		t.Errorf("10,000 distinct temporary boxes were taken for one")
	}
}

type bxEmbed struct {
	Pad [3]int64
	In  bxNil
}
type bxFn struct {
	F func()
	C chan int
	X [2]int64
}

// Rule (f) on the box's own fields: an embedded struct, an array element, a
// func and a chan count as live; a string never makes a box live.
func TestR116budgetboxRuleFNested(t *testing.T) {
	x := 1
	f := func() {}
	tbl := []struct {
		name string
		v    any
		ok   bool
	}{
		{"embedded struct with a live field", bxEmbed{In: bxNil{P: &x}}, true},
		{"embedded struct with a nil-only field", bxEmbed{}, false},
		{"embedded struct with an empty non-nil slice", bxEmbed{In: bxNil{S: []any{}}}, false},
		{"array element live", [3]*int{2: &x}, true},
		{"func live", bxFn{F: f}, true},
		{"chan live", bxFn{C: make(chan int)}, true},
		{"func and chan nil", bxFn{}, false},
	}
	for _, c := range tbl {
		if _, ok := boxIdentity(c.v); ok != c.ok {
			t.Errorf("%s: ok=%v want %v", c.name, ok, c.ok)
		}
	}
}

// The stated residual of rule (f): a constant composite with a live (non-nil
// pointer) field converted at one source line is one shared read-only box.
// They ARE one box: the ordinary rule applies. The test records what happens
// with N of them in a plain slice (logged for the change request).
var bxStaticTarget = 1

func TestR116budgetboxStaticConstantCompositeResidual(t *testing.T) {
	n := 5_000_000
	if r111gRace {
		n = 600_000
	}
	s := make([]any, n)
	for i := range s {
		s[i] = bxTwo{A: &bxStaticTarget, B: 1}
	}
	same := boxWord(s[0]) == boxWord(s[n-1])
	b := NewBudget(WorkLimit)
	rejected := b.CountJSON(s)
	t.Logf("n=%d one shared box=%v rejected=%v reentered=%v repeated=%d total=%d", n, same, rejected, b.Reentered(), b.Repeated(), b.Total())
}

// The per-type cache costs no allocation on the hot path: identity of a box
// (warm cache) allocates nothing, for a box with and without an identity.
func TestR116budgetboxIdentityDoesNotAllocate(t *testing.T) {
	x := 1
	live := any(bxTwo{A: &x, B: 1})
	zero := any(bxNil{})
	free := any(bxFree{1, 2, 3})
	for name, v := range map[string]any{"live": live, "zero value": zero, "pointer-free": free} {
		boxIdentity(v) // warm the per-type cache
		if n := testing.AllocsPerRun(200, func() { boxIdentity(v) }); n != 0 {
			t.Errorf("%s: boxIdentity allocates %v per call", name, n)
		}
	}
	rv := reflect.ValueOf(&struct{ A any }{live}).Elem().Field(0)
	if n := testing.AllocsPerRun(200, func() { boxIdentityOf(rv) }); n != 0 {
		t.Errorf("boxIdentityOf allocates %v per call", n)
	}
}

// The Budget keeps the interface values whose box identity it recorded: a
// temporary box (a value converted to an interface for one call) that was
// freed could have its address reused by the next one, and the second would
// look like a re-entry of the first. Many short-lived boxes, with a collection
// in between, are never a re-entry.
func TestR116budgetboxKeepAliveNoFalseReentry(t *testing.T) {
	b := NewBudget(1)
	b.Work(10) // past the probe: every entry is recorded from here
	holder := &struct{ A any }{}
	for i := 0; i < 3000; i++ {
		x := i
		tok := b.Enter(bxTwo{A: &x, B: i}) // a temporary box
		b.Leave(tok)
		holder.A = bxTwo{A: &x, B: -i} // and one behind an interface field
		tok = b.EnterBox(reflect.ValueOf(holder).Elem().Field(0))
		b.Leave(tok)
		holder.A = nil
		if i%8 == 0 {
			runtime.GC()
		}
		b.Work(1)
	}
	if b.Reentered() {
		t.Errorf("a temporary box that was freed and its address reused is a re-entry (repeated %d of %d)", b.Repeated(), b.Total())
	}
}
