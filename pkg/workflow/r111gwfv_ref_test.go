// Test-only reference: the walker of serializable_validate.go and
// serializable_validate_keywords.go as of 66b0a9950 (before the round-111 gate
// fix of the quadratic issue construction), every top-level name prefixed
// r111gref. TestR111gwfvDifferential runs it against the current walker:
// verdict and full issue text must be equal. Do not "fix" this file.
package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// collectActionableErrors reports the schema violations of value the way TS
// does for tools without their own validator: Ajv with allErrors, each error
// run through formatAjvError and joined by ", " (#22392). Errors come out in
// Ajv's evaluation order: the type check (up front, or after the type-less
// keywords when the schema has rules for that single type), then const, enum,
// not, anyOf, oneOf, allOf, if/then/else, then the number, string, array and
// object keyword groups; properties follow the schema's key order (hint is the
// ordered tree of the schema, or nil for sorted order). Keywords this walker
// does not know are left to the generic validator text.
//
// Why the walk ends (the invariant; TestR111wfvWalkerInvariant tests it
// directly through ajvHook):
//
//  1. The walk sees JSON: ajvInputView turns every Go value that is not a
//     generic JSON value (a struct, a typed map or slice, a pointer, a
//     json.Marshaler) into its encoding/json form first (each such subtree is
//     encoded once), and reports a value encoding/json cannot encode (a func,
//     a chan, NaN or an infinity, an unsupported map key, a MarshalJSON error
//     or panic) as an issue at its path: the input cannot be sent, so it is
//     never accepted. The view shares the caller's generic maps and slices and
//     is never written to. The input has no reference
//     cycle (cycleguard.Check ran before this) and nests at most
//     cycleguard.MaxDepth levels, so the value tree is finite.
//  2. A step either moves to a child of the current value (a data edge: the
//     tree gets smaller) or stays on the same value (a "$ref", allOf, anyOf,
//     oneOf, not, if/then/else: a schema edge). A run of schema edges on one
//     value repeats a (schema node, value) pair or ends: w.active holds the
//     pairs on the current path, keyed by the schema's map identity and the
//     value's container identity (a map or slice: pointer, length, type; a
//     leaf has none, so a leaf pair is the schema alone: no value of any kind
//     is hashed). A repeated pair is a loop that adds no constraint and is
//     skipped.
//  3. Backstops that fail closed (one "too complex" issue, never a silent
//     accept): the schema applications to one value in one visit are capped
//     at ajvRunSteps (a schema DAG that doubles at every level has no loop and
//     takes 2^n steps on every value), w.steps at ajvBaseSteps +
//     ajvStepsPerValue per value of the input, and the hop depth at
//     ajvMaxDepth (stack size). Limit: a DAG that doubles across data edges
//     (each level a property of the one before) visits a value at depth d
//     2^d times in short runs; the memo (4) makes that linear.
//  4. The memo (ajvMemoKey) replays the issues of a "$ref" application to a
//     container that was applied before in this call with the same schema
//     node, container, order hint and path (errorsAt). It never changes a result:
//     an entry is stored only when its walk skipped no repeat (so it did not
//     depend on the pairs active around it: see storeMemo), did not end at a
//     backstop and found no new missing "$ref"; it is replayed only after the
//     pair was entered (not active). A replay mirrors what the walk it stands
//     for would do to the run and depth backstops exactly, and charges the
//     step budget at most that walk's own steps, so it never fails where the
//     walk without the memo would pass.
//
// A "$ref" pointer into the document that does not resolve is an issue, as
// Ajv fails to compile such a schema (MissingRefError) and v0.5.2 rejected the
// input.
func r111grefCollectActionableErrors(value interface{}, sch map[string]interface{}, hint interface{}, path string) []string {
	return r111grefAjvCollect(value, sch, hint, path, r111grefAjvOptions{})
}

// ajvOptions are test-only settings of one walk; production passes the zero
// value.
type r111grefAjvOptions struct {
	memoOff bool // walk without the memo (the tests that compare the two)
	budget  int  // > 0: the step budget instead of the per-value one
}

// ajvCollect is collectActionableErrors with test-only options.
func r111grefAjvCollect(value interface{}, sch map[string]interface{}, hint interface{}, path string, opt r111grefAjvOptions) []string {
	view, n, err := r111grefAjvInputView(value)
	if err != nil {
		var ee *r111grefAjvEncodeError
		if errors.As(err, &ee) {
			return []string{ee.issue(path)}
		}
		if errors.Is(err, cycleguard.ErrTooDeep) {
			return []string{path + " must not be nested more than 10000 levels deep"}
		}
		return []string{path + " must not contain a reference cycle"}
	}
	w := &r111grefAjvWalker{root: sch, rootHint: hint, budget: r111grefAjvBaseSteps + r111grefAjvStepsPerValue*n, hook: r111grefAjvHook, memoOn: !opt.memoOff}
	if opt.budget > 0 {
		w.budget = opt.budget
	}
	if d, ok := sch["$schema"].(string); ok && strings.TrimSuffix(d, "#") == "https://json-schema.org/draft/2020-12/schema" {
		w.draft2020 = true
	}
	out := w.errors(view, sch, hint, path, nil, 0)
	// The memo keys containers by address: the view, which holds them all,
	// stays alive for the whole walk.
	runtime.KeepAlive(view)
	if w.missingRef != "" {
		out = append(out, fmt.Sprintf("can't resolve reference %s from id #", w.missingRef))
	}
	if w.exceeded {
		// The issues so far are a partial walk (an exponential schema DAG
		// repeats one issue thousands of times): report the backstop alone.
		return []string{path + " is too deeply nested or too complex to validate"}
	}
	return r111grefAjvBoundIssues(out)
}

// ajvMaxIssueBytes bounds the issue text of one call. Ajv reports every
// violation (allErrors) with its full instance path, so data nested n levels
// deep that fails at every level gives n issues of up to n segments: 100 MB
// of text for a 10000-level input of 60 KB. The issues past the bound are
// counted, not listed.
const r111grefAjvMaxIssueBytes = 1 << 20

// ajvIssueBytesOverride, when non-zero, replaces ajvMaxIssueBytes. Tests only:
// the v0.5.2 matrix oracle lifts it to read the whole issue list of a capped
// result; production never writes it (one atomic load per call).
var r111grefAjvIssueBytesOverride atomic.Int64

// ajvBoundIssues keeps the leading issues whose text fits in
// ajvMaxIssueBytes and replaces the rest by "and <n> more issues".
func r111grefAjvBoundIssues(out []string) []string {
	limit := r111grefAjvMaxIssueBytes
	if o := r111grefAjvIssueBytesOverride.Load(); o != 0 {
		limit = int(o)
	}
	total := 0
	for i, s := range out {
		total += len(s) + 2
		if total > limit && i > 0 {
			return append(out[:i:i], fmt.Sprintf("and %d more issues", len(out)-i))
		}
	}
	return out
}

type r111grefAjvWalker struct {
	root      map[string]interface{}
	rootHint  interface{}
	draft2020 bool
	// active is the set of (schema, value) pairs being evaluated on the
	// current path. A pair that comes up again before it is done depends on
	// itself (a "$ref" loop that never consumes the value), which Ajv would
	// follow until the stack overflows: it adds nothing here. A depth cap
	// alone does not stop a loop with two branches (2^64 steps).
	active map[r111grefAjvKey]struct{}
	// steps counts schema applications; budget is the most one call may make.
	steps, budget int
	// exceeded is set when the step or depth backstop ended the walk.
	exceeded bool
	// missingRef is the first local "$ref" pointer that did not resolve.
	missingRef string
	// cur is the value the walk is on and run the schema applications made
	// to it since the walk last moved onto it along a data edge (from its
	// parent); a schema edge keeps cur and adds to run.
	cur r111grefAjvValueID
	run int
	// hook is ajvHook when the walk started (tests only; nil costs one
	// comparison per step).
	hook func(ev r111grefAjvEvent)
	// The memo (see storeMemo). memoOn is false only in tests. skips counts
	// the repeats enter skipped (every walk kind); virt counts the steps the
	// walk would have taken without the memo (saturating); peak is the
	// deepest hop since it was last reset; memoBytes approximates what the
	// entries hold.
	memoOn    bool
	memo      map[r111grefAjvMemoKey]r111grefAjvMemoEntry
	memoBytes int
	skips     int
	virt      int
	peak      int
}

