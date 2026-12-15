// Package cycleguard is the cycle and depth guard for a recursive walk over a
// value the caller built (map[string]interface{}, []interface{}, a pointer,
// or anything reached through reflect). A self-referencing map, slice or
// pointer sends an unguarded walk into infinite recursion, which Go reports as
// a fatal stack overflow that cannot be recovered; with the guard the walk
// gets an error (or cuts the cycle) instead.
//
// The guard keeps the containers on the current path, so a value that is
// shared twice without forming a cycle is walked twice, as encoding/json
// would write it twice.
package cycleguard

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
)

// MaxDepth bounds the nesting of a walk. A value nested deeper is reported as
// ErrTooDeep instead of being walked (an acyclic chain of a million maps
// would otherwise overflow the stack as well).
const MaxDepth = 10000

// ErrCycle reports a map, slice or pointer that contains itself.
var ErrCycle = errors.New("value contains a reference cycle")

// ErrTooDeep reports a value nested deeper than MaxDepth. It is not a cycle,
// and its text names the cap so a caller that wraps it does not read as one.
var ErrTooDeep = errors.New("value is nested more than 10000 levels deep")

// Ref identifies a map, slice or pointer on the current path. A sub-slice
// shares its parent's first element address, so the address alone would
// report a shorter slice inside its parent as a cycle; the length and the
// type tell them apart (a real cycle repeats all three).
type Ref struct {
	ptr uintptr
	len int
	typ reflect.Type
}

// Path is the set of containers on the current path of one walk. The zero
// value is ready to use. It is not safe for concurrent use.
//
// The path is short in practice (a JSON value nests a few levels), so it is a
// stack searched linearly; only a path longer than smallPath containers gets
// a map as well, which keeps the common walk free of map operations.
type Path struct {
	stack  []Ref
	set    map[Ref]struct{}
	peak   int // the longest the stack has been since Done.Visit reset it
	done   *Done
	copies Copies
}

// Done is the memo of finished containers that belongs to this path: a walk
// that already carries a Path asks it for the memo instead of taking one more
// argument (see Done).
func (p *Path) Done() *Done {
	if p.done == nil {
		p.done = &Done{}
	}
	return p.done
}

// smallPath is the path length up to which Enter scans the stack instead of
// using the set.
const smallPath = 24

// New returns an empty Path.
func New() *Path { return &Path{} }

// Enter marks the map, slice or pointer v as on the current path and returns
// the Ref to hand to Leave when the walk of v is done. Any other value
// (scalars, empty or nil containers, structs) needs no tracking: Enter
// returns a Ref that Leave ignores. err is ErrCycle when v is already on the
// path and ErrTooDeep when the path is MaxDepth long; the returned Ref must
// not be passed to Leave then.
func (p *Path) Enter(v interface{}) (Ref, error) {
	switch v.(type) {
	case nil, string, bool, float64, float32, int, int64, int32, uint, uint64, uint32:
		return Ref{}, nil
	}
	return p.EnterValue(reflect.ValueOf(v))
}

// EnterValue is Enter for a reflect.Value.
func (p *Path) EnterValue(rv reflect.Value) (Ref, error) {
	var ref Ref
	switch rv.Kind() {
	case reflect.Map, reflect.Slice:
		if rv.Len() == 0 {
			return Ref{}, nil
		}
		ref = Ref{ptr: rv.Pointer(), len: rv.Len(), typ: rv.Type()}
	case reflect.Pointer:
		if rv.IsNil() {
			return Ref{}, nil
		}
		ref = Ref{ptr: rv.Pointer(), typ: rv.Type()}
	default:
		return Ref{}, nil
	}
	if p.on(ref) {
		return Ref{}, ErrCycle
	}
	if len(p.stack) >= MaxDepth {
		return Ref{}, ErrTooDeep
	}
	if p.stack == nil {
		p.stack = make([]Ref, 0, 8)
	}
	p.stack = append(p.stack, ref)
	if len(p.stack) > p.peak {
		p.peak = len(p.stack)
	}
	if p.set != nil {
		p.set[ref] = struct{}{}
	} else if len(p.stack) > smallPath {
		p.set = make(map[Ref]struct{}, 2*smallPath)
		for _, r := range p.stack {
			p.set[r] = struct{}{}
		}
	}
	return ref, nil
}

func (p *Path) on(ref Ref) bool {
	if p.set != nil {
		_, on := p.set[ref]
		return on
	}
	for _, r := range p.stack {
		if r == ref {
			return true
		}
	}
	return false
}

