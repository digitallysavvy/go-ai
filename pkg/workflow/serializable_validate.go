package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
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
//
//  2. A step either moves to a child of the current value (a data edge: the
//     tree gets smaller) or stays on the same value (a "$ref", allOf, anyOf,
//     oneOf, not, if/then/else: a schema edge). A run of schema edges on one
//     value repeats a (schema node, value) pair or ends: w.active holds the
//     pairs on the current path, keyed by the schema's map identity and the
//     value's container identity (a map or slice: pointer, length, type; a
//     leaf has none, so a leaf pair is the schema alone: no value of any kind
//     is hashed). A repeated pair is a loop that adds no constraint and is
//     skipped.
//
//  3. Backstops that fail closed (one "too complex" issue, never a silent
//     accept): the schema applications to one value in one visit are capped
//     at ajvRunSteps (a schema DAG that doubles at every level has no loop and
//     takes 2^n steps on every value), w.steps at ajvBaseSteps +
//     ajvStepsPerValue per value of the input, and the hop depth at
//     ajvMaxDepth (stack size). Limit: a DAG that doubles across data edges
//     (each level a property of the one before) visits a value at depth d
//     2^d times in short runs; the memo (4) makes that linear.
//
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
//  5. Issues are built without text (ajvPath, ajvIssue): a violation is a
//     parent-linked path node and a message, and text is made only for the
//     issues the 1 MiB cap keeps, so data n levels deep that fails at every
//     level costs O(n) and not O(n^2). The alternatives of anyOf, oneOf and
//     contains report into the one shared slice and a block that holds cuts
//     it back (ajvTruncate, which says why a cut never touches an issue a
//     memo entry holds).
//
// A "$ref" pointer into the document that does not resolve is an issue, as
// Ajv fails to compile such a schema (MissingRefError) and v0.5.2 rejected the
// input.
func collectActionableErrors(value interface{}, sch map[string]interface{}, hint interface{}, path string) []string {
	return ajvCollect(value, sch, hint, path, ajvOptions{})
}

// ajvViewIssue is the issue for an error of ajvInputView: the input cannot be
// sent (an encode error), nests past the depth limit, or holds a cycle.
func ajvViewIssue(err error, path string) string {
	var ee *ajvEncodeError
	if errwalk.AsTarget(err, &ee) {
		return ee.issue(path)
	}
	if errwalk.Is(err, cycleguard.ErrTooDeep) {
		return path + " must not be nested more than 10000 levels deep"
	}
	if errwalk.Is(err, errAjvViewTooLarge) {
		return path + " is too large to validate (shared values repeat in its JSON form)"
	}
	return path + " must not contain a reference cycle"
}

// ajvOptions are test-only settings of one walk; production passes the zero
// value.
type ajvOptions struct {
	memoOff bool // walk without the memo (the tests that compare the two)
	budget  int  // > 0: the step budget instead of the per-value one
}

// ajvCollect is collectActionableErrors with test-only options.
func ajvCollect(value interface{}, sch map[string]interface{}, hint interface{}, path string, opt ajvOptions) []string {
	view, n, err := ajvInputView(value)
	if err != nil {
		return []string{ajvViewIssue(err, path)}
	}
	w := &ajvWalker{root: sch, rootHint: hint, budget: ajvBaseSteps + ajvStepsPerValue*n, hook: ajvHook, memoOn: !opt.memoOff}
	if opt.budget > 0 {
		w.budget = opt.budget
	}
	if d, ok := sch["$schema"].(string); ok && strings.TrimSuffix(d, "#") == "https://json-schema.org/draft/2020-12/schema" {
		w.draft2020 = true
	}
	out := w.errors(view, sch, hint, ajvRootPath(path), nil, 0)
	// The memo keys containers by address: the view, which holds them all,
	// stays alive for the whole walk.
	runtime.KeepAlive(view)
	if w.missingRef != "" {
		out = append(out, ajvIssue{msg: fmt.Sprintf("can't resolve reference %s from id #", w.missingRef)})
	}
	if w.exceeded {
		// The issues so far are a partial walk (an exponential schema DAG
		// repeats one issue thousands of times): report the backstop alone.
		return []string{path + " is too deeply nested or too complex to validate"}
	}
	if ajvIssueSink != nil {
		ajvIssueSink(out)
	}
	return ajvBoundIssues(out)
}

// ajvIssueSink, when set, sees the issues of every call before the cap cuts
// them and before any text is built. Tests only (the v0.5.2 matrix reads the
// instance paths of a capped result through it without building hundreds of
// MB of text); production never sets it (one comparison per call).
var ajvIssueSink func(issues []ajvIssue)

// ajvMaxIssueBytes bounds the issue text of one call. Ajv reports every
// violation (allErrors) with its full instance path, so data nested n levels
// deep that fails at every level gives n issues of up to n segments: 100 MB
// of text for a 10000-level input of 60 KB. The issues past the bound are
// counted, not listed.
const ajvMaxIssueBytes = 1 << 20

// ajvIssueBytesOverride, when non-zero, replaces ajvMaxIssueBytes. Tests only:
// the v0.5.2 matrix oracle lifts it to read the whole issue list of a capped
// result; production never writes it (one atomic load per call).
var ajvIssueBytesOverride atomic.Int64

// ajvBoundIssues keeps the leading issues whose text fits in
// ajvMaxIssueBytes and replaces the rest by "and <n> more issues". Only the
// kept issues are turned into text.
func ajvBoundIssues(out []ajvIssue) []string {
	limit := ajvMaxIssueBytes
	if o := ajvIssueBytesOverride.Load(); o != 0 {
		limit = int(o)
	}
	total, keep := 0, len(out)
	for i, is := range out {
		total += is.len() + 2
		if total > limit && i > 0 {
			keep = i
			break
		}
	}
	texts := make([]string, 0, keep+1)
	for _, is := range out[:keep] {
		texts = append(texts, is.String())
	}
	if keep < len(out) {
		texts = append(texts, fmt.Sprintf("and %d more issues", len(out)-keep))
	}
	return texts
}