// ajvMemoKey identifies an errors application whose issues the memo keeps: the
// schema node (map identity), the container it applies to (ajvIdentity: a
// leaf has no identity and is never memoized), the order hint (only a
// *jsonorder.Object node has an effect, through hintChild) and the instance
// path (part of every issue's text). The key holds the path's length and
// last bytes only (hashing a whole path of a 10,000-level input at every
// level made the walk 25% slower); the entry holds the whole path and is
// replayed only when it is equal (a different path with the same key is a
// miss, and its walk replaces the entry).
type r111grefAjvMemoKey struct {
	sch  uintptr
	val  r111grefAjvValueID
	hint uintptr
	plen int
	tail string
}

// ajvMemoTail is how many trailing bytes of the path the key holds.
const r111grefAjvMemoTail = 32

func r111grefAjvMemoKeyOf(sch map[string]interface{}, id r111grefAjvValueID, hint interface{}, path string) r111grefAjvMemoKey {
	return r111grefAjvMemoKey{sch: reflect.ValueOf(sch).Pointer(), val: id, hint: r111grefAjvHintID(hint), plen: len(path), tail: path[max(0, len(path)-r111grefAjvMemoTail):]}
}

// ajvMemoEntry is what an application gave: its issues (cap == len, shared
// by every replay, never written to), the steps it would take without the
// memo (virt), the applications it made to the container itself, its own
// included (run), and its deepest hop below its start (reach).
type r111grefAjvMemoEntry struct {
	path   string
	issues []string
	virt   int
	run    int
	reach  int
}

const (
	// ajvMemoMaxBytes bounds what the memo holds (paths and entries); past it
	// no entry is stored (the walk is the same, only slower).
	r111grefAjvMemoMaxBytes = 64 << 20
	// ajvMemoEntryBytes is the approximate size of one entry with its map
	// slot.
	r111grefAjvMemoEntryBytes = 160
)

// ajvHintID is the identity of the order hint of a schema node: the
// *jsonorder.Object hintChild reads, or 0 (any other hint orders nothing).
func r111grefAjvHintID(hint interface{}) uintptr {
	if o, ok := hint.(*jsonorder.Object); ok && o != nil {
		return reflect.ValueOf(o).Pointer()
	}
	return 0
}

// ajvSatAdd is a + b for b >= 0, saturating at math.MaxInt.
func r111grefAjvSatAdd(a, b int) int {
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

// ajvValueID identifies the value a step applies a schema to: a map or slice
// by pointer, length and type; every other value is a leaf (it has no
// children, so the walk never leaves it along a data edge).
type r111grefAjvValueID struct {
	ptr  uintptr
	n    int
	typ  reflect.Type
	leaf bool
}

// ajvEvent is one event of a walk, for ajvHook: a step ('s') onto value id
// (data reports a data edge, run and steps are the counts after it), or a
// (schema, value) pair entered ('e'), left ('l') or skipped as a repeat ('r'),
// or, for the errors pair key just entered, a memo entry stored ('m') or
// replayed ('h': steps and run are the counts after the replay's charge, data
// reports that the charge ended the walk).
type r111grefAjvEvent struct {
	kind  byte
	key   r111grefAjvKey
	depth int
	data  bool
	run   int
	steps int
}

// ajvHook, when set, sees every event of every walk that starts after it is
// set. It is a test hook (the invariant test); it is not safe to set while a
// walk runs.
var r111grefAjvHook func(ev r111grefAjvEvent)

const (
	// ajvBaseSteps and ajvStepsPerValue bound the schema applications of one
	// call: an ordinary input uses a few per value.
	r111grefAjvBaseSteps     = 20000
	r111grefAjvStepsPerValue = 200
	// ajvRunSteps bounds the schema applications to one value in one visit
	// (a run of schema edges: $ref, allOf, anyOf, oneOf, not, if/then/else).
	// A schema DAG that doubles at every level applies 2^n schemas to every
	// value with no loop; this cap ends it at the first value instead of
	// letting it spend the whole per-call budget (20000 + 200 per value),
	// which grows with the input. An ordinary schema applies at most a few
	// hundred (a 100-branch anyOf applies 101).
	r111grefAjvRunSteps = 20000
	// ajvMaxDepth bounds the hops (data and schema edges) of one path: 10000
	// levels of data with a few schema edges each, within the goroutine stack.
	r111grefAjvMaxDepth = 100000
)

// visit counts one schema application to value and reports whether the walk
// must stop. It moves w.cur onto value; the caller passes saved to w.back
// when the application is done (a data edge restores the parent's run).
func (w *r111grefAjvWalker) visit(value interface{}, depth int) (saved r111grefAjvSaved, stop bool) {
	if w.exceeded {
		return r111grefAjvSaved{}, true
	}
	id := r111grefAjvIdentity(value)
	// A leaf has no children, so a step from a leaf stays on it; a step
	// between containers stays on the value only when it is the same
	// container (a child equal to its parent would be a cycle).
	data := id != w.cur && (!id.leaf || !w.cur.leaf)
	if data {
		saved = r111grefAjvSaved{set: true, cur: w.cur, run: w.run}
		w.cur, w.run = id, 0
	}
	w.steps++
	w.run++
	w.virt = r111grefAjvSatAdd(w.virt, 1)
	if depth > w.peak {
		w.peak = depth
	}
	if w.steps > w.budget || w.run > r111grefAjvRunSteps || depth > r111grefAjvMaxDepth {
		w.exceeded = true
	}
	if w.hook != nil {
		w.hook(r111grefAjvEvent{kind: 's', depth: depth, data: data, run: w.run, steps: w.steps})
	}
	return saved, w.exceeded
}

// ajvSaved is the walk position a data edge left.
type r111grefAjvSaved struct {
	set bool
	cur r111grefAjvValueID
	run int
}

// back returns to the position visit saved.
func (w *r111grefAjvWalker) back(s r111grefAjvSaved) {
	if s.set {
		w.cur, w.run = s.cur, s.run
	}
}

func r111grefAjvIdentity(value interface{}) r111grefAjvValueID {
	switch t := value.(type) {
	case map[string]interface{}:
		if t != nil {
			return r111grefAjvValueID{ptr: reflect.ValueOf(t).Pointer(), n: len(t), typ: r111grefAjvMapType}
		}
	case []interface{}:
		if t != nil {
			return r111grefAjvValueID{ptr: reflect.ValueOf(t).Pointer(), n: len(t), typ: r111grefAjvSliceType}
		}
	}
	return r111grefAjvValueID{leaf: true}
}

var (
	r111grefAjvMapType   = reflect.TypeOf(map[string]interface{}{})
	r111grefAjvSliceType = reflect.TypeOf([]interface{}{})
)

// ajvInputView returns value as the generic JSON value Ajv would see (what
// json.Unmarshal of json.Marshal(value) gives: strings with invalid UTF-8
// coerced as encoding/json writes them), and the number of values in it. A
// subtree of generic maps, slices and scalars is shared, not copied; only a
// path down to a non-generic value is rebuilt. err is an *ajvEncodeError for
// a value encoding/json cannot encode, or a cycleguard error: the defaulted
// input can hold a cycle the caller's input did not show
// (schema.ApplyDefaults reads the fields of a struct that a MarshalJSON method
// hides from cycleguard.Check), and this walk must not follow it.
func r111grefAjvInputView(value interface{}) (view interface{}, n int, err error) {
	st := &r111grefAjvViewState{path: cycleguard.New()}
	view, _, err = st.view(value)
	var ee *r111grefAjvEncodeError
	if errors.As(err, &ee) {
		// Walk again recording the instance path (only now: it costs a
		// string per level); keep the first error if the second walk does
		// not end at the same kind of error.
		again := &r111grefAjvViewState{path: cycleguard.New(), track: true}
		if _, _, err2 := again.view(value); errors.As(err2, &ee) {
			err = err2
		}
	}
	return view, st.n, err
}

// ajvViewState is the state of one input-view walk: the value count, the
// cycle guard and the instance path down to the current value (segments,
// already escaped; the path text is only built for an issue).
type r111grefAjvViewState struct {
	n     int
	path  *cycleguard.Path
	track bool // record segs (the walk after an encode error)
	segs  []string
}

// ajvEncodeError reports a value in the input that encoding/json cannot
// encode: a json.Marshaler (or encoding.TextMarshaler) that panicked or
// failed, a func, a chan, NaN or an infinity, an invalid json.Number, a map
// with an unsupported key type. The input cannot be serialized, so it is an
// issue at that path: not a crash and not a silently accepted leaf. The
// message names the type only, never the value or the encoder's error text
// (both are caller data of any size).
type r111grefAjvEncodeError struct {
	at       string // instance path below the root, "" or "/a/0"
	v        interface{}
	panicked bool
	panicMsg string // ajvPanicText of the panic value
}

func (e *r111grefAjvEncodeError) Error() string { return e.issue("data") }

func (e *r111grefAjvEncodeError) issue(root string) string {
	if e.panicked {
		return fmt.Sprintf("%s%s must be JSON-encodable (encoding %T panicked: %s)", root, e.at, e.v, e.panicMsg)
	}
	return fmt.Sprintf("%s%s must be JSON-encodable (encoding %T failed)", root, e.at, e.v)
}

func (st *r111grefAjvViewState) encodeError(v interface{}, panicked bool) error {
	at := ""
	if len(st.segs) > 0 {
		at = "/" + strings.Join(st.segs, "/")
	}
	return &r111grefAjvEncodeError{at: at, v: v, panicked: panicked}
}

// panicError reports a caller marshaler that panicked with pv.
func (st *r111grefAjvViewState) panicError(v, pv interface{}) error {
	e := st.encodeError(v, true).(*r111grefAjvEncodeError)
	e.panicMsg = r111grefAjvPanicText(pv)
	return e
}

// ajvCount returns the number of values in a generic JSON value (the output of
// json.Unmarshal: a tree, at most 10000 levels deep) and its depth (a scalar
// is 0, a container 1 more than its deepest element).
func r111grefAjvCount(v interface{}) (n, depth int) {
	n = 1
	switch t := v.(type) {
	case map[string]interface{}:
		depth = 1
		for _, e := range t {
			c, d := r111grefAjvCount(e)
			n += c
			if d+1 > depth {
				depth = d + 1
			}
		}
	case []interface{}:
		depth = 1
		for _, e := range t {
			c, d := r111grefAjvCount(e)
			n += c
			if d+1 > depth {
				depth = d + 1
			}
		}
	}
	return n, depth
}

// ajvCoerceUTF8 returns s as encoding/json writes it: each byte that is not
// part of a valid UTF-8 sequence becomes U+FFFD.
func r111grefAjvCoerceUTF8(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// view returns the view of v and whether it differs from v.
func (st *r111grefAjvViewState) view(v interface{}) (interface{}, bool, error) {
	st.n++
	switch t := v.(type) {
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return v, false, nil
	case string:
		if c := r111grefAjvCoerceUTF8(t); c != t {
			return c, true, nil
		}
		return v, false, nil
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, false, st.encodeError(v, false) // encoding/json: UnsupportedValueError
		}
		return v, false, nil
	case float32:
		if math.IsNaN(float64(t)) || math.IsInf(float64(t), 0) {
			return nil, false, st.encodeError(v, false)
		}
		return v, false, nil
	case json.Number:
		if _, ok, _, _ := r111grefAjvMarshal(t); !ok {
			return nil, false, st.encodeError(v, false) // not a JSON number
		}
		return v, false, nil
	case map[string]interface{}:
		if t == nil {
			return nil, true, nil // encodes as null
		}
		ref, err := st.path.Enter(v)
		if err != nil {
			return nil, false, err
		}
		defer st.path.Leave(ref)
		for k := range t {
			if !utf8.ValidString(k) {
				return st.viewCoercedKeys(t)
			}
		}
		var out map[string]interface{}
		for k, e := range t {
			if st.track {
				st.segs = append(st.segs, r111grefAjvEscapeKey(k))
			}
			ne, changed, err := st.view(e)
			if st.track {
				st.segs = st.segs[:len(st.segs)-1]
			}
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = make(map[string]interface{}, len(t))
					for k2, e2 := range t {
						out[k2] = e2
					}
				}
				out[k] = ne
			}
		}
		if out != nil {
			return out, true, nil
		}
		return v, false, nil
	case []interface{}:
		if t == nil {
			return nil, true, nil // encodes as null
		}
		ref, err := st.path.Enter(v)
		if err != nil {
			return nil, false, err
		}
		defer st.path.Leave(ref)
		var out []interface{}
		for i, e := range t {
			if st.track {
				st.segs = append(st.segs, strconv.Itoa(i))
			}
			ne, changed, err := st.view(e)
			if st.track {
				st.segs = st.segs[:len(st.segs)-1]
			}
			if err != nil {
				return nil, false, err
			}
			if changed {
				if out == nil {
					out = append([]interface{}(nil), t...)
				}
				out[i] = ne
			}
		}
		if out != nil {
			return out, true, nil
		}
		return v, false, nil
	}
	b, ok, pv, panicked := r111grefAjvMarshal(v)
	if panicked {
		return nil, false, st.panicError(v, pv)
	}
	if !ok {
		return nil, false, st.encodeError(v, false)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		// encoding/json's own output: the decoder fails only past its
		// nesting limit (10000) or on a number beyond float64 (a big.Int):
		// keep that one as its text (no JSON type: fails a "number" type,
		// as it could not be read as one).
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		if d.Decode(&out) != nil {
			return nil, false, cycleguard.ErrTooDeep
		}
	}
	// The subtree is walked as the decoded value: count its values for the
	// step budget (one per value, as for a generic input), and its depth
	// below this point counts against the same nesting limit as the rest of
	// the input (json.Unmarshal of the whole input would fail past it).
	c, depth := r111grefAjvCount(out)
	if st.path.Depth()+depth > cycleguard.MaxDepth {
		return nil, false, cycleguard.ErrTooDeep
	}
	st.n += c - 1
	return out, true, nil
}