// Leave takes the container ref (from a successful Enter) off the path.
func (p *Path) Leave(ref Ref) {
	if ref.typ == nil {
		return
	}
	if n := len(p.stack); n > 0 && p.stack[n-1] == ref {
		p.stack = p.stack[:n-1]
	} else {
		for i := n - 1; i >= 0; i-- {
			if p.stack[i] == ref {
				p.stack = append(p.stack[:i], p.stack[i+1:]...)
				break
			}
		}
	}
	if p.set != nil {
		delete(p.set, ref)
	}
}

// Depth is the number of containers on the current path.
func (p *Path) Depth() int { return len(p.stack) }

// HasCycle reports whether v, as encoding/json would see it, contains a
// container that contains itself or is nested past MaxDepth. It follows maps,
// slices, arrays, pointers, interfaces and the exported fields of structs,
// and skips what encoding/json skips (unexported fields, fields tagged
// `json:"-"`) and what it hands to a marshaler (a value with MarshalJSON or
// MarshalText is a leaf). A container already walked without finding a cycle
// is not walked again, so a value shared many times is cheap. Use it before
// handing a caller's value to code that recurses without a guard of its own.
//
// Trap: true also means "nested past MaxDepth", which is not a cycle (an
// acyclic linked list of 10,001 nodes). A caller that tells its own caller
// the value "contains a reference to itself" must use Check and
// errors.Is(err, ErrCycle) instead; HasCycle is for "do not walk this".
func HasCycle(v interface{}) bool {
	return Check(v) != nil
}

// Check is HasCycle with the reason: ErrCycle when a container contains
// itself, ErrTooDeep when the value is nested past MaxDepth (not a cycle),
// nil otherwise.
func Check(v interface{}) error {
	_, err := check(v, true)
	return err
}

// CheckValidate is Check for a value handed to go-playground/validator's
// Struct, which walks other fields than encoding/json: every exported field
// (and every embedded one) whatever its json tag, not a field tagged
// validate:"-", through pointers and interfaces, and into a slice, array or
// map only where the field's tag says dive. A marshaler is not a leaf there.
// A cycle encoding/json never meets (a `json:"-"` parent pointer) is found,
// and one the validator never follows (a cycle through a slice with no dive)
// is not reported.
func CheckValidate(v interface{}) error {
	if v == nil {
		return nil
	}
	w := cycleWalk{path: New(), done: map[Ref]struct{}{}, tags: true, bound: int(stepBound.Load())}
	rv := reflect.ValueOf(v)
	// Struct on anything but a struct or a pointer to one returns at once.
	if k := rv.Kind(); k != reflect.Struct && k != reflect.Pointer {
		return nil
	}
	if w.walk(rv) {
		return w.err
	}
	return nil
}

// CheckContainers is Check for a walker that reads a value as maps, slices,
// arrays and pointers only and never looks inside a struct (the JSON Schema
// validator: a struct value is a leaf for it). A cycle through a struct field
// is not one it meets, and a map or slice type with its own MarshalJSON is
// walked, not skipped.
func CheckContainers(v interface{}) error {
	if v == nil {
		return nil
	}
	w := cycleWalk{path: New(), done: map[Ref]struct{}{}, plain: true, bound: int(stepBound.Load())}
	if w.walk(reflect.ValueOf(v)) {
		return w.err
	}
	return nil
}

func hasCycle(v interface{}, jsonView bool) bool {
	_, err := check(v, jsonView)
	return err != nil
}

func check(v interface{}, jsonView bool) (bool, error) {
	if v == nil {
		return false, nil
	}
	w := cycleWalk{path: New(), done: map[Ref]struct{}{}, json: jsonView, bound: int(stepBound.Load())}
	if w.walk(reflect.ValueOf(v)) {
		return true, w.err
	}
	return false, nil
}

type cycleWalk struct {
	path *Path
	// pathv is the storage of path for a walk that sets path to &pathv (no
	// separate allocation).
	pathv Path
	done  map[Ref]struct{}
	// json selects the encoding/json view of a struct (exported fields
	// only, marshalers are leaves); otherwise it is the fmt view (every
	// field, Error / String / Format methods are leaves).
	json bool
	// tags selects the view of go-playground/validator: struct fields by
	// their validate tag (not the json one), no marshaler leaves; see
	// CheckValidate. json is false in it.
	tags bool
	// plain selects the view of a walker that follows maps, slices, arrays,
	// pointers and interfaces and takes a struct as a leaf; see
	// CheckContainers.
	plain bool
	// nested is set when the walk entered a container since it was last
	// cleared: the container being walked reads it after its children.
	nested bool
	// err is why the walk stopped: ErrCycle or ErrTooDeep.
	err error
	// cycType is the type of the container whose second visit ended the walk.
	cycType reflect.Type
	// decode selects the view of a decoder: a value with an UnmarshalJSON /
	// UnmarshalText method (on its pointer) is a leaf, a marshaler is not.
	decode bool
	// steps counts calls of walk; a test asserts that a shared DAG is
	// walked in a number of steps linear in its size (the done memo).
	steps int
	// bound is the step bound of the test hook (budget_hook.go): 0 in production.
	bound int
}

