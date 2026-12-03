package adversarial

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"sort"
	"testing"
)

// Tests of the recipe language and its spec (round 116): the model is only as
// good as these.

// Shared(r) and Unshared(r) are the same JSON, and Unshared shares no container.
func TestR116budgetmodelRecipeSharedAndUnsharedAreTheSameJSON(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	refs := 0
	for i := 0; i < 3000; i++ {
		r := RandomRecipe(rng, 30, ClassMarshal, nil, 0, DefaultWeights)
		a, errA := json.Marshal(Shared(r))
		b, errB := json.Marshal(Unshared(r))
		if errA != nil || errB != nil {
			t.Fatalf("%s: %v %v", r, errA, errB)
		}
		if string(a) != string(b) {
			t.Fatalf("%s:\n shared   %.200s\n unshared %.200s", r, a, b)
		}
		if HasRef(r) {
			refs++
		}
		if ids := r116containers(reflect.ValueOf(Unshared(r))); ids.dup {
			t.Fatalf("%s: Unshared holds a container twice", r)
		}
	}
	if refs < 900 {
		t.Errorf("only %d of 3000 random recipes share anything", refs)
	}
}

type r116ids struct {
	seen map[[2]uintptr]bool
	dup  bool
}

// r116containers records the maps, slices and pointers (with size) of v.
func r116containers(v reflect.Value) *r116ids {
	ids := &r116ids{seen: map[[2]uintptr]bool{}}
	var rec func(v reflect.Value)
	rec = func(v reflect.Value) {
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				rec(v.Elem())
			}
		case reflect.Pointer, reflect.Map, reflect.Slice:
			if v.IsNil() || (v.Kind() != reflect.Pointer && v.Len() == 0) || (v.Kind() != reflect.Map && v.Type().Elem().Size() == 0) {
				return
			}
			key := [2]uintptr{v.Pointer(), uintptr(v.Kind())}
			if ids.seen[key] {
				ids.dup = true
				return
			}
			ids.seen[key] = true
			switch v.Kind() {
			case reflect.Pointer:
				rec(v.Elem())
			case reflect.Map:
				for it := v.MapRange(); it.Next(); {
					rec(it.Value())
				}
			default:
				for i := 0; i < v.Len(); i++ {
					rec(v.Index(i))
				}
			}
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				rec(v.Index(i))
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				rec(v.Field(i))
			}
		}
	}
	rec(v)
	return ids
}

// reference is a second, value-level implementation of the spec for JSON-like
// values (maps with at most nine keys, slices, strings, numbers): it walks the
// built Shared value, tells containers apart by address, and counts the units
// of the expansion by plain recursion.
type r116reference struct {
	w       Weights
	entered map[[2]uintptr]bool
	shared  int
}

func (x *r116reference) units(v reflect.Value) int {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return 1
		}
		return x.units(v.Elem())
	case reflect.String:
		return 1 + x.w.text(v.Len())
	case reflect.Map:
		u := 1
		for it := v.MapRange(); it.Next(); {
			u += x.w.text(len(it.Key().String())) + x.units(it.Value())
		}
		return u
	case reflect.Slice:
		if v.IsNil() {
			return 1
		}
		u := 1
		for i := 0; i < v.Len(); i++ {
			u += x.units(v.Index(i))
		}
		return u
	}
	return 1
}

func (x *r116reference) walk(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			x.walk(v.Elem())
		}
	case reflect.Map, reflect.Slice:
		if v.IsNil() || v.Len() == 0 {
			return
		}
		key := [2]uintptr{v.Pointer(), uintptr(v.Kind())}
		if x.entered[key] {
			x.shared += x.units(v)
			return
		}
		x.entered[key] = true
		if v.Kind() == reflect.Slice {
			for i := 0; i < v.Len(); i++ {
				x.walk(v.Index(i))
			}
			return
		}
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
		for _, k := range keys {
			x.walk(v.MapIndex(k))
		}
	}
}

// Units and SharedUnits of the spec agree with the reference walker over the
// built value, for JSON-like recipes: the spec is about the recipe, the
// reference about the value, and nothing else is shared between them.
func TestR116budgetmodelSpecMatchesAValueLevelReference(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	checked := 0
	for i := 0; i < 6000; i++ {
		r := RandomRecipe(rng, 25, ClassJSON, nil, 0, DefaultWeights)
		wide := false
		for _, n := range r.nodes {
			if n.K == RkMap && len(n.Kids) > 9 {
				wide = true
			}
		}
		if wide || Units(r, DefaultWeights) > 3000 {
			continue
		}
		v := Shared(r)
		x := &r116reference{w: DefaultWeights, entered: map[[2]uintptr]bool{}}
		if got, want := x.units(reflect.ValueOf(v)), Units(r, DefaultWeights); got != want {
			t.Fatalf("%s: reference Units %d, spec %d", r, got, want)
		}
		x.walk(reflect.ValueOf(v))
		if want := SharedUnits(r, DefaultWeights); x.shared != want {
			t.Fatalf("%s: reference SharedUnits %d, spec %d", r, x.shared, want)
		}
		checked++
	}
	if checked < 3000 {
		t.Errorf("only %d recipes checked", checked)
	}
}