// viewCoercedKeys is the view of a map with a key that is not valid UTF-8.
// encoding/json writes the keys sorted by their Go bytes and coerces each to
// valid UTF-8, so two keys can become one; the decoder keeps the last, which
// is the one whose Go key sorts last.
func (st *r111grefAjvViewState) viewCoercedKeys(t map[string]interface{}) (interface{}, bool, error) {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]interface{}, len(t))
	for _, k := range keys {
		ck := r111grefAjvCoerceUTF8(k)
		if st.track {
			st.segs = append(st.segs, r111grefAjvEscapeKey(ck))
		}
		ne, _, err := st.view(t[k])
		if st.track {
			st.segs = st.segs[:len(st.segs)-1]
		}
		if err != nil {
			return nil, false, err
		}
		out[ck] = ne
	}
	return out, true, nil
}

// ajvMarshal is json.Marshal that reports a panicking MarshalJSON (or
// MarshalText) instead of crashing; ok is false for a value that does not
// encode (a func, a chan, NaN, a MarshalJSON error), and pv is the panic
// value when one panicked (the rule: ajvCallerPanic).
func r111grefAjvMarshal(v interface{}) (b []byte, ok bool, pv interface{}, panicked bool) {
	defer func() {
		if p := recover(); p != nil {
			b, ok, pv, panicked = nil, false, r111grefAjvCallerPanic(p), true
		}
	}()
	b, err := json.Marshal(v)
	return b, err == nil, nil, false
}

// ajvCallerPanic is the one recover rule of this file, shared by ajvMarshal,
// ajvJSONString and ajvJSONEqual. Each defers it around a call that runs only
// encoding/json and the caller's MarshalJSON / MarshalText methods
// (json.Marshal, or jsonString / jsonEqual, which are json.Marshal), and
// encoding/json recovers its own internal panics: so a panic seen there was
// raised by the caller's code, even a runtime.Error (a nil dereference inside
// a MarshalJSON method), and is a fault of that value, reported as an issue at
// its path. Two things are never converted:
//   - http.ErrAbortHandler (also wrapped) is re-panicked: it is net/http's
//     sentinel for aborting a handler, not a property of the input;
//   - a panic in the walker's own code (the view, the walk, the keywords) is
//     outside every recovered call and propagates as a crash: it is never
//     reported as an issue about the caller's input.
func r111grefAjvCallerPanic(p interface{}) interface{} {
	if e, ok := p.(error); ok && errors.Is(e, http.ErrAbortHandler) {
		panic(p)
	}
	return p
}

// ajvMaxPanicText bounds the panic text an issue quotes.
const r111grefAjvMaxPanicText = 120