// remember records a finished container (the memo is allocated on first use:
// a value with no container worth remembering costs no map).
func (w *cycleWalk) remember(r Ref) {
	if w.done == nil {
		w.done = map[Ref]struct{}{}
	}
	w.done[r] = struct{}{}
}

// smallLeaf is the length up to which a container with no container inside
// it is walked again rather than remembered.
const smallLeaf = 8

var (
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()

	jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()
	textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
	errorType           = reflect.TypeOf((*error)(nil)).Elem()
	stringerType        = reflect.TypeOf((*fmt.Stringer)(nil)).Elem()
	formatterType       = reflect.TypeOf((*fmt.Formatter)(nil)).Elem()
)

// jsonFields returns the index paths of the struct fields encoding/json
// writes for a struct of type t, by its own rules (encoding/json typeFields):
// exported fields not tagged "-", the exported fields of embedded structs
// promoted level by level, and of several fields with one JSON name only the
// dominant one (the shallowest; at equal depth the only tagged one; none when
// that is ambiguous). A shadowed or ambiguous field is not written, so it is
// not walked: a cycle through it is not one encoding/json would meet.
func jsonFields(t reflect.Type) [][]int {
	if f, ok := jsonFieldCache.Load(t); ok {
		return f.([][]int)
	}
	f, _ := jsonFieldCache.LoadOrStore(t, computeJSONFields(t))
	return f.([][]int)
}

var jsonFieldCache sync.Map // reflect.Type -> [][]int

type jsonField struct {
	name   string
	tagged bool
	index  []int
	typ    reflect.Type
}

func computeJSONFields(t reflect.Type) [][]int {
	var current []jsonField
	next := []jsonField{{typ: t}}
	var count, nextCount map[reflect.Type]int
	visited := map[reflect.Type]bool{}
	var fields []jsonField
	for len(next) > 0 {
		current, next = next, current[:0]
		count, nextCount = nextCount, map[reflect.Type]int{}
		for _, f := range current {
			if visited[f.typ] {
				continue
			}
			visited[f.typ] = true
			for i := 0; i < f.typ.NumField(); i++ {
				sf := f.typ.Field(i)
				if sf.Anonymous {
					et := sf.Type
					if et.Kind() == reflect.Pointer {
						et = et.Elem()
					}
					if !sf.IsExported() && et.Kind() != reflect.Struct {
						continue
					}
				} else if !sf.IsExported() {
					continue
				}
				tag := sf.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name := jsontag.Name(tag)
				index := make([]int, len(f.index)+1)
				copy(index, f.index)
				index[len(f.index)] = i
				ft := sf.Type
				if ft.Name() == "" && ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if name != "" || !sf.Anonymous || ft.Kind() != reflect.Struct {
					tagged := name != ""
					if name == "" {
						name = sf.Name
					}
					fields = append(fields, jsonField{name: name, tagged: tagged, index: index, typ: ft})
					if count[f.typ] > 1 {
						// The same struct embedded twice at this level: its
						// fields annihilate each other (two entries).
						fields = append(fields, fields[len(fields)-1])
					}
					continue
				}
				nextCount[ft]++
				if nextCount[ft] == 1 {
					next = append(next, jsonField{name: ft.Name(), index: index, typ: ft})
				}
			}
		}
	}
	sort.Slice(fields, func(i, j int) bool {
		x := fields
		if x[i].name != x[j].name {
			return x[i].name < x[j].name
		}
		if len(x[i].index) != len(x[j].index) {
			return len(x[i].index) < len(x[j].index)
		}
		if x[i].tagged != x[j].tagged {
			return x[i].tagged
		}
		return indexLess(x[i].index, x[j].index)
	})
	var out [][]int
	for i := 0; i < len(fields); {
		j := i + 1
		for j < len(fields) && fields[j].name == fields[i].name {
			j++
		}
		group := fields[i:j]
		if len(group) == 1 || len(group[0].index) != len(group[1].index) || group[0].tagged != group[1].tagged {
			out = append(out, group[0].index)
		}
		i = j
	}
	sort.Slice(out, func(i, j int) bool { return indexLess(out[i], out[j]) })
	return out
}

// jsonItem is a step of the fields encoding/json writes for a struct: a field
// the struct holds itself (rest == nil) or an embedded field with the paths of
// the fields it promotes (rest). Grouping the paths by their first element
// lets a walker enter an embedded pointer once, not once per promoted field.
type jsonItem struct {
	first int
	rest  [][]int
	sub   []jsonItem // rest, grouped: computed once per type
}

