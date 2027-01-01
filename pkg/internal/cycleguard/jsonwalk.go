package cycleguard

import (
	"encoding"
	"encoding/json"
	"reflect"
)

// CountJSON is the one pre-pass of the budget: where encoding/json is the
// walker (a typed struct, pointer, map or slice reached by json.Marshal) its
// traversal cannot be intercepted, so this function mirrors it and feeds b the
// same pair a walker of ours feeds it: one unit of Work per value json would
// write, Enter / Leave for every container it would enter. It stops as soon as
// b is Exceeded, so its cost is bounded by the limit, and it reports
// b.Exceeded().
//
// It follows encoding/json's rules for what is written: a value with a
// MarshalJSON or MarshalText method counts 1 (its output is its own), a
// []byte counts 1, and the fields of a struct are the ones jsonFields
// resolves (tags, `json:"-"`, the promoted exported fields of embedded
// structs, name conflicts). A cycle or a value nested past MaxDepth counts 1
// (the serializer reports it).
// TestR115budgetJSONPositions checks the agreement: the JSON text of a ladder
// at every field position grows 2^k if and only if CountJSON reports it.
func (b *Budget) CountJSON(v interface{}) bool {
	if b == nil {
		return false
	}
	w := jsonWalk{b: b, on: New()}
	// a struct or array root is a box other calls of the same budget can meet
	// again (a generic walker hands each typed value it finds to its own call)
	defer b.Leave(b.enterBox(v))
	w.walk(reflect.ValueOf(v), false)
	return b.Exceeded()
}

// CountJSONEntered is CountJSON for a caller that has already entered v with
// b (Enter / EnterValue) and counted it (Work(1)): the root is neither entered
// nor counted a second time, or the caller's own entry would make every
// container it counts look like a re-entry (a plain tree would then be
// rejected for its size) and every typed value would weigh one unit more than
// the same value spelled as maps.
func (b *Budget) CountJSONEntered(v interface{}) bool {
	if b == nil {
		return false
	}
	w := jsonWalk{b: b, on: New()}
	w.walk(reflect.ValueOf(v), true)
	return b.Exceeded()
}

// JSONExceeds is CountJSON on a fresh Budget with the given limit.
func JSONExceeds(v interface{}, limit int) bool {
	return NewBudget(limit).CountJSON(v)
}

type jsonWalk struct {
	b  *Budget
	on *Path
	// cuts counts the containers counted as 1 because they are a cycle or
	// nested past MaxDepth: a visit that cut one depends on its path and is
	// not remembered (Budget.Remember).
	cuts int
}

var (
	jsonWalkMarshaler     = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	jsonWalkTextMarshaler = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

func (w *jsonWalk) walk(rv reflect.Value, entered bool) {
	if rv.IsValid() && rv.Kind() == reflect.Interface && !rv.IsNil() {
		// a struct or array value inside is a box this interface may share with
		// another: the identity is taken here, before Elem (the work of the
		// value inside is then counted inside the re-entry)
		tok := w.b.EnterBox(rv)
		defer w.b.Leave(tok)
		if entered { // the root of CountJSONEntered: its own unit is not counted
			w.walk(rv.Elem(), entered)
			return
		}
		if _, ok := w.b.Reuse(tok, MemoCountJSON, w.on.Depth()); ok {
			return
		}
		cuts := w.cuts
		w.walk(rv.Elem(), entered) // the value inside is the one written: one unit, not two
		if w.cuts == cuts {
			w.b.Remember(tok, MemoCountJSON, w.on.Depth(), nil)
		}
		return
	}
	if !entered {
		w.b.Work(1) // the caller of CountJSONEntered has counted the root value itself
	}
	if !rv.IsValid() {
		return
	}
	t := rv.Type()
	if t.Implements(jsonWalkMarshaler) || t.Implements(jsonWalkTextMarshaler) ||
		(rv.CanAddr() && (reflect.PointerTo(t).Implements(jsonWalkMarshaler) || reflect.PointerTo(t).Implements(jsonWalkTextMarshaler))) {
		if rv.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			w.b.WorkBytes(rv.Len()) // json.RawMessage and kin: the text is the bytes
		}
		return
	}
	switch rv.Kind() {
	case reflect.String:
		w.b.WorkBytes(rv.Len())
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if rv.IsNil() || (rv.Kind() != reflect.Pointer && rv.Len() == 0) {
			return
		}
		if rv.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			w.b.WorkBytes(rv.Len())
			return
		}
		ref, err := w.on.EnterValue(rv)
		if err != nil {
			w.cuts++
			return
		}
		defer w.on.Leave(ref)
		if entered {
			w.container(rv)
			return
		}
		tok := w.b.EnterValue(rv)
		defer w.b.Leave(tok)
		depth := w.on.Depth()
		if _, ok := w.b.Reuse(tok, MemoCountJSON, depth); ok {
			return
		}
		cuts := w.cuts
		w.container(rv)
		if w.cuts == cuts {
			w.b.Remember(tok, MemoCountJSON, depth, nil)
		}
	case reflect.Array:
		for i := 0; i < rv.Len() && !w.b.Exceeded(); i++ {
			w.walk(rv.Index(i), false)
		}
	case reflect.Struct:
		// The fields encoding/json writes: its own resolution of tags,
		// promoted fields of embedded structs and name conflicts (jsonFields).
		w.items(rv, jsonItems(t))
	}
}

// container walks what the non-empty pointer, map or slice rv holds.
func (w *jsonWalk) container(rv reflect.Value) {
	switch rv.Kind() {
	case reflect.Pointer:
		w.walk(rv.Elem(), false)
	case reflect.Map:
		for it := rv.MapRange(); it.Next() && !w.b.Exceeded(); {
			if k := it.Key(); k.Kind() == reflect.String {
				w.b.WorkBytes(k.Len())
			}
			w.walk(it.Value(), false)
		}
	case reflect.Slice:
		for i := 0; i < rv.Len() && !w.b.Exceeded(); i++ {
			w.walk(rv.Index(i), false)
		}
	}
}

// items walks the fields encoding/json writes for the struct rv (see
// cycleWalk.walkItems): an embedded pointer is entered once, however many of
// its fields are promoted, so that a value that holds it twice is a re-entry
// and one that holds it once is not.
func (w *jsonWalk) items(rv reflect.Value, items []jsonItem) {
	for _, it := range items {
		if w.b.Exceeded() {
			return
		}
		f := rv.Field(it.first)
		if it.rest == nil {
			w.walk(f, false)
			continue
		}
		if f.Kind() != reflect.Pointer {
			w.items(f, it.sub)
			continue
		}
		if f.IsNil() { // json writes none of its fields
			continue
		}
		ref, err := w.on.EnterValue(f)
		if err != nil {
			w.cuts++
			continue
		}
		tok := w.b.EnterValue(f)
		w.items(f.Elem(), it.sub)
		w.b.Leave(tok)
		w.on.Leave(ref)
	}
}