type ajvWalker struct {
	root      map[string]interface{}
	rootHint  interface{}
	draft2020 bool
	// active is the set of (schema, value) pairs being evaluated on the
	// current path. A pair that comes up again before it is done depends on
	// itself (a "$ref" loop that never consumes the value), which Ajv would
	// follow until the stack overflows: it adds nothing here. A depth cap
	// alone does not stop a loop with two branches (2^64 steps).
	active map[ajvKey]struct{}
	// steps counts schema applications; budget is the most one call may make.
	steps, budget int
	// exceeded is set when the step or depth backstop ended the walk.
	exceeded bool
	// missingRef is the first local "$ref" pointer that did not resolve.
	missingRef string
	// cur is the value the walk is on and run the schema applications made
	// to it since the walk last moved onto it along a data edge (from its
	// parent); a schema edge keeps cur and adds to run.
	cur ajvValueID
	run int
	// hook is ajvHook when the walk started (tests only; nil costs one
	// comparison per step).
	hook func(ev ajvEvent)
	// The memo (see storeMemo). memoOn is false only in tests. skips counts
	// the repeats enter skipped (every walk kind); virt counts the steps the
	// walk would have taken without the memo (saturating); peak is the
	// deepest hop since it was last reset; memoBytes approximates what the
	// entries hold.
	memoOn    bool
	memo      map[ajvMemoKey]ajvMemoEntry
	memoBytes int
	// clean holds the applications that found no issue, keyed without the
	// instance path (r113dag): an issue-free result does not depend on the
	// path, so a container shared by many paths is applied once.
	clean map[ajvMemoKey]ajvMemoEntry
	// memoRefs counts the times a memo entry's issues came to share a backing
	// array with a slice the walk goes on appending to: an entry stored (it is
	// a subslice of the walk's out) or replayed as the whole of out.
	memoRefs int
	skips    int
	virt     int
	peak     int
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
type ajvMemoKey struct {
	sch  uintptr
	val  ajvValueID
	hint uintptr
	plen int
	tail string
}

// ajvCleanMemoMinSteps is the size (applications the walk would take without
// the memo) from which an issue-free application is remembered without its
// path: smaller ones cost less to walk again than to remember, so an
// ordinary input allocates nothing for it, and a shared DAG pays at most this
// many steps per node of the lowest levels.
const ajvCleanMemoMinSteps = 64

// ajvMemoTail is how many trailing bytes of the path the key holds.
const ajvMemoTail = 32

func ajvMemoKeyOf(sch map[string]interface{}, id ajvValueID, hint interface{}, path *ajvPath) ajvMemoKey {
	return ajvMemoKey{sch: reflect.ValueOf(sch).Pointer(), val: id, hint: ajvHintID(hint), plen: path.len(), tail: path.tail(ajvMemoTail)}
}

// ajvMemoEntry is what an application gave: its issues (cap == len, shared
// by every replay, never written to), the steps it would take without the
// memo (virt), the applications it made to the container itself, its own
// included (run), and its deepest hop below its start (reach).
type ajvMemoEntry struct {
	path   *ajvPath
	issues []ajvIssue
	virt   int
	run    int
	reach  int
}

const (
	// ajvMemoMaxBytes bounds what the memo holds (paths and entries); past it
	// no entry is stored (the walk is the same, only slower).
	ajvMemoMaxBytes = 64 << 20
	// ajvMemoEntryBytes is the approximate size of one entry with its map
	// slot.
	ajvMemoEntryBytes = 160
)

// ajvHintID is the identity of the order hint of a schema node: the
// *jsonorder.Object hintChild reads, or 0 (any other hint orders nothing).
func ajvHintID(hint interface{}) uintptr {
	if o, ok := hint.(*jsonorder.Object); ok && o != nil {
		return reflect.ValueOf(o).Pointer()
	}
	return 0
}

// ajvSatAdd is a + b for b >= 0, saturating at math.MaxInt.
func ajvSatAdd(a, b int) int {
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

// ajvValueID identifies the value a step applies a schema to: a map or slice
// by pointer, length and type; every other value is a leaf (it has no
// children, so the walk never leaves it along a data edge).
type ajvValueID struct {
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
type ajvEvent struct {
	kind  byte
	key   ajvKey
	depth int
	data  bool
	run   int
	steps int
}

// ajvHook, when set, sees every event of every walk that starts after it is
// set. It is a test hook (the invariant test); it is not safe to set while a
// walk runs.
var ajvHook func(ev ajvEvent)

const (
	// ajvBaseSteps and ajvStepsPerValue bound the schema applications of one
	// call: an ordinary input uses a few per value.
	ajvBaseSteps     = 20000
	ajvStepsPerValue = 200
	// ajvRunSteps bounds the schema applications to one value in one visit
	// (a run of schema edges: $ref, allOf, anyOf, oneOf, not, if/then/else).
	// A schema DAG that doubles at every level applies 2^n schemas to every
	// value with no loop; this cap ends it at the first value instead of
	// letting it spend the whole per-call budget (20000 + 200 per value),
	// which grows with the input. An ordinary schema applies at most a few
	// hundred (a 100-branch anyOf applies 101).
	ajvRunSteps = 20000
	// ajvMaxDepth bounds the hops (data and schema edges) of one path: 10000
	// levels of data with a few schema edges each, within the goroutine stack.
	ajvMaxDepth = 100000
)

// visit counts one schema application to value and reports whether the walk
// must stop. It moves w.cur onto value; the caller passes saved to w.back
// when the application is done (a data edge restores the parent's run).
func (w *ajvWalker) visit(value interface{}, depth int) (saved ajvSaved, stop bool) {
	if w.exceeded {
		return ajvSaved{}, true
	}
	id := ajvIdentity(value)
	// A leaf has no children, so a step from a leaf stays on it; a step
	// between containers stays on the value only when it is the same
	// container (a child equal to its parent would be a cycle).
	data := id != w.cur && (!id.leaf || !w.cur.leaf)
	if data {
		saved = ajvSaved{set: true, cur: w.cur, run: w.run}
		w.cur, w.run = id, 0
	}
	w.steps++
	w.run++
	w.virt = ajvSatAdd(w.virt, 1)
	if depth > w.peak {
		w.peak = depth
	}
	if w.steps > w.budget || w.run > ajvRunSteps || depth > ajvMaxDepth {
		w.exceeded = true
	}
	if w.hook != nil {
		w.hook(ajvEvent{kind: 's', depth: depth, data: data, run: w.run, steps: w.steps})
	}
	return saved, w.exceeded
}

// ajvSaved is the walk position a data edge left.
type ajvSaved struct {
	set bool
	cur ajvValueID
	run int
}

// back returns to the position visit saved.
func (w *ajvWalker) back(s ajvSaved) {
	if s.set {
		w.cur, w.run = s.cur, s.run
	}
}

func ajvIdentity(value interface{}) ajvValueID {
	switch t := value.(type) {
	case map[string]interface{}:
		if t != nil {
			return ajvValueID{ptr: reflect.ValueOf(t).Pointer(), n: len(t), typ: ajvMapType}
		}
	case []interface{}:
		if t != nil {
			return ajvValueID{ptr: reflect.ValueOf(t).Pointer(), n: len(t), typ: ajvSliceType}
		}
	}
	return ajvValueID{leaf: true}
}

var (
	ajvMapType   = reflect.TypeOf(map[string]interface{}{})
	ajvSliceType = reflect.TypeOf([]interface{}{})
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
func ajvInputView(value interface{}) (view interface{}, n int, err error) {
	st := &ajvViewState{path: cycleguard.New()}
	view, _, _, err = st.viewMemo(value)
	var ee *ajvEncodeError
	if errwalk.AsTarget(err, &ee) {
		// Walk again recording the instance path (only now: it costs a
		// string per level); keep the first error if the second walk does
		// not end at the same kind of error.
		again := &ajvViewState{path: cycleguard.New(), track: true}
		if _, _, _, err2 := again.viewMemo(value); errwalk.AsTarget(err2, &ee) {
			err = err2
		}
	}
	return view, st.n, err
}

// ajvViewState is the state of one input-view walk: the value count, the
// cycle guard and the instance path down to the current value (segments,
// already escaped; the path text is only built for an issue).
type ajvViewState struct {
	n     int
	path  *cycleguard.Path
	track bool // record segs (the walk after an encode error)
	segs  []string
	// done memoizes the generic maps and slices whose view was built without
	// error (r113dag): a caller can share one container by 2^k paths, and a
	// walk that only guards the current path visits it once per path. The
	// view of a container does not depend on the path down to it (the issue
	// path of an error is only read when the walk fails, and a failed walk
	// stores nothing), except for the nesting limit: reach is the number of
	// path levels the subtree needs, checked again at every hit. steps counts
	// the values actually visited (not memo hits).
	done  map[ajvViewKey]ajvViewDone
	steps int
	// budget counts the JSON values of the typed subtrees marshaled so far
	// (see marshaledTooLarge).
	budget *cycleguard.Budget
}

// ajvViewKey identifies a non-empty generic container by address and length,
// as cycleguard.Path does.
type ajvViewKey struct {
	ptr uintptr
	len int
	typ reflect.Type
}

type ajvViewDone struct {
	view    interface{}
	changed bool
	n       int // values of the subtree, one per path (the step budget counts paths), saturated
	reach   int // path levels the subtree needs below its parent (cycleguard.Path.Depth rule)
}

// ajvViewMemoAfter is the number of visited values after which the view starts
// to remember finished containers. A tree of an ordinary input (decoded JSON
// is one) finishes before it and allocates no memo; a shared DAG pays at most
// this many extra visits, then each container once more.
const ajvViewMemoAfter = 32768

// ajvMaxCount saturates the value count so the budget never overflows int.
const ajvMaxCount = (math.MaxInt - ajvBaseSteps) / ajvStepsPerValue

func (st *ajvViewState) addCount(c int) {
	if c > ajvMaxCount-st.n {
		st.n = ajvMaxCount
		return
	}
	st.n += c
}

// ajvEncodeError reports a value in the input that encoding/json cannot
// encode: a json.Marshaler (or encoding.TextMarshaler) that panicked or
// failed, a func, a chan, NaN or an infinity, an invalid json.Number, a map
// with an unsupported key type. The input cannot be serialized, so it is an
// issue at that path: not a crash and not a silently accepted leaf. The
// message names the type only, never the value or the encoder's error text
// (both are caller data of any size).
type ajvEncodeError struct {
	at       string // instance path below the root, "" or "/a/0"
	v        interface{}
	panicked bool
	panicMsg string // ajvPanicText of the panic value
}

func (e *ajvEncodeError) Error() string { return e.issue("data") }

func (e *ajvEncodeError) issue(root string) string {
	if e.panicked {
		return cycleguard.Sprintf("%s%s must be JSON-encodable (encoding %T panicked: %s)", root, e.at, e.v, e.panicMsg)
	}
	return cycleguard.Sprintf("%s%s must be JSON-encodable (encoding %T failed)", root, e.at, e.v)
}

func (st *ajvViewState) encodeError(v interface{}, panicked bool) error {
	at := ""
	if len(st.segs) > 0 {
		at = "/" + strings.Join(st.segs, "/")
	}
	return &ajvEncodeError{at: at, v: v, panicked: panicked}
}

// panicError reports a caller marshaler that panicked with pv.
func (st *ajvViewState) panicError(v, pv interface{}) error {
	e := st.encodeError(v, true).(*ajvEncodeError)
	e.panicMsg = ajvPanicText(pv)
	return e
}

// ajvCount returns the number of values in a generic JSON value (the output of
// json.Unmarshal: a tree, at most 10000 levels deep) and its depth (a scalar
// is 0, a container 1 more than its deepest element).
func ajvCount(v interface{}) (n, depth int) {
	n = 1
	switch t := v.(type) {
	case map[string]interface{}:
		depth = 1
		for _, e := range t {
			c, d := ajvCount(e)
			n += c
			if d+1 > depth {
				depth = d + 1
			}
		}
	case []interface{}:
		depth = 1
		for _, e := range t {
			c, d := ajvCount(e)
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
func ajvCoerceUTF8(s string) string {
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
func (st *ajvViewState) viewMemo(v interface{}) (interface{}, bool, int, error) {
	var key ajvViewKey
	switch t := v.(type) {
	case map[string]interface{}:
		if len(t) > 0 {
			key = ajvViewKey{reflect.ValueOf(v).Pointer(), len(t), ajvMapType}
		}
	case []interface{}:
		if len(t) > 0 {
			key = ajvViewKey{reflect.ValueOf(v).Pointer(), len(t), ajvSliceType}
		}
	}
	if key.typ != nil {
		if d, ok := st.done[key]; ok {
			// Done and clean, so not on the path (a container on the path is
			// not done yet and Enter reports the cycle).
			if st.path.Depth()+d.reach > cycleguard.MaxDepth {
				return nil, false, 0, cycleguard.ErrTooDeep
			}
			st.addCount(d.n)
			return d.view, d.changed, d.reach, nil
		}
	}
	before := st.n
	st.steps++
	view, changed, reach, err := st.view(v)
	if err == nil && key.typ != nil && st.steps > ajvViewMemoAfter {
		if st.done == nil {
			st.done = make(map[ajvViewKey]ajvViewDone)
		}
		st.done[key] = ajvViewDone{view: view, changed: changed, n: st.n - before, reach: reach}
	}
	return view, changed, reach, err
}

// view builds the view of one value whose children go through viewMemo; reach
// is the path levels the value needs (a non-empty container 1 + its deepest
// child, a value below a marshaler its decoded depth, a scalar 0).
func (st *ajvViewState) view(v interface{}) (interface{}, bool, int, error) {
	st.addCount(1)
	switch t := v.(type) {
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return v, false, 0, nil
	case string:
		if c := ajvCoerceUTF8(t); c != t {
			return c, true, 0, nil
		}
		return v, false, 0, nil
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, false, 0, st.encodeError(v, false) // encoding/json: UnsupportedValueError
		}
		return v, false, 0, nil
	case float32:
		if math.IsNaN(float64(t)) || math.IsInf(float64(t), 0) {
			return nil, false, 0, st.encodeError(v, false)
		}
		return v, false, 0, nil
	case json.Number:
		if _, ok, _, _ := ajvMarshal(t); !ok {
			return nil, false, 0, st.encodeError(v, false) // not a JSON number
		}
		return v, false, 0, nil
	case map[string]interface{}:
		if t == nil {
			return nil, true, 0, nil // encodes as null
		}
		ref, err := st.path.Enter(v)
		if err != nil {
			return nil, false, 0, err
		}
		defer st.path.Leave(ref)
		reach := 0
		for k := range t {
			if !utf8.ValidString(k) {
				return st.viewCoercedKeys(t)
			}
		}
		var out map[string]interface{}
		for k, e := range t {
			if st.track {
				st.segs = append(st.segs, ajvEscapeKey(k))
			}
			ne, changed, r, err := st.viewMemo(e)
			if st.track {
				st.segs = st.segs[:len(st.segs)-1]
			}
			if err != nil {
				return nil, false, 0, err
			}
			reach = max(reach, r)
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
		if len(t) > 0 {
			reach++ // an empty container is not on the path (cycleguard.Path.Enter)
		}
		if out != nil {
			return out, true, reach, nil
		}
		return v, false, reach, nil
	case []interface{}:
		if t == nil {
			return nil, true, 0, nil // encodes as null
		}
		ref, err := st.path.Enter(v)
		if err != nil {
			return nil, false, 0, err
		}
		defer st.path.Leave(ref)
		var out []interface{}
		reach := 0
		for i, e := range t {
			if st.track {
				st.segs = append(st.segs, strconv.Itoa(i))
			}
			ne, changed, r, err := st.viewMemo(e)
			if st.track {
				st.segs = st.segs[:len(st.segs)-1]
			}
			if err != nil {
				return nil, false, 0, err
			}
			reach = max(reach, r)
			if changed {
				if out == nil {
					out = append([]interface{}(nil), t...)
				}
				out[i] = ne
			}
		}
		if len(t) > 0 {
			reach++ // an empty container is not on the path (cycleguard.Path.Enter)
		}
		if out != nil {
			return out, true, reach, nil
		}
		return v, false, reach, nil
	}
	if st.marshaledTooLarge(v) {
		return nil, false, 0, errAjvViewTooLarge
	}
	b, ok, pv, panicked := ajvMarshal(v)
	if panicked {
		return nil, false, 0, st.panicError(v, pv)
	}
	if !ok {
		return nil, false, 0, st.encodeError(v, false)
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
			return nil, false, 0, cycleguard.ErrTooDeep
		}
	}
	// The subtree is walked as the decoded value: count its values for the
	// step budget (one per value, as for a generic input), and its depth
	// below this point counts against the same nesting limit as the rest of
	// the input (json.Unmarshal of the whole input would fail past it).
	c, depth := ajvCount(out)
	if st.path.Depth()+depth > cycleguard.MaxDepth {
		return nil, false, 0, cycleguard.ErrTooDeep
	}
	st.addCount(c - 1)
	return out, true, depth, nil
}

// viewCoercedKeys is the view of a map with a key that is not valid UTF-8.
// encoding/json writes the keys sorted by their Go bytes and coerces each to
// valid UTF-8, so two keys can become one; the decoder keeps the last, which
// is the one whose Go key sorts last.
func (st *ajvViewState) viewCoercedKeys(t map[string]interface{}) (interface{}, bool, int, error) {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]interface{}, len(t))
	reach := 0
	for _, k := range keys {
		ck := ajvCoerceUTF8(k)
		if st.track {
			st.segs = append(st.segs, ajvEscapeKey(ck))
		}
		ne, _, r, err := st.viewMemo(t[k])
		if st.track {
			st.segs = st.segs[:len(st.segs)-1]
		}
		if err != nil {
			return nil, false, 0, err
		}
		reach = max(reach, r)
		out[ck] = ne
	}
	return out, true, reach + 1, nil
}

// ajvMarshal is json.Marshal that reports a panicking MarshalJSON (or
// MarshalText) instead of crashing; ok is false for a value that does not
// encode (a func, a chan, NaN, a MarshalJSON error), and pv is the panic
// value when one panicked (the rule: ajvCallerPanic).
func ajvMarshal(v interface{}) (b []byte, ok bool, pv interface{}, panicked bool) {
	var err error
	// A value that reaches itself through pointers alone is an error from
	// encoding/json up to Go 1.26; Go 1.27's encoder would not stop on it.
	if cycleguard.CheckEncode(v) != nil {
		return nil, false, nil, false
	}
	if f := guard.Call("MarshalJSON", func() { b, err = json.Marshal(v) }); f != nil {
		ajvCallerPanic(f)
		return nil, false, f.Value, true
	}
	return b, err == nil, nil, false
}

// ajvCallerPanic is the one fault rule of this file, shared by ajvMarshal,
// ajvJSONString and ajvJSONEqual. Each runs under guard.Call a call that runs
// only encoding/json and the caller's MarshalJSON / MarshalText methods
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
//
// The value is the fault's own (guard.Fault.Value, the object the caller
// panicked with): it is compared by identity, and errors.Is, which calls the
// caller's own Is / Unwrap methods, runs isolated (a method that panics or ends
// the goroutine is not the sentinel).
func ajvCallerPanic(f *guard.Fault) {
	if f.Kind != guard.Panic {
		return
	}
	if f.ValueIs(http.ErrAbortHandler) {
		panic(f.Value)
	}
	e, ok := f.Value.(error)
	if !ok {
		return
	}
	wrapped := false
	if g := guard.CallIsolated(context.Background(), "panic value Is", func() { wrapped = errwalk.Is(e, http.ErrAbortHandler) }, nil); g == nil && wrapped {
		panic(f.Value)
	}
}

// ajvMaxPanicText bounds the panic text an issue quotes.
const ajvMaxPanicText = 120

// ajvPanicText is the bounded text of a caller's panic value for an issue: a
// string or an error's message, a bool or a number; any other value (a map, a
// struct, a self-referencing value) by its type only, never printed with %v.
// The text is cut at ajvMaxPanicText bytes.
func ajvPanicText(p interface{}) (s string) {
	// Once per reported issue, never per value: isolated, so an Error method
	// that ends the goroutine is survived too.
	if f := guard.CallIsolated(context.Background(), "panic value text", func() {
		switch t := p.(type) {
		case string:
			s = strconv.Quote(ajvCut(t))
		case error:
			s = strconv.Quote(ajvCut(t.Error()))
		case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			s = cycleguard.Sprint(t)
		default:
			s = cycleguard.Sprintf("a %T", p)
		}
	}, nil); f != nil {
		ajvCallerPanic(f)
		s = cycleguard.Sprintf("a %T", p) // its Error method panicked too
	}
	return s
}

func ajvCut(s string) string {
	if len(s) <= ajvMaxPanicText {
		return s
	}
	cut := ajvMaxPanicText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

// ajvJSONString is jsonString that survives a panicking MarshalJSON
// (ajvCallerPanic).
func ajvJSONString(v interface{}) (s string) {
	if f := guard.Call("MarshalJSON", func() { s = jsonString(v) }); f != nil {
		ajvCallerPanic(f)
		return cycleguard.Sprintf("%T", v)
	}
	return s
}

// ajvJSONEqual is Ajv's equal (fast-deep-equal) on JSON values: numbers by
// value (a JSON number is a double: 1e3 equals 1000, -0 equals 0, and two
// integers past 2^53 that round to the same double are equal, as they are
// once the input is sent), strings, booleans and null by value, objects and
// arrays member by member. Any other value (none reaches it from the input
// view) is compared by its encoding, under a recover (a panicking MarshalJSON
// equals nothing).
func ajvJSONEqual(a, b interface{}) (eq bool) {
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
			if !has || !ajvJSONEqual(xv, yv) {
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
			if !ajvJSONEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	switch b.(type) {
	case nil, bool, string, map[string]interface{}, []interface{}:
		return false
	}
	if f := guard.Call("MarshalJSON", func() { eq = jsonEqual(a, b) }); f != nil {
		ajvCallerPanic(f)
		return false
	}
	return eq
}

// ajvScalarKey is the key Ajv's typed uniqueItems fast path gives a scalar
// item (its String() form: numbers by value, so 1e3 and 1000, -0 and 0 are the
// same item).
func ajvScalarKey(v interface{}) string {
	if f, ok := jsonNumber(v); ok {
		if f == 0 {
			f = 0 // -0 prints as 0
		}
		return "n" + strconv.FormatFloat(f, 'g', -1, 64)
	}
	return ajvJSONString(v)
}

// ajvKey identifies a schema applied to a value: the schema's map, the value's
// container (a leaf has no identity of its own) and which walk (errors, evaluated items or
// evaluated properties) is applying it.
type ajvKey struct {
	kind byte
	sch  uintptr
	val  ajvValueID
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
func (w *ajvWalker) enter(kind byte, sch map[string]interface{}, depth int) (leave func(), ok bool) {
	key := ajvKey{kind: kind, sch: reflect.ValueOf(sch).Pointer(), val: w.cur}
	if _, on := w.active[key]; on {
		w.skips++
		if w.hook != nil {
			w.hook(ajvEvent{kind: 'r', key: key, depth: depth})
		}
		return nil, false
	}
	if w.active == nil {
		w.active = map[ajvKey]struct{}{}
	}
	w.active[key] = struct{}{}
	if w.hook != nil {
		w.hook(ajvEvent{kind: 'e', key: key, depth: depth})
		return func() {
			delete(w.active, key)
			w.hook(ajvEvent{kind: 'l', key: key, depth: depth})
		}, true
	}
	return func() { delete(w.active, key) }, true
}

func hintChild(hint interface{}, key string) interface{} {
	o, _ := hint.(*jsonorder.Object)
	if o == nil {
		return nil
	}
	v, _ := o.Get(key)
	return v
}

func hintIndex(hint interface{}, i int) interface{} {
	arr, _ := hint.([]interface{})
	if i < 0 || i >= len(arr) {
		return nil
	}
	return arr[i]
}

// orderedKeys returns the keys of m: those the hint lists first in hint order,
// then the rest sorted.
func orderedKeys(m map[string]interface{}, hint interface{}) []string {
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
func (w *ajvWalker) resolveRef(ref string) (map[string]interface{}, interface{}) {
	m, hint, missing := w.lookupRef(ref)
	if missing && w.missingRef == "" {
		w.missingRef = ref
	}
	return m, hint
}

func (w *ajvWalker) lookupRef(ref string) (m map[string]interface{}, hint interface{}, missing bool) {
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
			hint = hintChild(hint, part)
		case []interface{}:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(c) {
				return nil, nil, true
			}
			cur = c[i]
			hint = hintIndex(hint, i)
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

func hasAny(sch map[string]interface{}, keys ...string) bool {
	for _, k := range keys {
		if _, ok := sch[k]; ok {
			return true
		}
	}
	return false
}

var (
	numberKeys = []string{"maximum", "minimum", "exclusiveMaximum", "exclusiveMinimum", "multipleOf"}
	stringKeys = []string{"maxLength", "minLength", "pattern"}
	arrayKeys  = []string{"maxItems", "minItems", "additionalItems", "items", "prefixItems", "contains", "uniqueItems"}
	objectKeys = []string{"maxProperties", "minProperties", "required", "propertyNames", "additionalProperties", "dependencies", "properties", "patternProperties"}
	// Keywords only Ajv2020 registers.
	array2020Keys  = []string{"maxContains", "minContains", "unevaluatedItems"}
	object2020Keys = []string{"dependentRequired", "dependentSchemas", "unevaluatedProperties"}
)

func groupKeys(typeName string, draft2020 bool) []string {
	switch typeName {
	case "number":
		return numberKeys
	case "string":
		return stringKeys
	case "array":
		if draft2020 {
			return append(append([]string{}, arrayKeys...), array2020Keys...)
		}
		return arrayKeys
	case "object":
		if draft2020 {
			return append(append([]string{}, objectKeys...), object2020Keys...)
		}
		return objectKeys
	}
	return nil
}

func schemaTypeNames(sch map[string]interface{}) []string {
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

func (w *ajvWalker) errors(value interface{}, sch map[string]interface{}, hint interface{}, path *ajvPath, out []ajvIssue, depth int) []ajvIssue {
	return w.errorsAt(value, sch, hint, path, out, depth, false)
}

// errorsAt is errors; memo marks an application through "$ref", the one
// keyword that can bring a schema node back to the same value and path along
// two routes (a node elsewhere has one parent, so it comes back only when an
// application holding it does, which a replay covers). Only those consult
// and fill the memo, which keeps it to about one entry per container.
func (w *ajvWalker) errorsAt(value interface{}, sch map[string]interface{}, hint interface{}, path *ajvPath, out []ajvIssue, depth int, memo bool) []ajvIssue {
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
	id := ajvIdentity(value) // the value applyErrors walks (equal to w.cur)
	if id.leaf {
		return w.applyErrors(value, sch, hint, path, out, depth)
	}
	key := ajvMemoKeyOf(sch, id, hint, path)
	ckey := ajvMemoKey{sch: key.sch, val: id, hint: key.hint}
	if e, hit := w.clean[ckey]; hit {
		return w.replayMemo(e, ckey, out, depth)
	}
	if e, hit := w.memo[key]; hit && ajvPathEqual(e.path, path) {
		return w.replayMemo(e, key, out, depth)
	}
	skips, missing, virt, peak, run := w.skips, w.missingRef, w.virt, w.peak, w.run
	w.virt, w.peak = 1, depth // this application's own count, from its visit
	before := len(out)
	out = w.applyErrors(value, sch, hint, path, out, depth)
	e := ajvMemoEntry{path: path, virt: w.virt, run: w.run - run + 1, reach: w.peak - depth}
	w.virt, w.peak = ajvSatAdd(virt, e.virt-1), max(peak, w.peak)
	w.storeMemo(key, e, out[before:len(out):len(out)], w.skips == skips && w.missingRef == missing, depth)
	if e.virt >= ajvCleanMemoMinSteps && len(out) == before && w.skips == skips && w.missingRef == missing && !w.exceeded && w.memoBytes <= ajvMemoMaxBytes {
		// No issue: the same for every path (the path is only the text and the
		// order of issues; see storeMemo for why nothing else matters).
		if w.clean == nil {
			w.clean = map[ajvMemoKey]ajvMemoEntry{}
		}
		w.clean[ckey] = e
		w.memoBytes += ajvMemoEntryBytes
	}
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
func (w *ajvWalker) storeMemo(key ajvMemoKey, e ajvMemoEntry, issues []ajvIssue, clean bool, depth int) {
	if !clean || w.exceeded || w.memoBytes > ajvMemoMaxBytes {
		return
	}
	if w.memo == nil {
		w.memo = map[ajvMemoKey]ajvMemoEntry{}
	}
	e.issues = issues
	w.memo[key] = e
	w.memoBytes += e.path.len() + ajvMemoEntryBytes
	w.memoRefs++
	if w.hook != nil {
		w.hook(ajvEvent{kind: 'm', key: ajvKey{kind: 0, sch: key.sch, val: key.val}, depth: depth, run: w.run, steps: w.steps})
	}
}

// replayMemo stands for a fresh walk of the entry's application here: the run
// and depth backstops see exactly what that walk would add (its applications
// to this container, its deepest hop from this depth), the step budget the
// smaller of its steps and the issues it copies, so a replay never trips a
// backstop that the walk itself would not.
func (w *ajvWalker) replayMemo(e ajvMemoEntry, key ajvMemoKey, out []ajvIssue, depth int) []ajvIssue {
	w.virt = ajvSatAdd(w.virt, e.virt-1)
	if depth+e.reach > w.peak {
		w.peak = depth + e.reach
	}
	w.steps += min(e.virt-1, len(e.issues))
	w.run += e.run - 1
	if w.steps > w.budget || w.run > ajvRunSteps || depth+e.reach > ajvMaxDepth {
		w.exceeded = true
	}
	if w.hook != nil {
		w.hook(ajvEvent{kind: 'h', key: ajvKey{kind: 0, sch: key.sch, val: key.val}, depth: depth, data: w.exceeded, run: w.run, steps: w.steps})
	}
	if w.exceeded {
		return out
	}
	if len(out) == 0 {
		w.memoRefs++ // out now aliases the entry (see ajvTruncate)
		return e.issues
	}
	return append(out, e.issues...)
}

// ajvTruncate drops the issues a block of alternatives (anyOf, oneOf, contains)
// added to out after start, because the block held. refsBefore and refsNow
// are w.memoRefs at the start of the block and now.
//
// Why this never changes an issue a memo entry holds: an entry's issues are a
// subslice of the out of the application that stored it (storeMemo), and a
// replay can hand an entry's own slice back as out. Invariant: every entry
// that shares the backing array of the current out ends at or before
// len(out). A store takes out up to len(out); an append only lengthens out
// (past the capacity it moves to a new array that no entry shares); so only a
// cut can break it, by lowering len(out) below the end of an entry that a
// later append would then overwrite. When memoRefs did not change inside the
// block no entry was stored or aliased in it, so every entry on this array
// ended at or before start (the length when the block began, by the
// invariant) and the cut lowers len(out) to start only: no entry is touched.
// When memoRefs changed, the cut also limits the capacity to start, so the
// next append copies into a new array and the old one, which entries may
// still cover, is never written again.
func ajvTruncate(out []ajvIssue, start, refsBefore, refsNow int) []ajvIssue {
	if len(out) <= start {
		return out
	}
	if refsNow != refsBefore {
		return out[:start:start]
	}
	return out[:start]
}

// applyErrors applies sch to value (errors has counted the step and entered
// the pair).
func (w *ajvWalker) applyErrors(value interface{}, sch map[string]interface{}, hint interface{}, path *ajvPath, out []ajvIssue, depth int) []ajvIssue {
	// Ajv checks a single type inside the keyword group of that type when the
	// schema has rules for it, and up front otherwise.
	names := schemaTypeNames(sch)
	deferred := false
	if len(names) == 1 {
		if keys := groupKeys(names[0], w.draft2020); keys != nil && hasAny(sch, keys...) {
			deferred = true
		}
	}
	var typeMessage ajvIssue
	typeOK := true
	if len(names) > 0 {
		typeOK = false
		for _, n := range names {
			if matchesJSONType(value, n) {
				typeOK = true
				break
			}
		}
		typeMessage = ajvIssue{path, " must be " + strings.Join(names, ",")}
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
	if c, ok := sch["const"]; ok && !ajvJSONEqual(value, c) {
		out = append(out, ajvf(path, "%s must equal %s", ajvJSONString(c)))
	}
	if enum, ok := sch["enum"].([]interface{}); ok && len(enum) > 0 {
		matched := false
		for _, e := range enum {
			if ajvJSONEqual(value, e) {
				matched = true
				break
			}
		}
		if !matched {
			parts := make([]string, len(enum))
			for i, e := range enum {
				parts[i] = ajvJSONString(e)
			}
			out = append(out, ajvf(path, "%s must be one of %s", strings.Join(parts, ", ")))
		}
	}
	if not, ok := sch["not"]; ok {
		if len(w.errorsAny(value, not, hintChild(hint, "not"), path, nil, depth+1)) == 0 && isSchema(not) {
			out = append(out, ajvIssue{path, " must NOT be valid"})
		}
	}
	if anyOf, ok := sch["anyOf"].([]interface{}); ok {
		// The branches report into out itself; a branch that holds drops the
		// issues of the branches before it (ajvTruncate).
		start, refs := len(out), w.memoRefs
		valid := false
		for i, b := range anyOf {
			mark := len(out)
			out = w.errorsAny(value, b, hintIndex(hintChild(hint, "anyOf"), i), path, out, depth+1)
			if len(out) == mark {
				valid = true
				break
			}
		}
		if valid {
			out = ajvTruncate(out, start, refs, w.memoRefs)
		} else {
			out = append(out, ajvIssue{path, " must match a schema in anyOf"})
		}
	}
	if oneOf, ok := sch["oneOf"].([]interface{}); ok {
		start, refs := len(out), w.memoRefs
		passing := 0
		for i, b := range oneOf {
			mark := len(out)
			out = w.errorsAny(value, b, hintIndex(hintChild(hint, "oneOf"), i), path, out, depth+1)
			if len(out) == mark {
				passing++
			}
		}
		if passing != 1 {
			out = append(out, ajvIssue{path, " must match exactly one schema in oneOf"})
		} else {
			out = ajvTruncate(out, start, refs, w.memoRefs)
		}
	}
	if allOf, ok := sch["allOf"].([]interface{}); ok {
		for i, b := range allOf {
			out = w.errorsAny(value, b, hintIndex(hintChild(hint, "allOf"), i), path, out, depth+1)
		}
	}
	if cond, ok := sch["if"]; ok && isSchema(cond) {
		branch := "else"
		if len(w.errorsAny(value, cond, hintChild(hint, "if"), path, nil, depth+1)) == 0 {
			branch = "then"
		}
		if bm, ok := sch[branch]; ok {
			mark := len(out)
			out = w.errorsAny(value, bm, hintChild(hint, branch), path, out, depth+1)
			if len(out) > mark {
				out = append(out, ajvf(path, "%s must match %q schema", branch))
			}
		}
	}

	// Typed keyword groups, in Ajv's order.
	if f, ok := jsonNumber(value); ok {
		out = appendNumberErrors(f, sch, path, out)
	} else if len(names) == 1 && names[0] == "number" && !typeOK && deferred {
		out = append(out, typeMessage)
	}
	if str, ok := value.(string); ok {
		out = appendStringErrors(str, sch, path, out)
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

func schemaBound(sch map[string]interface{}, key string) (float64, bool) {
	v, ok := sch[key]
	if !ok {
		return 0, false
	}
	return jsonNumber(v)
}

func appendNumberErrors(f float64, sch map[string]interface{}, path *ajvPath, out []ajvIssue) []ajvIssue {
	if m, has := schemaBound(sch, "maximum"); has && f > m {
		out = append(out, ajvf(path, "%s must be <= %s", formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "minimum"); has && f < m {
		out = append(out, ajvf(path, "%s must be >= %s", formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "exclusiveMaximum"); has && f >= m {
		out = append(out, ajvf(path, "%s must be < %s", formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "exclusiveMinimum"); has && f <= m {
		out = append(out, ajvf(path, "%s must be > %s", formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "multipleOf"); has {
		// Ajv: multipleOf 0 never holds, and the quotient must equal
		// parseInt(quotient), which reads the number's string form: a quotient
		// of 1e21 or more prints in exponent form and fails.
		if q := f / m; m == 0 || q != math.Trunc(q) || math.Abs(q) >= 1e21 || math.IsInf(q, 0) {
			out = append(out, ajvf(path, "%s must be multiple of %s", formatJSNumber(m)))
		}
	}
	return out
}

func appendStringErrors(str string, sch map[string]interface{}, path *ajvPath, out []ajvIssue) []ajvIssue {
	n := utf8.RuneCountInString(str)
	if m, has := schemaBound(sch, "maxLength"); has && float64(n) > m {
		out = append(out, ajvf(path, "%s must NOT have more than %s characters", formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "minLength"); has && float64(n) < m {
		out = append(out, ajvf(path, "%s must NOT have fewer than %s characters", formatJSNumber(m)))
	}
	if pat, ok := sch["pattern"].(string); ok {
		if re, err := compileAjvPattern(pat); err == nil && !re.MatchString(str) {
			out = append(out, ajvf(path, "%s must match pattern \"%s\"", pat))
		}
	}
	return out
}

func (w *ajvWalker) appendArrayErrors(arr []interface{}, sch map[string]interface{}, hint interface{}, path *ajvPath, out []ajvIssue, depth int) []ajvIssue {
	if m, has := schemaBound(sch, "maxItems"); has && float64(len(arr)) > m {
		out = append(out, ajvf(path, "%s must NOT have more than %s items", formatJSNumber(m)))
	}
	if m, has := schemaBound(sch, "minItems"); has && float64(len(arr)) < m {
		out = append(out, ajvf(path, "%s must NOT have fewer than %s items", formatJSNumber(m)))
	}
	out = w.appendItemsErrors(arr, sch, hint, path, out, depth)
	out = w.appendContainsError(arr, sch, hint, path, out, depth)
	out = appendUniqueItemsError(arr, sch, path, out)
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
func appendUniqueItemsError(arr []interface{}, sch map[string]interface{}, path *ajvPath, out []ajvIssue) []ajvIssue {
	if u, _ := sch["uniqueItems"].(bool); !u || len(arr) <= 1 {
		return out
	}
	msg := func(i, j int) ajvIssue {
		return ajvf(path, "%s must NOT have duplicate items (items ## %d and %d are identical)", j, i)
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
			key := ajvScalarKey(arr[i])
			if j, dup := seen[key]; dup {
				return append(out, msg(i, j))
			}
			seen[key] = i
		}
		return out
	}
	for i := len(arr) - 1; i >= 0; i-- {
		for j := i - 1; j >= 0; j-- {
			if ajvJSONEqual(arr[i], arr[j]) {
				return append(out, msg(i, j))
			}
		}
	}
	return out
}

// isSchema reports whether v is a schema (an object or a boolean).
func isSchema(v interface{}) bool {
	switch v.(type) {
	case bool, map[string]interface{}:
		return true
	}
	return false
}

// ajvEscapeKey is escapeInstancePathKey with a fast path for a key without
// "~" or "/" (escapeInstancePathKey builds a Replacer per call, which was
// half the walk's time on object-heavy input).
func ajvEscapeKey(k string) string {
	if strings.IndexByte(k, '~') < 0 && strings.IndexByte(k, '/') < 0 {
		return k
	}
	return escapeInstancePathKey(k)
}