var jsonItemCache sync.Map // reflect.Type -> []jsonItem

func jsonItems(t reflect.Type) []jsonItem {
	if v, ok := jsonItemCache.Load(t); ok {
		return v.([]jsonItem)
	}
	out := groupJSONPaths(jsonFields(t))
	jsonItemCache.Store(t, out)
	return out
}

func groupJSONPaths(paths [][]int) []jsonItem {
	var out []jsonItem
	at := map[int]int{}
	for _, p := range paths {
		if len(p) == 1 {
			out = append(out, jsonItem{first: p[0]})
			continue
		}
		i, ok := at[p[0]]
		if !ok {
			i = len(out)
			at[p[0]] = i
			out = append(out, jsonItem{first: p[0], rest: [][]int{}})
		}
		out[i].rest = append(out[i].rest, p[1:])
	}
	for i := range out {
		if out[i].rest != nil {
			out[i].sub = groupJSONPaths(out[i].rest)
		}
	}
	return out
}

func indexLess(a, b []int) bool {
	for k, x := range a {
		if k >= len(b) {
			return false
		}
		if x != b[k] {
			return x < b[k]
		}
	}
	return len(a) < len(b)
}

// validJSONTagName is encoding/json isValidTag: a tag name with other
// leaf reports whether the encoder (json or fmt) hands rv to a method of its
// own instead of walking into it.
func (w *cycleWalk) leaf(rv reflect.Value) bool {
	if !rv.IsValid() || !rv.CanInterface() {
		return false
	}
	t := rv.Type()
	if w.tags || w.plain {
		return false
	}
	if w.decode {
		if t.Kind() == reflect.Pointer {
			return t.Implements(jsonUnmarshalerType) || t.Implements(textUnmarshalerType)
		}
		pt := reflect.PointerTo(t)
		return pt.Implements(jsonUnmarshalerType) || pt.Implements(textUnmarshalerType)
	}
	if w.json {
		if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
			return true
		}
		// encoding/json also calls a pointer-receiver marshaler on an
		// addressable value (a struct reached through a pointer).
		if t.Kind() != reflect.Pointer && rv.CanAddr() {
			pt := reflect.PointerTo(t)
			return pt.Implements(jsonMarshalerType) || pt.Implements(textMarshalerType)
		}
		return false
	}
	return t.Implements(errorType) || t.Implements(stringerType) || t.Implements(formatterType)
}

// walkTagged walks the fields of struct rv the way go-playground/validator
// does.
func (w *cycleWalk) walkTagged(rv reflect.Value) bool {
	t := rv.Type()
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.Anonymous && sf.PkgPath != "" {
			continue
		}
		tag := sf.Tag.Get("validate")
		if tag == "-" {
			continue
		}
		f := rv.Field(i)
		inner := f
		// Bounded: a pointer type that points to itself (type P *P) has
		// no end; such a value is walked as it is and found by the path.
		for n := 0; n < maxPointerChain && (inner.Kind() == reflect.Pointer || inner.Kind() == reflect.Interface); n++ {
			if inner.IsNil() {
				break
			}
			inner = inner.Elem()
		}
		switch inner.Kind() {
		case reflect.Map, reflect.Slice, reflect.Array:
			if !strings.Contains(tag, "dive") {
				continue
			}
		}
		if w.walk(f) {
			return true
		}
	}
	return false
}

// scalarKind reports whether a value of kind k holds no map, slice, pointer
// or interface (it is a number, bool or string).
func scalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128, reflect.String:
		return true
	}
	return false
}