// ajvPanicText is the bounded text of a caller's panic value for an issue: a
// string or an error's message, a bool or a number; any other value (a map, a
// struct, a self-referencing value) by its type only, never printed with %v.
// The text is cut at ajvMaxPanicText bytes.
func r111grefAjvPanicText(p interface{}) (s string) {
	defer func() {
		if r := recover(); r != nil {
			r111grefAjvCallerPanic(r)
			s = fmt.Sprintf("a %T", p) // its Error method panicked too
		}
	}()
	switch t := p.(type) {
	case string:
		s = strconv.Quote(r111grefAjvCut(t))
	case error:
		s = strconv.Quote(r111grefAjvCut(t.Error()))
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		s = fmt.Sprint(t)
	default:
		s = fmt.Sprintf("a %T", p)
	}
	return s
}

func r111grefAjvCut(s string) string {
	if len(s) <= r111grefAjvMaxPanicText {
		return s
	}
	cut := r111grefAjvMaxPanicText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// ajvJSONString is jsonString that survives a panicking MarshalJSON
// (ajvCallerPanic).
func r111grefAjvJSONString(v interface{}) (s string) {
	defer func() {
		if p := recover(); p != nil {
			r111grefAjvCallerPanic(p)
			s = fmt.Sprintf("%T", v)
		}
	}()
	return jsonString(v)
}

// ajvJSONEqual is Ajv's equal (fast-deep-equal) on JSON values: numbers by
// value (a JSON number is a double: 1e3 equals 1000, -0 equals 0, and two
// integers past 2^53 that round to the same double are equal, as they are
// once the input is sent), strings, booleans and null by value, objects and
// arrays member by member. Any other value (none reaches it from the input
// view) is compared by its encoding, under a recover (a panicking MarshalJSON
// equals nothing).
func r111grefAjvJSONEqual(a, b interface{}) (eq bool) {
	if fa, ok := jsonNumber(a); ok {
		fb, ok := jsonNumber(b)
		return ok && fa == fb
	}
	switch x := a.(type) {
	case nil:
		return b == nil
	case bool:
		y, ok := b.(bool)
		return ok && x == y
	case string:
		y, ok := b.(string)
		return ok && x == y
	case map[string]interface{}:
		y, ok := b.(map[string]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, has := y[k]
			if !has || !r111grefAjvJSONEqual(xv, yv) {
				return false
			}
		}
		return true
	case []interface{}:
		y, ok := b.([]interface{})
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !r111grefAjvJSONEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case nil, bool, string, map[string]interface{}, []interface{}:
		return false
	}
	defer func() {
		if p := recover(); p != nil {
			r111grefAjvCallerPanic(p)
			eq = false
		}
	}()
	return jsonEqual(a, b)
}

// ajvScalarKey is the key Ajv's typed uniqueItems fast path gives a scalar
// item (its String() form: numbers by value, so 1e3 and 1000, -0 and 0 are the
// same item).
func r111grefAjvScalarKey(v interface{}) string {
	if f, ok := jsonNumber(v); ok {
		if f == 0 {
			f = 0 // -0 prints as 0
		}
		return "n" + strconv.FormatFloat(f, 'g', -1, 64)
	}
	return r111grefAjvJSONString(v)
}

// ajvKey identifies a schema applied to a value: the schema's map, the value's
// container (a leaf has no identity of its own) and which walk (errors, evaluated items or
// evaluated properties) is applying it.
type r111grefAjvKey struct {
	kind byte
	sch  uintptr
	val  r111grefAjvValueID
}

// enter marks sch applied to the current value (w.cur, set by visit) as
// active and returns the function that takes it off again; ok is false when
// the pair is already active. The value is keyed by ajvIdentity: a container
// by pointer, length and type, and every leaf alike. The walk only descends
// into []interface{} and map[string]interface{}, so a leaf has no children
// and the same schema applied to a leaf again before it is done is a loop
// whatever the leaf holds; no value of any kind is hashed (a float NaN is
// never equal to itself, and a func or a struct holding a map or slice cannot
// be a map key, which once left a two-branch "$ref" loop to run to the depth
// cap).
func (w *r111grefAjvWalker) enter(kind byte, sch map[string]interface{}, depth int) (leave func(), ok bool) {
	key := r111grefAjvKey{kind: kind, sch: reflect.ValueOf(sch).Pointer(), val: w.cur}
	if _, on := w.active[key]; on {
		w.skips++
		if w.hook != nil {
			w.hook(r111grefAjvEvent{kind: 'r', key: key, depth: depth})
		}
		return nil, false
	}
	if w.active == nil {
		w.active = map[r111grefAjvKey]struct{}{}
	}
	w.active[key] = struct{}{}
	if w.hook != nil {
		w.hook(r111grefAjvEvent{kind: 'e', key: key, depth: depth})
		return func() {
			delete(w.active, key)
			w.hook(r111grefAjvEvent{kind: 'l', key: key, depth: depth})
		}, true
	}
	return func() { delete(w.active, key) }, true
}

func r111grefHintChild(hint interface{}, key string) interface{} {
	o, _ := hint.(*jsonorder.Object)
	if o == nil {
		return nil
	}
	v, _ := o.Get(key)
	return v
}

func r111grefHintIndex(hint interface{}, i int) interface{} {
	arr, _ := hint.([]interface{})
	if i < 0 || i >= len(arr) {
		return nil
	}
	return arr[i]
}

// orderedKeys returns the keys of m: those the hint lists first in hint order,
// then the rest sorted.
func r111grefOrderedKeys(m map[string]interface{}, hint interface{}) []string {
	keys := make([]string, 0, len(m))
	seen := make(map[string]bool, len(m))
	if o, _ := hint.(*jsonorder.Object); o != nil {
		for _, k := range o.Keys() {
			if _, ok := m[k]; ok && !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	rest := make([]string, 0, len(m))
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	return append(keys, rest...)
}

// resolveRef follows a local reference. Only a JSON pointer into the document
// ("#/...") that leads nowhere is reported as missing (Ajv's MissingRefError);
// an external reference or an anchor is not followed and is not an error (like
// v0.5.2).
func (w *r111grefAjvWalker) resolveRef(ref string) (map[string]interface{}, interface{}) {
	m, hint, missing := w.lookupRef(ref)
	if missing && w.missingRef == "" {
		w.missingRef = ref
	}
	return m, hint
}

func (w *r111grefAjvWalker) lookupRef(ref string) (m map[string]interface{}, hint interface{}, missing bool) {
	if !strings.HasPrefix(ref, "#") {
		return nil, nil, false
	}
	var cur interface{} = w.root
	hint = w.rootHint
	frag := strings.TrimPrefix(ref, "#")
	if frag == "" {
		return w.root, w.rootHint, false
	}
	if !strings.HasPrefix(frag, "/") {
		return nil, nil, false
	}
	for _, part := range strings.Split(frag[1:], "/") {
		if dec, err := url.PathUnescape(part); err == nil {
			part = dec
		}
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch c := cur.(type) {
		case map[string]interface{}:
			next, ok := c[part]
			if !ok {
				return nil, nil, true
			}
			cur = next
			hint = r111grefHintChild(hint, part)
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(c) {
				return nil, nil, true
			}
			cur = c[i]
			hint = r111grefHintIndex(hint, i)
		default:
			return nil, nil, true
		}
	}
	switch t := cur.(type) {
	case map[string]interface{}:
		return t, hint, false
	case bool:
		return nil, nil, false // a boolean schema adds no keyword to follow
	}
	return nil, nil, true
}

func r111grefHasAny(sch map[string]interface{}, keys ...string) bool {
	for _, k := range keys {
		if _, ok := sch[k]; ok {
			return true
		}
	}
	return false
}

var (
	r111grefNumberKeys = []string{"maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum", "multipleOf"}
	r111grefStringKeys = []string{"maxLength", "minLength", "pattern"}
	r111grefArrayKeys  = []string{"maxItems", "minItems", "additionalItems", "items", "prefixItems", "contains", "uniqueItems"}
	r111grefObjectKeys = []string{"maxProperties", "minProperties", "required", "propertyNames", "additionalProperties", "dependencies", "properties", "patternProperties"}
	// Keywords only Ajv2020 registers.
	r111grefArray2020Keys  = []string{"maxContains", "minContains", "unevaluatedItems"}
	r111grefObject2020Keys = []string{"dependentRequired", "dependentSchemas", "unevaluatedProperties"}
)

func r111grefGroupKeys(typeName string, draft2020 bool) []string {
	switch typeName {
	case "number":
		return r111grefNumberKeys
	case "string":
		return r111grefStringKeys
	case "array":
		if draft2020 {
			return append(append([]string{}, r111grefArrayKeys...), r111grefArray2020Keys...)
		}
		return r111grefArrayKeys
	case "object":
		if draft2020 {
			return append(append([]string{}, r111grefObjectKeys...), r111grefObject2020Keys...)
		}
		return r111grefObjectKeys
	}
	return nil
}

func r111grefSchemaTypeNames(sch map[string]interface{}) []string {
	switch t := sch["type"].(type) {
	case string:
		return []string{t}
	case []interface{}:
		var names []string
		for _, e := range t {
			if n, ok := e.(string); ok {
				names = append(names, n)
			}
		}
		return names
	case []string:
		return t
	}
	return nil
}

func (w *r111grefAjvWalker) errors(value interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	return w.errorsAt(value, sch, hint, path, out, depth, false)
}

// errorsAt is errors; memo marks an application through "$ref", the one
// keyword that can bring a schema node back to the same value and path along
// two routes (a node elsewhere has one parent, so it comes back only when an
// application holding it does, which a replay covers). Only those consult
// and fill the memo, which keeps it to about one entry per container.
func (w *r111grefAjvWalker) errorsAt(value interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int, memo bool) []string {
	if sch == nil {
		return out
	}
	saved, stop := w.visit(value, depth)
	defer w.back(saved)
	if stop {
		return out
	}
	leave, ok := w.enter(0, sch, depth)
	if !ok {
		return out
	}
	defer leave()
	if !memo || !w.memoOn {
		return w.applyErrors(value, sch, hint, path, out, depth)
	}
	id := r111grefAjvIdentity(value) // the value applyErrors walks (equal to w.cur)
	if id.leaf {
		return w.applyErrors(value, sch, hint, path, out, depth)
	}
	key := r111grefAjvMemoKeyOf(sch, id, hint, path)
	if e, hit := w.memo[key]; hit && e.path == path {
		return w.replayMemo(e, key, out, depth)
	}
	skips, missing, virt, peak, run := w.skips, w.missingRef, w.virt, w.peak, w.run
	w.virt, w.peak = 1, depth // this application's own count, from its visit
	before := len(out)
	out = w.applyErrors(value, sch, hint, path, out, depth)
	e := r111grefAjvMemoEntry{path: path, virt: w.virt, run: w.run - run + 1, reach: w.peak - depth}
	w.virt, w.peak = r111grefAjvSatAdd(virt, e.virt-1), max(peak, w.peak)
	w.storeMemo(key, e, out[before:len(out):len(out)], w.skips == skips && w.missingRef == missing, depth)
	return out
}

// storeMemo keeps the issues of the application key stands for, when its
// walk depended on nothing but the key (clean) and ended without a backstop.
//
// Why a clean walk W1 of pair P = (schema S, container V) gives the same
// issues as a fresh walk W2 of P anywhere else in the call (P not active when
// W2 starts, as the replay comes after enter): the walk is a deterministic
// function of the key, the read-only schema and input, and the set of active
// pairs, which it reads only where enter skips a repeat (missingRef is
// written once, and only for the trailing issue; the run, step and depth
// counters only end the walk). Pairs on other values cannot matter: W
// descends only into V's subtree, which holds no ancestor of V (no cycle),
// and a leaf pair is active only while the walk is on that leaf. So W2 can
// differ only by skipping a pair Q1 on V that is active around it and that W1
// entered: Q1's walk around W2 led to P, and Q1's walk inside W1 (clean, with
// P active) did not reach P, so the two walks of Q1 differ, which again needs
// a skipped pair Q2 active around Q1's outer walk, entered by W1, and entered
// before Q1 on the chain of active pairs around W2. The chain is finite, so
// no Q1 exists. The path and the hint are not part of a pair but are part of
// the key: they change only the text and the order of issues, never which
// pairs a walk enters.
//
// evaluatedItems and evaluatedProps walks are never memoized (their result
// depends on the nested flag and is a set, not issues); the errors walks they
// start are, under their own path ("") and hint (nil).
func (w *r111grefAjvWalker) storeMemo(key r111grefAjvMemoKey, e r111grefAjvMemoEntry, issues []string, clean bool, depth int) {
	if !clean || w.exceeded || w.memoBytes > r111grefAjvMemoMaxBytes {
		return
	}
	if w.memo == nil {
		w.memo = map[r111grefAjvMemoKey]r111grefAjvMemoEntry{}
	}
	e.issues = issues
	w.memo[key] = e
	w.memoBytes += len(e.path) + r111grefAjvMemoEntryBytes
	if w.hook != nil {
		w.hook(r111grefAjvEvent{kind: 'm', key: r111grefAjvKey{kind: 0, sch: key.sch, val: key.val}, depth: depth, run: w.run, steps: w.steps})
	}
}

// replayMemo stands for a fresh walk of the entry's application here: the run
// and depth backstops see exactly what that walk would add (its applications
// to this container, its deepest hop from this depth), the step budget the
// smaller of its steps and the issues it copies, so a replay never trips a
// backstop that the walk itself would not.
func (w *r111grefAjvWalker) replayMemo(e r111grefAjvMemoEntry, key r111grefAjvMemoKey, out []string, depth int) []string {
	w.virt = r111grefAjvSatAdd(w.virt, e.virt-1)
	if depth+e.reach > w.peak {
		w.peak = depth + e.reach
	}
	w.steps += min(e.virt-1, len(e.issues))
	w.run += e.run - 1
	if w.steps > w.budget || w.run > r111grefAjvRunSteps || depth+e.reach > r111grefAjvMaxDepth {
		w.exceeded = true
	}
	if w.hook != nil {
		w.hook(r111grefAjvEvent{kind: 'h', key: r111grefAjvKey{kind: 0, sch: key.sch, val: key.val}, depth: depth, data: w.exceeded, run: w.run, steps: w.steps})
	}
	if w.exceeded {
		return out
	}
	if len(out) == 0 {
		return e.issues
	}
	return append(out, e.issues...)
}

// applyErrors applies sch to value (errors has counted the step and entered
// the pair).
func (w *r111grefAjvWalker) applyErrors(value interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	// Ajv checks a single type inside the keyword group of that type when the
	// schema has rules for it, and up front otherwise.
	names := r111grefSchemaTypeNames(sch)
	deferred := false
	if len(names) == 1 {
		if keys := r111grefGroupKeys(names[0], w.draft2020); keys != nil && r111grefHasAny(sch, keys...) {
			deferred = true
		}
	}
	typeMessage := ""
	typeOK := true
	if len(names) > 0 {
		typeOK = false
		for _, n := range names {
			if matchesJSONType(value, n) {
				typeOK = true
				break
			}
		}
		typeMessage = fmt.Sprintf("%s must be %s", path, strings.Join(names, ","))
	}
	if !typeOK && !deferred {
		out = append(out, typeMessage)
	}

	// Keywords without a type: $ref (core vocabulary), const, enum, not,
	// anyOf, oneOf, allOf, if. Ajv 8 evaluates $ref next to its siblings.
	if ref, ok := sch["$ref"].(string); ok {
		if resolved, rhint := w.resolveRef(ref); resolved != nil {
			out = w.errorsAt(value, resolved, rhint, path, out, depth+1, true)
		}
	}
	if c, ok := sch["const"]; ok && !r111grefAjvJSONEqual(value, c) {
		out = append(out, fmt.Sprintf("%s must equal %s", path, r111grefAjvJSONString(c)))
	}
	if enum, ok := sch["enum"].([]interface{}); ok && len(enum) > 0 {
		matched := false
		for _, e := range enum {
			if r111grefAjvJSONEqual(value, e) {
				matched = true
				break
			}
		}
		if !matched {
			parts := make([]string, len(enum))
			for i, e := range enum {
				parts[i] = r111grefAjvJSONString(e)
			}
			out = append(out, fmt.Sprintf("%s must be one of %s", path, strings.Join(parts, ", ")))
		}
	}
	if not, ok := sch["not"]; ok {
		if len(w.errorsAny(value, not, r111grefHintChild(hint, "not"), path, nil, depth+1)) == 0 && r111grefIsSchema(not) {
			out = append(out, path+" must NOT be valid")
		}
	}
	if anyOf, ok := sch["anyOf"].([]interface{}); ok {
		var branchErrs []string
		valid := false
		for i, b := range anyOf {
			errs := w.errorsAny(value, b, r111grefHintIndex(r111grefHintChild(hint, "anyOf"), i), path, nil, depth+1)
			if len(errs) == 0 {
				valid = true
				break
			}
			branchErrs = append(branchErrs, errs...)
		}
		if !valid {
			out = append(out, branchErrs...)
			out = append(out, path+" must match a schema in anyOf")
		}
	}
	if oneOf, ok := sch["oneOf"].([]interface{}); ok {
		var branchErrs []string
		passing := 0
		for i, b := range oneOf {
			errs := w.errorsAny(value, b, r111grefHintIndex(r111grefHintChild(hint, "oneOf"), i), path, nil, depth+1)
			if len(errs) == 0 {
				passing++
			} else {
				branchErrs = append(branchErrs, errs...)
			}
		}
		if passing != 1 {
			out = append(out, branchErrs...)
			out = append(out, path+" must match exactly one schema in oneOf")
		}
	}
	if allOf, ok := sch["allOf"].([]interface{}); ok {
		for i, b := range allOf {
			out = w.errorsAny(value, b, r111grefHintIndex(r111grefHintChild(hint, "allOf"), i), path, out, depth+1)
		}
	}
	if cond, ok := sch["if"]; ok && r111grefIsSchema(cond) {
		branch := "else"
		if len(w.errorsAny(value, cond, r111grefHintChild(hint, "if"), path, nil, depth+1)) == 0 {
			branch = "then"
		}
		if bm, ok := sch[branch]; ok {
			if errs := w.errorsAny(value, bm, r111grefHintChild(hint, branch), path, nil, depth+1); len(errs) > 0 {
				out = append(out, errs...)
				out = append(out, fmt.Sprintf("%s must match %q schema", path, branch))
			}
		}
	}

	// Typed keyword groups, in Ajv's order.
	if f, ok := jsonNumber(value); ok {
		out = r111grefAppendNumberErrors(f, sch, path, out)
	} else if len(names) == 1 && names[0] == "number" && !typeOK && deferred {
		out = append(out, typeMessage)
	}
	if str, ok := value.(string); ok {
		out = r111grefAppendStringErrors(str, sch, path, out)
	} else if !typeOK && deferred && names[0] == "string" {
		out = append(out, typeMessage)
	}
	if arr, ok := value.([]interface{}); ok {
		out = w.appendArrayErrors(arr, sch, hint, path, out, depth)
	} else if !typeOK && deferred && names[0] == "array" {
		out = append(out, typeMessage)
	}
	if obj, ok := value.(map[string]interface{}); ok {
		out = w.appendObjectErrors(obj, sch, hint, path, out, depth)
	} else if !typeOK && deferred && names[0] == "object" {
		out = append(out, typeMessage)
	}
	return out
}

func r111grefSchemaBound(sch map[string]interface{}, key string) (float64, bool) {
	v, ok := sch[key]
	if !ok {
		return 0, false
	}
	return jsonNumber(v)
}

func r111grefAppendNumberErrors(f float64, sch map[string]interface{}, path string, out []string) []string {
	if m, has := r111grefSchemaBound(sch, "maximum"); has && f > m {
		out = append(out, fmt.Sprintf("%s must be <= %s", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "minimum"); has && f < m {
		out = append(out, fmt.Sprintf("%s must be >= %s", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "exclusiveMaximum"); has && f >= m {
		out = append(out, fmt.Sprintf("%s must be < %s", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "exclusiveMinimum"); has && f <= m {
		out = append(out, fmt.Sprintf("%s must be > %s", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "multipleOf"); has {
		// Ajv: multipleOf 0 never holds, and the quotient must equal
		// parseInt(quotient), which reads the number's string form: a quotient
		// of 1e21 or more prints in exponent form and fails.
		if q := f / m; m == 0 || q != math.Trunc(q) || math.Abs(q) >= 1e21 || math.IsInf(q, 0) {
			out = append(out, fmt.Sprintf("%s must be multiple of %s", path, formatJSNumber(m)))
		}
	}
	return out
}

func r111grefAppendStringErrors(str string, sch map[string]interface{}, path string, out []string) []string {
	n := utf8.RuneCountInString(str)
	if m, has := r111grefSchemaBound(sch, "maxLength"); has && float64(n) > m {
		out = append(out, fmt.Sprintf("%s must NOT have more than %s characters", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "minLength"); has && float64(n) < m {
		out = append(out, fmt.Sprintf("%s must NOT have fewer than %s characters", path, formatJSNumber(m)))
	}
	if pat, ok := sch["pattern"].(string); ok {
		if re, err := compileAjvPattern(pat); err == nil && !re.MatchString(str) {
			out = append(out, fmt.Sprintf("%s must match pattern \"%s\"", path, pat))
		}
	}
	return out
}

func (w *r111grefAjvWalker) appendArrayErrors(arr []interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	if m, has := r111grefSchemaBound(sch, "maxItems"); has && float64(len(arr)) > m {
		out = append(out, fmt.Sprintf("%s must NOT have more than %s items", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "minItems"); has && float64(len(arr)) < m {
		out = append(out, fmt.Sprintf("%s must NOT have fewer than %s items", path, formatJSNumber(m)))
	}
	out = w.appendItemsErrors(arr, sch, hint, path, out, depth)
	out = w.appendContainsError(arr, sch, hint, path, out, depth)
	out = r111grefAppendUniqueItemsError(arr, sch, path, out)
	if w.draft2020 {
		out = w.appendUnevaluatedItemsErrors(arr, sch, hint, path, out, depth)
	}
	return out
}

// appendUniqueItemsError mirrors Ajv's uniqueItems keyword: one error per
// array, "must NOT have duplicate items (items ## j and i are identical)".
// Arrays whose items schema declares only scalar types take Ajv's indexed fast
// path (scanning from the end, j is the later index); anything else compares
// pairs (largest i first, j below it).
func r111grefAppendUniqueItemsError(arr []interface{}, sch map[string]interface{}, path string, out []string) []string {
	if u, _ := sch["uniqueItems"].(bool); !u || len(arr) <= 1 {
		return out
	}
	msg := func(i, j int) string {
		return fmt.Sprintf("%s must NOT have duplicate items (items ## %d and %d are identical)", path, j, i)
	}
	var itemTypes []string
	if items, ok := sch["items"].(map[string]interface{}); ok {
		switch t := items["type"].(type) {
		case string:
			itemTypes = []string{t}
		case []interface{}:
			for _, e := range t {
				if name, ok := e.(string); ok {
					itemTypes = append(itemTypes, name)
				}
			}
		}
		if n, _ := items["nullable"].(bool); n {
			itemTypes = append(itemTypes, "null")
		}
	}
	optimize := len(itemTypes) > 0
	for _, t := range itemTypes {
		if t == "object" || t == "array" {
			optimize = false
		}
	}
	if optimize {
		seen := map[string]int{}
		for i := len(arr) - 1; i >= 0; i-- {
			wrong := true
			for _, t := range itemTypes {
				if matchesJSONType(arr[i], t) {
					wrong = false
					break
				}
			}
			if wrong {
				continue
			}
			key := r111grefAjvScalarKey(arr[i])
			if j, dup := seen[key]; dup {
				return append(out, msg(i, j))
			}
			seen[key] = i
		}
		return out
	}
	for i := len(arr) - 1; i >= 0; i-- {
		for j := i - 1; j >= 0; j-- {
			if r111grefAjvJSONEqual(arr[i], arr[j]) {
				return append(out, msg(i, j))
			}
		}
	}
	return out
}

// isSchema reports whether v is a schema (an object or a boolean).
func r111grefIsSchema(v interface{}) bool {
	switch v.(type) {
	case bool, map[string]interface{}:
		return true
	}
	return false
}

// ajvEscapeKey is escapeInstancePathKey with a fast path for a key without
// "~" or "/" (escapeInstancePathKey builds a Replacer per call, which was
// half the walk's time on object-heavy input).
func r111grefAjvEscapeKey(k string) string {
	if strings.IndexByte(k, '~') < 0 && strings.IndexByte(k, '/') < 0 {
		return k
	}
	return escapeInstancePathKey(k)
}

// appendContainsError mirrors Ajv's contains keyword. minContains and
// maxContains only apply under draft 2020-12 (Ajv2020 sets opts.next).
// Items are checked in order and the scan stops as soon as the outcome is
// known; when the keyword holds, the errors of the items that did not match
// are dropped, when it fails they are reported before the message.
func (w *r111grefAjvWalker) appendContainsError(arr []interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	contains, has := sch["contains"]
	if !has {
		return out
	}
	min, max, hasMax := 1.0, 0.0, false
	if w.draft2020 {
		if m, ok := r111grefSchemaBound(sch, "minContains"); ok {
			min = m
		}
		if m, ok := r111grefSchemaBound(sch, "maxContains"); ok {
			max, hasMax = m, true
		}
	}
	if !hasMax && min == 0 {
		return out
	}
	msg := fmt.Sprintf("%s must contain at least %s valid item(s)", path, formatJSNumber(min))
	if hasMax {
		msg = fmt.Sprintf("%s must contain at least %s and no more than %s valid item(s)", path, formatJSNumber(min), formatJSNumber(max))
		if min > max {
			return append(out, msg)
		}
	}
	var collected []string
	count := 0.0
	for i := range arr {
		errs := w.errorsAny(arr[i], contains, r111grefHintChild(hint, "contains"), fmt.Sprintf("%s/%d", path, i), nil, depth+1)
		if len(errs) > 0 {
			collected = append(collected, errs...)
			continue
		}
		count++
		if hasMax {
			if count > max {
				break
			}
		} else if count >= min {
			break
		}
	}
	if count >= min && (!hasMax || count <= max) {
		return out
	}
	out = append(out, collected...)
	return append(out, msg)
}

// errorsAny validates value against a schema that may be a boolean: true
// accepts everything, false reports "boolean schema is false".
func (w *r111grefAjvWalker) errorsAny(value interface{}, raw interface{}, hint interface{}, path string, out []string, depth int) []string {
	switch s := raw.(type) {
	case bool:
		if !s {
			out = append(out, path+" boolean schema is false")
		}
		return out
	case map[string]interface{}:
		return w.errors(value, s, hint, path, out, depth)
	}
	return out
}

func (w *r111grefAjvWalker) appendItemsErrors(arr []interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	elem := func(i int, s interface{}, h interface{}) {
		out = w.errorsAny(arr[i], s, h, fmt.Sprintf("%s/%d", path, i), out, depth+1)
	}
	if w.draft2020 {
		prefix := 0
		if pre, ok := sch["prefixItems"].([]interface{}); ok {
			for i, p := range pre {
				if i < len(arr) {
					elem(i, p, r111grefHintIndex(r111grefHintChild(hint, "prefixItems"), i))
				}
			}
			prefix = len(pre)
		}
		switch items := sch["items"].(type) {
		case bool:
			if !items && len(arr) > prefix {
				out = append(out, fmt.Sprintf("%s must NOT have more than %d items", path, prefix))
			}
		case map[string]interface{}:
			for i := prefix; i < len(arr); i++ {
				elem(i, items, r111grefHintChild(hint, "items"))
			}
		}
		return out
	}
	// Draft-07 evaluates additionalItems before items.
	if tuple, ok := sch["items"].([]interface{}); ok {
		switch add := sch["additionalItems"].(type) {
		case bool:
			if !add && len(arr) > len(tuple) {
				out = append(out, fmt.Sprintf("%s must NOT have more than %d items", path, len(tuple)))
			}
		case map[string]interface{}:
			for i := len(tuple); i < len(arr); i++ {
				elem(i, add, r111grefHintChild(hint, "additionalItems"))
			}
		}
	}
	switch items := sch["items"].(type) {
	case bool:
		if !items {
			for i := range arr {
				elem(i, items, nil)
			}
		}
	case map[string]interface{}:
		for i := range arr {
			elem(i, items, r111grefHintChild(hint, "items"))
		}
	case []interface{}:
		for i, it := range items {
			if i < len(arr) {
				elem(i, it, r111grefHintIndex(r111grefHintChild(hint, "items"), i))
			}
		}
	}
	return out
}

// appendUnevaluatedItemsErrors mirrors Ajv's unevaluatedItems (2020-12): the
// items that no prefixItems, items, contains or applicator subschema covered.
func (w *r111grefAjvWalker) appendUnevaluatedItemsErrors(arr []interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	un, has := sch["unevaluatedItems"]
	if !has {
		return out
	}
	evaluated, all := w.evaluatedItems(arr, sch, depth, false)
	if all {
		return out
	}
	switch u := un.(type) {
	case bool:
		if !u && evaluated < len(arr) {
			out = append(out, fmt.Sprintf("%s must NOT have more than %d items", path, evaluated))
		}
	case map[string]interface{}:
		for i := evaluated; i < len(arr); i++ {
			out = w.errors(arr[i], u, r111grefHintChild(hint, "unevaluatedItems"), fmt.Sprintf("%s/%d", path, i), out, depth+1)
		}
	}
	return out
}

// evaluatedItems reports how many leading items the schema evaluated, or that
// it evaluated all of them. top skips the schema's own unevaluatedItems.
func (w *r111grefAjvWalker) evaluatedItems(arr []interface{}, sch map[string]interface{}, depth int, nested bool) (int, bool) {
	saved, stop := w.visit(arr, depth)
	defer w.back(saved)
	if stop {
		return 0, false
	}
	leave, ok := w.enter(1, sch, depth)
	if !ok {
		return 0, false
	}
	defer leave()
	n := 0
	if pre, ok := sch["prefixItems"].([]interface{}); ok && len(pre) > n {
		n = len(pre)
	}
	if tuple, ok := sch["items"].([]interface{}); ok && len(tuple) > n {
		n = len(tuple)
	}
	switch sch["items"].(type) {
	case bool, map[string]interface{}:
		return len(arr), true
	}
	if _, ok := sch["unevaluatedItems"]; ok && nested {
		return len(arr), true
	}
	if c, ok := sch["contains"]; ok && len(arr) > 0 {
		matched := true
		for i := range arr {
			if len(w.errorsAny(arr[i], c, nil, "", nil, depth+1)) != 0 {
				matched = false
				break
			}
		}
		if matched {
			return len(arr), true
		}
	}
	merge := func(sub map[string]interface{}) bool {
		m, all := w.evaluatedItems(arr, sub, depth+1, true)
		if all {
			return true
		}
		if m > n {
			n = m
		}
		return false
	}
	if ref, ok := sch["$ref"].(string); ok {
		if resolved, _ := w.resolveRef(ref); resolved != nil && merge(resolved) {
			return len(arr), true
		}
	}
	if allOf, ok := sch["allOf"].([]interface{}); ok {
		for _, b := range allOf {
			if bm, ok := b.(map[string]interface{}); ok && merge(bm) {
				return len(arr), true
			}
		}
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		if branches, ok := sch[key].([]interface{}); ok {
			for _, b := range branches {
				if bm, ok := b.(map[string]interface{}); ok && len(w.errors(arr, bm, nil, "", nil, depth+1)) == 0 && merge(bm) {
					return len(arr), true
				}
			}
		}
	}
	if cond, ok := sch["if"].(map[string]interface{}); ok {
		branch := "else"
		if len(w.errors(arr, cond, nil, "", nil, depth+1)) == 0 {
			branch = "then"
			if merge(cond) {
				return len(arr), true
			}
		}
		if bm, ok := sch[branch].(map[string]interface{}); ok && merge(bm) {
			return len(arr), true
		}
	}
	return n, false
}

func (w *r111grefAjvWalker) appendObjectErrors(obj map[string]interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	if m, has := r111grefSchemaBound(sch, "maxProperties"); has && float64(len(obj)) > m {
		out = append(out, fmt.Sprintf("%s must NOT have more than %s properties", path, formatJSNumber(m)))
	}
	if m, has := r111grefSchemaBound(sch, "minProperties"); has && float64(len(obj)) < m {
		out = append(out, fmt.Sprintf("%s must NOT have fewer than %s properties", path, formatJSNumber(m)))
	}
	if req, ok := sch["required"].([]interface{}); ok {
		for _, r := range req {
			if name, ok := r.(string); ok {
				if _, exists := obj[name]; !exists {
					out = append(out, fmt.Sprintf("%s is missing required property %s", path, r111grefAjvJSONString(name)))
				}
			}
		}
	}
	if names, ok := sch["propertyNames"]; ok {
		for _, k := range r111grefSortedObjectKeys(obj) {
			if errs := w.errorsAny(k, names, r111grefHintChild(hint, "propertyNames"), path, nil, depth+1); len(errs) > 0 {
				out = append(out, errs...)
				out = append(out, path+" property name must be valid")
			}
		}
	}
	props, _ := sch["properties"].(map[string]interface{})
	patternSchemas, _ := sch["patternProperties"].(map[string]interface{})
	patternKeys := r111grefOrderedKeys(patternSchemas, r111grefHintChild(hint, "patternProperties"))
	patterns := make([]*regexp.Regexp, len(patternKeys))
	for i, p := range patternKeys {
		if re, err := compileAjvPattern(p); err == nil {
			patterns[i] = re
		}
	}
	extra := make([]string, 0, len(obj))
	for k := range obj {
		if _, declared := props[k]; declared {
			continue
		}
		matched := false
		for _, re := range patterns {
			if re != nil && re.MatchString(k) {
				matched = true
				break
			}
		}
		if !matched {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	switch add := sch["additionalProperties"].(type) {
	case bool:
		if !add {
			for _, k := range extra {
				out = append(out, fmt.Sprintf("%s has unexpected property %s", path, r111grefAjvJSONString(k)))
			}
		}
	case map[string]interface{}:
		for _, k := range extra {
			out = w.errors(obj[k], add, r111grefHintChild(hint, "additionalProperties"), path+"/"+r111grefAjvEscapeKey(k), out, depth+1)
		}
	}
	out = w.appendDependencyErrors(obj, sch["dependencies"], r111grefHintChild(hint, "dependencies"), "dependencies", path, out, depth)
	propsHint := r111grefHintChild(hint, "properties")
	for _, k := range r111grefOrderedKeys(props, propsHint) {
		if child, exists := obj[k]; exists {
			out = w.errorsAny(child, props[k], r111grefHintChild(propsHint, k), path+"/"+r111grefAjvEscapeKey(k), out, depth+1)
		}
	}
	for i, p := range patternKeys {
		if patterns[i] == nil {
			continue
		}
		var keys []string
		for k := range obj {
			if patterns[i].MatchString(k) {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = w.errorsAny(obj[k], patternSchemas[p], r111grefHintChild(r111grefHintChild(hint, "patternProperties"), p), path+"/"+r111grefAjvEscapeKey(k), out, depth+1)
		}
	}
	if w.draft2020 {
		out = w.appendDependencyErrors(obj, sch["dependentRequired"], nil, "dependentRequired", path, out, depth)
		out = w.appendDependencyErrors(obj, sch["dependentSchemas"], r111grefHintChild(hint, "dependentSchemas"), "dependentSchemas", path, out, depth)
		out = w.appendUnevaluatedPropertiesErrors(obj, sch, hint, path, out, depth)
	}
	return out
}

func r111grefSortedObjectKeys(obj map[string]interface{}) []string {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// appendDependencyErrors mirrors Ajv's dependencies / dependentRequired /
// dependentSchemas: property dependencies (arrays) first, one message per
// missing property, then schema dependencies.
func (w *r111grefAjvWalker) appendDependencyErrors(obj map[string]interface{}, raw interface{}, hint interface{}, keyword string, path string, out []string, depth int) []string {
	deps, _ := raw.(map[string]interface{})
	if len(deps) == 0 {
		return out
	}
	keys := r111grefOrderedKeys(deps, hint)
	for _, prop := range keys {
		list, ok := deps[prop].([]interface{})
		if !ok || len(list) == 0 {
			continue
		}
		if _, present := obj[prop]; !present {
			continue
		}
		names := make([]string, 0, len(list))
		for _, d := range list {
			names = append(names, cycleguard.Sprint(d))
		}
		noun := "properties"
		if len(list) == 1 {
			noun = "property"
		}
		msg := fmt.Sprintf("%s must have %s %s when property %s is present", path, noun, strings.Join(names, ", "), prop)
		for _, d := range list {
			if name, ok := d.(string); ok {
				if _, exists := obj[name]; !exists {
					out = append(out, msg)
				}
			}
		}
	}
	for _, prop := range keys {
		if _, isList := deps[prop].([]interface{}); isList {
			continue
		}
		if _, present := obj[prop]; !present {
			continue
		}
		out = w.errorsAny(obj, deps[prop], r111grefHintChild(hint, prop), path, out, depth+1)
	}
	return out
}

// appendUnevaluatedPropertiesErrors mirrors Ajv's unevaluatedProperties
// (2020-12): one error per property that no properties, patternProperties,
// additionalProperties or applicator subschema evaluated.
func (w *r111grefAjvWalker) appendUnevaluatedPropertiesErrors(obj map[string]interface{}, sch map[string]interface{}, hint interface{}, path string, out []string, depth int) []string {
	un, has := sch["unevaluatedProperties"]
	if !has {
		return out
	}
	evaluated, all := w.evaluatedProps(obj, sch, depth, false)
	if all {
		return out
	}
	for _, k := range r111grefSortedObjectKeys(obj) {
		if evaluated[k] {
			continue
		}
		switch u := un.(type) {
		case bool:
			if !u {
				out = append(out, path+" must NOT have unevaluated properties")
			}
		case map[string]interface{}:
			out = w.errors(obj[k], u, r111grefHintChild(hint, "unevaluatedProperties"), path+"/"+r111grefAjvEscapeKey(k), out, depth+1)
		}
	}
	return out
}

// evaluatedProps returns the property names the schema evaluated, or that it
// evaluated all of them. nested ignores the schema's own unevaluatedProperties
// at the top level only.
func (w *r111grefAjvWalker) evaluatedProps(obj map[string]interface{}, sch map[string]interface{}, depth int, nested bool) (map[string]bool, bool) {
	evaluated := map[string]bool{}
	saved, stop := w.visit(obj, depth)
	defer w.back(saved)
	if stop {
		return evaluated, false
	}
	leave, ok := w.enter(2, sch, depth)
	if !ok {
		return evaluated, false
	}
	defer leave()
	if props, ok := sch["properties"].(map[string]interface{}); ok {
		for k := range props {
			if _, present := obj[k]; present {
				evaluated[k] = true
			}
		}
	}
	if pp, ok := sch["patternProperties"].(map[string]interface{}); ok {
		for p := range pp {
			if re, err := compileAjvPattern(p); err == nil {
				for k := range obj {
					if re.MatchString(k) {
						evaluated[k] = true
					}
				}
			}
		}
	}
	switch sch["additionalProperties"].(type) {
	case bool, map[string]interface{}:
		return evaluated, true
	}
	if _, ok := sch["unevaluatedProperties"]; ok && nested {
		return evaluated, true
	}
	merge := func(sub map[string]interface{}) bool {
		m, all := w.evaluatedProps(obj, sub, depth+1, true)
		if all {
			return true
		}
		for k := range m {
			evaluated[k] = true
		}
		return false
	}
	if ref, ok := sch["$ref"].(string); ok {
		if resolved, _ := w.resolveRef(ref); resolved != nil && merge(resolved) {
			return evaluated, true
		}
	}
	if allOf, ok := sch["allOf"].([]interface{}); ok {
		for _, b := range allOf {
			if bm, ok := b.(map[string]interface{}); ok && merge(bm) {
				return evaluated, true
			}
		}
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		if branches, ok := sch[key].([]interface{}); ok {
			for _, b := range branches {
				if bm, ok := b.(map[string]interface{}); ok && len(w.errors(obj, bm, nil, "", nil, depth+1)) == 0 && merge(bm) {
					return evaluated, true
				}
			}
		}
	}
	if cond, ok := sch["if"].(map[string]interface{}); ok {
		branch := "else"
		if len(w.errors(obj, cond, nil, "", nil, depth+1)) == 0 {
			branch = "then"
			if merge(cond) {
				return evaluated, true
			}
		}
		if bm, ok := sch[branch].(map[string]interface{}); ok && merge(bm) {
			return evaluated, true
		}
	}
	if ds, ok := sch["dependentSchemas"].(map[string]interface{}); ok {
		// In key order: the result does not depend on the order, but which
		// subschemas are walked before an early return does, and the memo
		// (storeMemo) needs a walk that is a function of its inputs.
		for _, prop := range r111grefOrderedKeys(ds, nil) {
			sub := ds[prop]
			if _, present := obj[prop]; !present {
				continue
			}
			if bm, ok := sub.(map[string]interface{}); ok && merge(bm) {
				return evaluated, true
			}
		}
	}
	return evaluated, false
}