// The spec on hand-made recipes with known answers.
func TestR116budgetmodelSpecKnownAnswers(t *testing.T) {
	w := DefaultWeights
	str := func() *RNode { return RNN(RkStr, 5) } // 4,096 bytes: 1 + 64 units
	inner := RN(RkMap, str())                     // 1 + 65 + key (2 bytes: 0)
	r := NewRecipe(RN(RkSlice, inner, RRef(inner), RRef(inner)))
	if u, s := Units(r, w), SharedUnits(r, w); u != 1+3*66 || s != 2*66 {
		t.Errorf("three copies: Units %d SharedUnits %d, want %d and %d", u, s, 1+3*66, 2*66)
	}
	un := NewRecipe(RN(RkSlice, RN(RkMap, str()), RN(RkMap, str())))
	if s := SharedUnits(un, w); s != 0 || HasRef(un) {
		t.Errorf("two distinct copies: SharedUnits %d HasRef %v", s, HasRef(un))
	}
	// prefix windows of one backing array are one container, a window that starts
	// elsewhere is another
	back := RN(RkBacking, str(), str(), str())
	pre := NewRecipe(RN(RkSlice, back, RWin(back, 0, 2, false), RWin(back, 1, 3, true)))
	// the window [0:2] re-enters the backing (3 strings: 1 + 3*65 units) after its first
	// entry, [0:2] is 1 + 2*65 = 131 units; the window [1:3] starts elsewhere: a new container
	if s := SharedUnits(pre, w); s != 131 {
		t.Errorf("windows: SharedUnits %d, want 131", s)
	}
	// a zero-size pointer is not a container
	z := RN(RkZeroPtr)
	zr := NewRecipe(RN(RkSlice, z, RRef(z), RRef(z)))
	if s := SharedUnits(zr, w); s != 0 {
		t.Errorf("zero-size pointers shared: SharedUnits %d", s)
	}
	// a boxed value is a container (identity of boxed values): the box met twice
	// is a re-entry of everything in it
	box := RN(RkEmbedPtr, RN(RkMap, str()))
	br := NewRecipe(RN(RkSlice, box, RRef(box)))
	if s := SharedUnits(br, w); s != 1+66+1 {
		t.Errorf("boxed: SharedUnits %d, want %d", s, 1+66+1)
	}
	// a box with nothing live in it (a zero value: the compiler shares one box) is not a container
	nb := RN(RkBoxNil)
	nr := NewRecipe(RN(RkSlice, nb, RRef(nb), RRef(nb)))
	if s := SharedUnits(nr, w); s != 0 {
		t.Errorf("zero-value boxes shared: SharedUnits %d, want 0", s)
	}
	// a box holding only a nil interface is not live either; one holding a string is
	for _, c := range []struct {
		kid  *RNode
		want int
	}{{RN(RkNull), 0}, {RNN(RkStr, 1), 2}} {
		b := RN(RkBox, c.kid)
		r := NewRecipe(RN(RkSlice, b, RRef(b)))
		if s := SharedUnits(r, w); s != c.want {
			t.Errorf("RkBox holding %v: SharedUnits %d, want %d", c.kid.K, s, c.want)
		}
	}
	// pointer-free values and zero-size values are never containers; a pointer-shaped one
	// is the pointer it holds (the struct and the pointer are counted before it is entered: 3 units, 1 inside)
	for k, want := range map[RK]int{RkBoxFree: 0, RkBoxZero: 0, RkBoxSmall: 1} {
		b := RN(k, RNN(RkStr, 1))
		r := NewRecipe(RN(RkSlice, b, RRef(b)))
		if s := SharedUnits(r, w); s != want {
			t.Errorf("%v shared: SharedUnits %d, want %d", k, s, want)
		}
	}
	// the exact units of the new kinds (DefaultWeights: a pointer to an interface is one unit)
	for _, c := range []struct {
		r    *Recipe
		want int
	}{
		{NewRecipe(RN(RkBoxMaps, RNN(RkStr, 1), RNN(RkStr, 1))), 3 + 2},
		{NewRecipe(RN(RkBoxPtrs, RNN(RkStr, 1), RNN(RkStr, 1))), 1 + 2 + 2},
		{NewRecipe(RN(RkBoxNE, RNN(RkStr, 1), RNN(RkStr, 1))), 1 + 2 + 2},
		{NewRecipe(RN(RkBoxNE, RN(RkBoxNE), RNN(RkStr, 1))), 1 + 5 + 2},
		{NewRecipe(RN(RkBoxFree)), 2},
		{NewRecipe(RNN(RkBoxFree, 5)), 65},
		{NewRecipe(RN(RkBoxNil)), 5},
	} {
		if u := Units(c.r, w); u != c.want {
			t.Errorf("%s: Units %d, want %d", c.r, u, c.want)
		}
	}
}