func (w *cycleWalk) walk(rv reflect.Value) bool {
	w.steps++
	if w.bound > 0 && w.steps > w.bound {
		panic(stepBoundPanic{int64(w.steps)})
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return false
		}
		// A struct or array value held by the interface is a box that other
		// interfaces may hold too (boxid.go): a box walked clean is remembered
		// like a container, or a value that holds one box twice at every level
		// is walked once per path.
		if w.plain { // a struct is a leaf there
			return w.walk(rv.Elem())
		}
		ref, _, isBox := BoxIdentity(rv)
		if !isBox {
			return w.walk(rv.Elem())
		}
		if _, ok := w.done[ref]; ok {
			w.nested = true
			return false
		}
		w.nested = false
		if w.walk(rv.Elem()) {
			return true
		}
		w.remember(ref)
		w.nested = true
		return false
	case reflect.Struct:
		// A listed marshaler is looked through where the walk meets it, also
		// in a field the encoder cannot reach (leaf says no for a value that
		// cannot be turned into an interface): the marshaler of the type
		// holding it may read that field.
		if mode := w.throughMarshaler(rv); mode != 0 {
			return w.walkThrough(rv, mode)
		}
		if w.leaf(rv) || w.plain {
			return false
		}
		if w.json {
			return w.walkItems(rv, jsonItems(rv.Type()))
		}
		if w.tags {
			return w.walkTagged(rv)
		}
		for i := 0; i < rv.NumField(); i++ {
			if w.walk(rv.Field(i)) {
				return true
			}
		}
		return false
	case reflect.Array:
		if scalarKind(rv.Type().Elem().Kind()) {
			return false
		}
		for i := 0; i < rv.Len(); i++ {
			if w.walk(rv.Index(i)) {
				return true
			}
		}
		return false
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if w.leaf(rv) && w.throughMarshaler(rv) == 0 {
			return false
		}
		// A container of scalars (a []byte, a []float64 embedding, a
		// map[string]string) holds no reference and cannot be on a cycle:
		// walking its elements one by one costs ~10 ns per element.
		if rv.Kind() != reflect.Pointer && scalarKind(rv.Type().Elem().Kind()) &&
			(!w.json || rv.Kind() != reflect.Map || scalarKind(rv.Type().Key().Kind())) {
			return false
		}
	default:
		return false
	}
	ref, err := w.path.EnterValue(rv)
	if err != nil {
		w.err = err
		w.cycType = rv.Type()
		return true
	}
	if ref.typ == nil {
		return false
	}
	defer w.path.Leave(ref)
	if _, ok := w.done[ref]; ok {
		w.nested = true
		return false
	}
	w.nested = false
	size := 0
	switch rv.Kind() {
	case reflect.Pointer:
		if w.walk(rv.Elem()) {
			return true
		}
	case reflect.Map:
		size = rv.Len()
		iter := rv.MapRange()
		// The encoder writes a map key through its own encoding too: a key
		// that holds a pointer or an interface (map[any]T) is walked.
		keys := w.json && !scalarKind(rv.Type().Key().Kind())
		for iter.Next() {
			if keys && w.walk(iter.Key()) {
				return true
			}
			if w.walk(iter.Value()) {
				return true
			}
		}
	case reflect.Slice:
		size = rv.Len()
		for i := 0; i < rv.Len(); i++ {
			if w.walk(rv.Index(i)) {
				return true
			}
		}
	}
	// Only a container with a container inside it, or a long one, is worth
	// remembering: that is what a value shared many times can make the walk
	// repeat exponentially, while a short list of scalars is cheaper to walk
	// again than to look up.
	if w.nested || size > smallLeaf {
		w.remember(ref)
	}
	w.nested = true
	return false
}

// walkItems walks the fields encoding/json writes for the struct rv. An embedded
// pointer on the way is a container like any other (a cycle can run through
// it, and a value that holds it twice must not be walked twice): it is entered
// on the path once, however many of its fields are promoted, and remembered
// when finished, under a key that names the embedding struct type too (the
// promoted set depends on it).
func (w *cycleWalk) walkItems(rv reflect.Value, items []jsonItem) bool {
	for _, it := range items {
		f := rv.Field(it.first)
		if it.rest == nil {
			if w.walk(f) {
				return true
			}
			continue
		}
		if f.Kind() != reflect.Pointer {
			if w.walkItems(f, it.sub) {
				return true
			}
			continue
		}
		if f.IsNil() { // json writes none of its fields
			continue
		}
		w.steps++
		ref, err := w.path.EnterValue(f)
		if err != nil {
			w.err = err
			w.cycType = f.Type()
			return true
		}
		key := Ref{ptr: ref.ptr, len: -1, typ: rv.Type()}
		if _, ok := w.done[key]; ok {
			w.path.Leave(ref)
			w.nested = true
			continue
		}
		bad := w.walkItems(f.Elem(), it.sub)
		w.path.Leave(ref)
		if bad {
			return true
		}
		w.remember(key)
		w.nested = true
	}
	return false
}

// Sprint is fmt.Sprint for a value the caller built, as the fallback text
// of a value that could not be encoded as JSON. fmt prints a map or slice
// that contains itself without end until the stack overflows, so such a value
// reads "[circular <type>]" instead.
func Sprint(v interface{}) string {
	if _, err := check(v, false); err != nil {
		if errors.Is(err, ErrTooDeep) {
			// Not a cycle as far as the walk could tell: it stopped at
			// MaxDepth. fmt could still not be trusted to end.
			return fmt.Sprintf("[%T nested more than %d levels deep]", v, MaxDepth)
		}
		return fmt.Sprintf("[circular %T]", v)
	}
	return fmt.Sprint(v)
}

// Sprintf is fmt.Sprintf for operands the caller built or a recovered panic
// value: an operand that contains itself (or nests past MaxDepth) is replaced
// by the text Sprint gives it ("[circular <type>]") before fmt sees it, so the
// verb is applied to that text. Every other operand is passed through
// unchanged, so the result is byte-identical to fmt.Sprintf for any value fmt
// can print without end.
func Sprintf(format string, a ...interface{}) string {
	return fmt.Sprintf(format, guardArgs(format, a)...)
}

// Errorf is fmt.Errorf with the operand guard of Sprintf. A %w operand is an
// error and passes through untouched, so wrapping is unchanged.
func Errorf(format string, a ...interface{}) error {
	return fmt.Errorf(format, guardArgs(format, a)...)
}

// Fprintf is fmt.Fprintf with the operand guard of Sprintf.
func Fprintf(w io.Writer, format string, a ...interface{}) (int, error) {
	return fmt.Fprintf(w, format, guardArgs(format, a)...)
}

// guardArgs returns args with every operand that fmt could not print
// replaced by its Sprint text. The slice is copied only when one is. An
// operand of a %T verb is left alone: %T prints the type name and never walks
// the value.
func guardArgs(format string, args []interface{}) []interface{} {
	var typeOnly []bool
	var out []interface{}
	for i, v := range args {
		if !mayNest(v) {
			continue
		}
		if typeOnly == nil {
			typeOnly = typeOnlyOperands(format, len(args))
		}
		if typeOnly[i] {
			continue
		}
		if _, err := check(v, false); err == nil {
			continue
		}
		if out == nil {
			out = append([]interface{}(nil), args...)
		}
		out[i] = Sprint(v)
	}
	if out == nil {
		return args
	}
	return out
}

// typeOnlyOperands reports, for each of n operands, whether the format prints
// it with %T only. It follows fmt's own operand numbering: flags, an explicit
// [n] index before the width, the precision or the verb, and a * width or
// precision that takes an operand of its own. A format it cannot follow (a
// malformed index) counts every operand as printed in full.
func typeOnlyOperands(format string, n int) []bool {
	res := make([]bool, n)
	seen := make([]bool, n) // operand used by a verb other than %T, or as a * width
	arg := 0
	use := func(typeOnly bool) {
		if arg >= 0 && arg < n {
			if typeOnly {
				res[arg] = true
			} else {
				seen[arg] = true
			}
		}
		arg++
	}
	// index parses an explicit [n] at i. had reports whether one was there.
	index := func(i int) (next int, had, ok bool) {
		if i >= len(format) || format[i] != '[' {
			return i, false, true
		}
		end := strings.IndexByte(format[i:], ']')
		if end < 0 {
			return i, false, false
		}
		k, err := strconv.Atoi(format[i+1 : i+end])
		if err != nil || k < 1 || k > n {
			// fmt keeps its operand number on a bad index and prints
			// %!v(BADINDEX); counting every operand as printed is safe.
			return i, false, false
		}
		arg = k - 1
		return i + end + 1, true, true
	}
	allSeen := func() []bool { return make([]bool, n) }
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		for i < len(format) && strings.IndexByte("+-# 0", format[i]) >= 0 {
			i++
		}
		var ok, afterIndex bool
		// badIndex: fmt prints %!v(BADINDEX) and takes no operand ("%[1]5d",
		// "%[1].2d": an index directly before a width or precision).
		badIndex := false
		if i, afterIndex, ok = index(i); !ok {
			return allSeen()
		}
		if i < len(format) && format[i] == '*' {
			use(false)
			i++
			afterIndex = false
		} else {
			start := i
			for i < len(format) && format[i] >= '0' && format[i] <= '9' {
				i++
			}
			if afterIndex && i > start {
				badIndex = true
			}
		}
		if i < len(format) && format[i] == '.' {
			i++
			if afterIndex {
				badIndex = true
			}
			if i, afterIndex, ok = index(i); !ok {
				return allSeen()
			}
			if i < len(format) && format[i] == '*' {
				use(false)
				i++
				afterIndex = false
			} else {
				for i < len(format) && format[i] >= '0' && format[i] <= '9' {
					i++
				}
			}
		}
		// fmt reads a second index (before the verb) only when no index
		// directly precedes: "%[1][2]d" takes '[' as the verb.
		if !afterIndex {
			if i, _, ok = index(i); !ok {
				return allSeen()
			}
		}
		if i >= len(format) {
			break
		}
		if format[i] == '%' || badIndex {
			continue
		}
		use(format[i] == 'T')
	}
	for i := range res {
		res[i] = res[i] && !seen[i]
	}
	return res
}

// mayNest reports whether v can hold a map, slice, array, pointer or
// interface that fmt would follow. Scalars, strings and errors (fmt hands an
// error to its Error method, which Sprint also treats as the end of the walk)
// cannot.
func mayNest(v interface{}) bool {
	switch v.(type) {
	case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr,
		float32, float64, complex64, complex128, error:
		return false
	}
	return true
}

// maxPointerChain bounds the dereference loop over a caller-provided type.
const maxPointerChain = 1000

// selfPointerTypes caches HasSelfPointerType by type.
var selfPointerTypes sync.Map

// HasSelfPointerType reports whether t is, or holds in an exported field, an
// element or a map value, a pointer type that points to itself (type P *P: a
// pointer chain of more than 1000 levels). encoding/json never returns from a
// decode into such a type, so a caller that decodes into a caller-provided
// type checks it first.
func HasSelfPointerType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	if v, ok := selfPointerTypes.Load(t); ok {
		return v.(bool)
	}
	r := selfPointerWalk(t, map[reflect.Type]bool{})
	selfPointerTypes.Store(t, r)
	return r
}

func selfPointerWalk(t reflect.Type, seen map[reflect.Type]bool) bool {
	for n := 0; t.Kind() == reflect.Pointer; n++ {
		if n >= maxPointerChain {
			return true
		}
		t = t.Elem()
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return selfPointerWalk(t.Elem(), seen)
	case reflect.Struct:
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			// encoding/json also reads the exported fields of an embedded
			// unexported struct type.
			if !f.IsExported() && (!f.Anonymous || !derefStruct(f.Type)) {
				continue
			}
			if selfPointerWalk(f.Type, seen) {
				return true
			}
		}
	}
	return false
}

// derefStruct reports whether t is a struct or a (short) pointer to one.
func derefStruct(t reflect.Type) bool {
	for n := 0; t.Kind() == reflect.Pointer && n < maxPointerChain; n++ {
		t = t.Elem()
	}
	return t.Kind() == reflect.Struct
}

// ErrMarshalPanic is wrapped by the error CatchMarshal returns for a marshaler
// that panicked.
var ErrMarshalPanic = errors.New("MarshalJSON or MarshalText panicked")

// CatchMarshal runs an encoder over a caller's value (fn) and turns a panic of
// the caller's own MarshalJSON / MarshalText into an error that says so and
// names what (the call or value being written). The panic http.ErrAbortHandler
// is how a handler ends its request on purpose: it is not a failure of the
// value and goes on.
func CatchMarshal(what string, fn func() ([]byte, error)) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r == http.ErrAbortHandler { //nolint:errorlint // the sentinel panic value itself
				panic(r)
			}
			b, err = nil, fmt.Errorf("%s: %w: %s", what, ErrMarshalPanic, PanicText(r))
		}
	}()
	return fn()
}

// Done remembers the containers whose walk is finished and found nothing, for
// a pure check (a predicate over a caller value that stops at the first hit):
// a value that shares one container by many paths (a "ladder": every level
// holds the level below twice) is then checked once per container, not once
// per path. Use it next to a Path, which still reports the cycles (a
// container on the path is not done yet).
//
// Two ways to ask, by what limits the walk:
//   - Visit / Finish, for a walk limited by the Path itself (ErrTooDeep): a
//     container done below p is skipped only where a fresh walk would not
//     reach MaxDepth, so the skip never hides the error the walk would give.
//   - Covered / Add (and the Value forms), for a walk that cuts itself off at
//     a depth of its own and calls what is below clean: a container done at
//     depth d covers a visit at any depth >= d (the walk at d saw at least as
//     much), but not a visit at a smaller depth, which is walked again and
//     its entry replaced.
//
// A result that depends on the path (an issue text naming it) must not be
// memoized with Done; store only "clean".
type Done struct {
	m     map[Ref]doneEntry
	calls int
}

type doneEntry struct {
	depth int // Covered / Add: the depth the walk started at
	reach int // Visit / Finish: path levels the walk used, its own container included
	val   int // FinishVal: the result of a walk that counts something
}

// Calls is the number of Visit / Covered / CoveredValue queries so far: one
// per visit of a container (a hit included), so a test can count the steps of
// a walk and prove it linear in the distinct containers
// (adversarial.AssertLinearSteps).
func (d *Done) Calls() int { return d.calls }

// Len is the number of containers recorded.
func (d *Done) Len() int { return len(d.m) }

// DoneToken is what Visit returns for Finish.
type DoneToken struct {
	ref          Ref
	keyed        bool
	start, outer int
}

// Visit is called before the walk of the container v (a map, slice or
// pointer) on path p, before p.Enter. skip is true when v was walked clean
// before and a walk from here would not reach MaxDepth: the caller returns
// its "clean" result without walking. Otherwise the caller walks and, when
// the walk found nothing, calls Finish with the token.
func (d *Done) Visit(v interface{}, p *Path) (tok DoneToken, skip bool) {
	return d.VisitLimit(v, p, MaxDepth)
}

// VisitLimit is Visit for a walk that stops at a depth limit of its own
// (limit levels of containers instead of MaxDepth): a container done below p
// is skipped only where a fresh walk would stay within limit.
func (d *Done) VisitLimit(v interface{}, p *Path, limit int) (tok DoneToken, skip bool) {
	d.calls++
	ref, ok := refOf(reflect.ValueOf(v))
	if !ok {
		return DoneToken{}, false
	}
	if e, done := d.m[ref]; done && e.reach > 0 && len(p.stack)+e.reach <= limit {
		if h := len(p.stack) + e.reach; h > p.peak {
			p.peak = h
		}
		return DoneToken{}, true
	}
	tok = DoneToken{ref: ref, keyed: true, start: len(p.stack), outer: p.peak}
	p.peak = len(p.stack)
	return tok, false
}

// Finish records that the walk Visit started found nothing.
func (d *Done) Finish(tok DoneToken, p *Path) { d.FinishVal(tok, p, 0) }

// FinishVal is Finish for a walk whose result is a number that does not
// depend on the path to the container (a count): Hit returns it after a
// skipped Visit.
func (d *Done) FinishVal(tok DoneToken, p *Path, val int) {
	if !tok.keyed {
		return
	}
	if d.m == nil {
		d.m = make(map[Ref]doneEntry)
	}
	d.m[tok.ref] = doneEntry{reach: max(p.peak-tok.start, 1), val: val}
	p.peak = max(p.peak, tok.outer)
}

// Hit is the value FinishVal recorded for the container of the Visit that
// just returned skip.
func (d *Done) Hit(v interface{}) int {
	ref, _ := refOf(reflect.ValueOf(v))
	return d.m[ref].val
}

// Covered reports whether the container v was walked clean from a depth <=
// depth. Other values are never covered.
func (d *Done) Covered(v interface{}, depth int) bool {
	if d == nil {
		return false
	}
	d.calls++
	if d.m == nil {
		return false
	}
	ref, ok := refOf(reflect.ValueOf(v))
	if !ok {
		return false
	}
	e, done := d.m[ref]
	return done && e.reach == 0 && e.depth <= depth
}

// CoveredValue is Covered for a reflect.Value.
func (d *Done) CoveredValue(rv reflect.Value, depth int) bool {
	if d == nil {
		return false
	}
	d.calls++
	if d.m == nil {
		return false
	}
	ref, ok := refOf(rv)
	if !ok {
		return false
	}
	e, done := d.m[ref]
	return done && e.reach == 0 && e.depth <= depth
}

// Add records that the walk of the container v, started at depth, is
// finished and found nothing.
func (d *Done) Add(v interface{}, depth int) { d.AddValue(reflect.ValueOf(v), depth) }

// AddValue is Add for a reflect.Value.
func (d *Done) AddValue(rv reflect.Value, depth int) {
	ref, ok := refOf(rv)
	if !ok {
		return
	}
	if d.m == nil {
		d.m = make(map[Ref]doneEntry)
	}
	if e, done := d.m[ref]; !done || depth < e.depth {
		d.m[ref] = doneEntry{depth: depth}
	}
}

// RefOf is the identity a Path tracks for v: a non-empty map or slice (by
// address, length and type) or a non-nil pointer. ok is false for any other
// value. A memo of finished containers keys on it.
func RefOf(v interface{}) (ref Ref, ok bool) { return refOf(reflect.ValueOf(v)) }

// RefOfValue is RefOf for a reflect.Value (it needs no Interface call, so it
// works on a value reached through an unexported field).
func RefOfValue(rv reflect.Value) (ref Ref, ok bool) { return refOf(rv) }

// refOf is the Ref a Path tracks for rv: a non-empty map or slice, a non-nil
// pointer.
func refOf(rv reflect.Value) (Ref, bool) {
	switch rv.Kind() {
	case reflect.Map, reflect.Slice:
		if rv.Len() == 0 {
			return Ref{}, false
		}
		return Ref{ptr: rv.Pointer(), len: rv.Len(), typ: rv.Type()}, true
	case reflect.Pointer:
		if rv.IsNil() {
			return Ref{}, false
		}
		return Ref{ptr: rv.Pointer(), typ: rv.Type()}, true
	case reflect.Interface:
		// the box of a struct or array value the interface holds (boxid.go): a
		// memo of finished containers (Done) keys on it, so a value that holds one
		// box through many paths is walked once. A Path does not track it (a box
		// cannot contain itself without a pointer, map or slice on the way).
		_, ref, ok := boxIdentityOf(rv)
		return ref, ok
	}
	return Ref{}, false
}
