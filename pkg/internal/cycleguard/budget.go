package cycleguard

import (
	"math"
	"reflect"
)

// Budget is the one shared-container budget of the SDK (round 115).
//
// # The invariant
//
//  1. A pure check or validator (a walk whose result is a verdict, an issue
//     list or a number, not a copy of the value) is linear in the DISTINCT
//     containers of the value: it memoizes what it has finished (Done), so a
//     container shared by 2^k paths is visited once. It needs no Budget.
//
//  2. A walker whose OUTPUT expands shared containers (a copy, a serializer, a
//     canonical text, anything that writes one copy per path) cannot be
//     linear: a Go caller can build "level k = {a: next, b: next}", 2^k
//     values behind k+1 maps. It calls a Budget for every value it visits
//     (Work) and every container it enters (Enter / Leave) and stops when
//     Exceeded. Exceeded is true only when the walk has RE-ENTERED a
//     container it had already seen (Reentered) AND the work done inside
//     such re-entered containers (Repeated, at most the total work) has
//     passed ONE large fixed budget (the limit given to NewBudget, WorkLimit
//     for the SDK walkers). Said as one sentence a caller can predict: "a value
//     is rejected when the walk has met a container twice and has written more
//     than 4,194,304 units inside containers it met twice".
//     Round 115 review: an earlier draft added a second number (a floor of
//     Hard/8 with an amplification above 4096 over the rest of the value). It was
//     removed: it rejected polynomial sharing three levels deep (fan 40: 700,000
//     values, 7 MB of text, accepted at v0.5.2) because a small value that expands
//     a thousand-fold looks the same as a ladder, and it was evaded by padding
//     (2,000 distinct maps in front of a ladder: rejected at Hard anyway, after
//     1.2 GB). One number is what the walker can actually promise.
//     Consequences, all tested:
//     - a plain tree is never rejected, at any size: it never re-enters a
//     container, so Repeated is 0;
//     - modest sharing is never rejected: one object referenced from a
//     thousand places repeats that object's size a thousand times, below the
//     budget; a large tree that also shares one small object repeats only that
//     object;
//     - a ladder is rejected after bounded work (Hard units, whatever the
//     number of levels), and so is anything else that expands past it.
//     A unit is one value visited, plus one per 64 bytes of text a string,
//     map key or byte slice adds (WorkBytes): a ladder of large strings is as
//     rejected by the text it would write as a ladder of small values is by its
//     count.
//     Repeated counts the work of the OUTERMOST open re-visit only, so a
//     re-visit nested in a re-visit is not counted twice.
//     A re-entry is counted only after the first budgetProbe units of work
//     (the work of a small value is never repeated work, and its containers
//     only fill a few inline slots, not a map); containers entered before the
//     probe are remembered all the same, so a container first met before the
//     probe and met again after it is a re-entry too.
//     A container is identified by its address and type (not its length): the
//     windows a[:1], a[:2], ... of one backing array overlap, so the second
//     one is a re-entry. Overlap that starts at another element (sliding
//     windows) is not detected; its expansion is at most quadratic in the size
//     of the value.
//
//  3. A rejection is an error where the caller has an error path (the
//     canonical writers, the MFJS normalizer, the ACP settings check, the
//     workflow validator issue, SerializableConfigChecked). Where the function
//     has no error path (SerializableConfig: a map-or-nil result) the
//     documented fallback is nil: the whole result, never a part of it.
//
// Where encoding/json is the walker (a typed struct, pointer or map reached
// by json.Marshal), the output cannot be intercepted, so exactly one pre-pass
// (CountJSON) mirrors encoding/json's traversal and feeds the same Budget the
// same pair (re-entry, work).
//
// A nil *Budget is "no limit": every method is a no-op and Exceeded is false.
// Counters saturate at math.MaxInt (no overflow on 32-bit platforms). A
// Budget is not safe for concurrent use.
type Budget struct {
	limit  int // Hard
	probe  int // work before identities are recorded
	work   int // all units of work, saturating
	repeat int // units of work of closed outermost re-visits
	open   int // re-visits open now (nested ones included)
	from   int // value of work when the outermost open re-visit began
	seen   map[Ref]struct{}
	// stack holds the containers entered before the probe and not left yet (a
	// closed one is marked by len = 1 once the probe has passed): the ones that
	// are open or are left after the probe are remembered at the next Enter, so a
	// large container met again is a re-entry wherever its first entry came; it
	// costs the depth of the value, not a map.
	stack  []Ref
	inline [budgetEarly]Ref
	// boxes keeps the interface values whose box identity was taken (boxid.go):
	// the identity is an address, and the box must not be freed and its address
	// reused by another box while the identity is remembered.
	boxes []any
	// reentered is set at the first re-entry of a recorded container.
	reentered bool
	over      bool // Exceeded has been true
	bound     int  // the test step bound (budget_hook.go): 0 in production
	// calls is the number of Work calls that recorded work: the values a walk
	// actually visited (a re-visit answered by Reuse is one call).
	calls int
	// memo holds the work (and, for a walker that builds a result, the
	// result) of containers whose visit began after the probe and finished
	// cleanly (Remember); a re-visit is then charged that work at once
	// (Reuse) instead of being walked again.
	memo map[budgetMemoKey]budgetMemo
}

// MemoTag names the walker a memo entry belongs to: the result one walker
// keeps for a container means nothing to another.
type MemoTag uint8

// The walkers that keep memo entries.
const (
	MemoCountJSON          MemoTag = iota + 1 // CountJSON (no result, work only)
	MemoStringify                             // providerutils.StringifyWithBigIntAndCycles
	MemoCanonicalJSON                         // pkg/ai canonical JSON writer (the bytes of a container)
	MemoFingerprint                           // pkg/ai tool fingerprint writer
	MemoSerializableConfig                    // provider.SerializableConfig sanitizer
	MemoMFJS                                  // moonshot MFJS normalizer
)

type budgetMemoKey struct {
	ref Ref // the container with its length: a shorter window is another value
	tag MemoTag
}

type budgetMemo struct {
	work  int // the work of the visit, from Enter to Leave
	depth int // the walker's depth at the visit
	out   any
}

// WorkLimit is the limit of the SDK walkers: the work (one unit per value a
// walker visits, scalar or container) a walk may spend inside re-entered
// containers. It is chosen so that an object of 1,000 maps whose maps hold
// three values, referenced from 1,000 places (3.0M repeated units), is accepted
// by every walker (v0.5.2 accepted it), and it bounds the work and the memory
// of any call that fails: a copying walker costs 100 to 470 bytes a unit, so a
// rejected ladder costs up to about 1.7 GB and 3 s in SerializableConfig, 1.2
// GB in the MFJS copy and 250 to 550 MB in the canonical writers (measured,
// round 115 review). That is also the cost of the accepted 1,000-map case.
const WorkLimit = 1 << 22

// budgetProbe is the work after which a Budget starts to count re-entries (at
// most; a Budget with a smaller limit starts at its limit): the work of a
// small value is never repeated work, and its containers only fill budgetEarly
// inline slots, no map.
const budgetProbe = 1 << 16

// budgetEarly is the number of containers a Budget remembers before the probe
// without allocating a map.
const budgetEarly = 16

// NewBudget returns a Budget that is Exceeded once more than limit units of
// work were done inside re-entered containers.
//
// A limit equal to WorkLimit (every SDK walker passes it) is replaced by the
// test hook (SetWorkLimitForTest) when one is installed: the one place where
// the limit and the probe start are read.
func NewBudget(limit int) *Budget {
	b := &Budget{limit: limit, probe: min(limit, budgetProbe), bound: int(stepBound.Load())}
	b.stack = b.inline[:0]
	hook.mu.Lock()
	if hook.on && limit == WorkLimit {
		b.limit, b.probe = hook.limit, hook.probe
	}
	if hook.track {
		hook.made = append(hook.made, b)
	}
	hook.mu.Unlock()
	return b
}

// BudgetToken is returned by Enter and handed back to Leave.
type BudgetToken struct {
	revisit bool
	early   bool // entered before the probe: it is on the stack
	// ref and start are set for a container entered after the probe (the
	// memo key and the work when it was entered); ref.typ is nil otherwise.
	ref   Ref
	start int
}

// budgetIntMax is the largest value a counter holds: the int limit of the
// platform. It is a variable so that a test can run the saturation paths at the
// 32-bit limit on a 64-bit host (SetIntMaxForTest); production never changes it.
var budgetIntMax = math.MaxInt

// SetIntMaxForTest makes the counters of every Budget saturate at max (for
// example math.MaxInt32) instead of math.MaxInt, and returns the function that
// restores the platform limit. Tests that install it must not run in parallel.
func SetIntMaxForTest(max int) (restore func()) {
	prev := budgetIntMax
	budgetIntMax = max
	return func() { budgetIntMax = prev }
}

// satAdd is a + b for a, b >= 0, saturating at max.
func satAdd(a, b, max int) int {
	if b > max-a {
		return max
	}
	return a + b
}

// budgetByteShift is the size of a unit of text: 64 bytes (the limit of
// 4,194,304 units is then 256 MiB of text, the size past which the canonical
// writer of round 114 started to count).
const budgetByteShift = 6

// WorkBytes records the text of n bytes (a string, a map key, a byte slice) a
// walker writes or scans: one unit per 64 bytes. The value that holds the text
// is charged one unit by Work as well.
func (b *Budget) WorkBytes(n int) { b.Work(n >> budgetByteShift) }

// Work records n units of work (n >= 0).
func (b *Budget) Work(n int) {
	if b == nil || n <= 0 {
		return
	}
	b.work = satAdd(b.work, n, budgetIntMax)
	b.calls++
	if b.bound > 0 && b.work > b.bound {
		panic(stepBoundPanic{int64(b.work)})
	}
}

// Enter records that the walk enters the container v (a non-empty map or
// slice, a non-nil pointer; any other value is ignored) and reports, in the
// token, whether it had already entered it. Every Enter must be paired with a
// Leave of its token.
//
// A struct or array value held by v (a "boxed value", see boxid.go) is a
// container too when it has an identity: the same box met twice is a re-entry.
func (b *Budget) Enter(v interface{}) BudgetToken {
	if b == nil {
		return BudgetToken{}
	}
	ref, ok := budgetRefOf(reflect.ValueOf(v))
	if !ok {
		return b.enterBox(v)
	}
	return b.enter(ref, ok)
}

// EnterValue is Enter for a reflect.Value (no Interface call). A value of
// interface kind is entered for what it holds: the pointer, map or slice, or
// the box of a struct or array value (the caller passes the interface value
// before calling Elem, so the box is the one the interface holds).
func (b *Budget) EnterValue(rv reflect.Value) BudgetToken {
	if b == nil {
		return BudgetToken{}
	}
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return BudgetToken{}
		}
		if k := rv.Elem().Kind(); k == reflect.Struct || k == reflect.Array {
			return b.EnterBox(rv)
		}
		rv = rv.Elem()
	}
	ref, ok := budgetRefOf(rv)
	return b.enter(ref, ok)
}

// EnterBox enters the box held by the interface value rv (struct or array
// dynamic kind only; any other value, a nil interface and a box without an
// identity give an empty token, which Leave ignores). The walker that descends
// through an interface calls it before Elem, and the pointer, map or slice
// inside is entered by the walker's own call when it reaches it.
func (b *Budget) EnterBox(rv reflect.Value) BudgetToken {
	if b == nil {
		return BudgetToken{}
	}
	x, ref, ok := boxIdentityOf(rv)
	if !ok {
		return BudgetToken{}
	}
	b.boxes = append(b.boxes, x)
	return b.enter(ref, true)
}

// enterBox is EnterBox for the interface value x itself (a walker that holds
// its values as interface{}); it is the call for roots.
func (b *Budget) enterBox(x interface{}) BudgetToken {
	ref, ok := boxIdentity(x)
	if !ok {
		return BudgetToken{}
	}
	b.boxes = append(b.boxes, x)
	return b.enter(ref, true)
}

// budgetRefOf is refOf without the containers of zero-size values (a pointer to
// struct{} or [0]T, a slice of struct{}): the runtime gives every one of them the
// same address, so distinct ones would look like one container met again, and
// they hold nothing a ladder could hide in.
func budgetRefOf(rv reflect.Value) (Ref, bool) {
	switch rv.Kind() {
	case reflect.Slice, reflect.Pointer:
		if rv.Type().Elem().Size() == 0 {
			return Ref{}, false
		}
	}
	return refOf(rv)
}

func (b *Budget) enter(ref Ref, ok bool) BudgetToken {
	if !ok {
		return BudgetToken{}
	}
	full := ref
	ref.len = 0 // windows of one backing array overlap whatever their length
	if b.work < b.probe {
		// before the probe a re-entry is not counted (the work so far is under
		// the probe), but the container is on the stack of the open ones
		b.stack = append(b.stack, ref)
		return BudgetToken{early: true}
	}
	for _, r := range b.stack { // the probe has passed: the ones opened before it are remembered
		r.len = 0
		b.record(r)
	}
	b.stack = b.stack[:0]
	if !b.record(ref) {
		return BudgetToken{ref: full, start: b.work}
	}
	b.reentered = true
	if b.open == 0 {
		b.from = b.work
	}
	b.open++
	return BudgetToken{revisit: true, ref: full, start: b.work}
}

// Memoizable reports whether Remember would keep an entry for t or Reuse
// could answer it (a container entered after the probe): a walker that must
// build its memo value asks first, so a walk under the probe allocates
// nothing for the memo.
func (t BudgetToken) Memoizable() bool { return t.ref.typ != nil && !t.early }

// Remember records that the visit of the container t names has finished
// cleanly at the walker's depth: its result out depends only on the container
// (no cycle was cut inside it, no error, the walk was not stopped by the
// budget). Only a visit that began after the probe is remembered: every
// container inside it has then been recorded, so a later re-visit answered by
// Reuse leaves the budget's record of containers as a walk would.
func (b *Budget) Remember(t BudgetToken, tag MemoTag, depth int, out any) {
	if b == nil || t.ref.typ == nil || t.early || b.work >= budgetIntMax || b.Exceeded() {
		return
	}
	if b.memo == nil {
		b.memo = map[budgetMemoKey]budgetMemo{}
	}
	b.memo[budgetMemoKey{t.ref, tag}] = budgetMemo{work: b.work - t.start, depth: depth, out: out}
}

// Reuse answers a re-visit of a container the walker has remembered at a depth
// at least as large as depth (a walk from here stays within the depth bound):
// it charges the remembered work at once and returns the remembered result,
// and the walker does not walk the container again. The counters are those a
// walk would leave, except that a charge that passes the limit stops one unit
// past it (the budget is then Exceeded, as the walk would have been, and the
// work of a rejected call stays bounded). A ladder of k levels is then rejected
// after about the probe plus k visits instead of the whole limit.
func (b *Budget) Reuse(t BudgetToken, tag MemoTag, depth int) (out any, ok bool) {
	return b.ReuseMatching(t, tag, depth, nil)
}

// ReuseMatching is Reuse for a walker whose result for a container also
// depends on a context of the visit (a field name class, say) that it keeps
// in the remembered result: match (nil: any) is asked about the remembered
// result before anything is charged, and a result it refuses is not reused
// (the walker walks the container, and may Remember it for the new context).
func (b *Budget) ReuseMatching(t BudgetToken, tag MemoTag, depth int, match func(out any) bool) (out any, ok bool) {
	if b == nil || !t.revisit || b.memo == nil {
		return nil, false
	}
	m, ok := b.memo[budgetMemoKey{t.ref, tag}]
	if !ok || depth > m.depth || (match != nil && !match(m.out)) {
		return nil, false
	}
	n := m.work
	if room := b.limit - b.Repeated(); n > room {
		n = max(room+1, 0)
	}
	b.Work(n)
	return m.out, true
}

// record remembers ref and reports whether it had been remembered (a re-entry).
func (b *Budget) record(ref Ref) bool {
	if _, dup := b.seen[ref]; dup {
		return true
	}
	if b.seen == nil {
		b.seen = map[Ref]struct{}{}
	}
	b.seen[ref] = struct{}{}
	return false
}

// Leave closes the container Enter opened.
func (b *Budget) Leave(t BudgetToken) {
	if b == nil {
		return
	}
	if t.early {
		n := len(b.stack)
		if b.work < b.probe {
			if n > 0 {
				b.stack = b.stack[:n-1]
			}
			return
		}
		// opened before the probe, closed after it: it stays on the stack, which
		// the next Enter records whole (an open and a closed container are both
		// remembered); a walk that ends here allocates nothing
		return
	}
	if !t.revisit {
		return
	}
	if b.open--; b.open == 0 {
		b.repeat = satAdd(b.repeat, b.work-b.from, budgetIntMax)
	}
}

// Reentered reports whether the walk has entered a container it had already
// entered.
func (b *Budget) Reentered() bool { return b != nil && b.reentered }

// Total is the work done so far.
func (b *Budget) Total() int {
	if b == nil {
		return 0
	}
	return b.work
}

// Repeated is the work done inside re-entered containers so far (the part of
// the output that repeats a container).
func (b *Budget) Repeated() int {
	if b == nil {
		return 0
	}
	if b.open > 0 {
		return satAdd(b.repeat, b.work-b.from, budgetIntMax)
	}
	return b.repeat
}

// Exceeded reports whether the walk has re-entered a container and the work
// inside re-entered containers has passed the limit. It stays true.
func (b *Budget) Exceeded() bool {
	if b == nil || !b.reentered {
		return false
	}
	if b.over {
		return true
	}
	// sticky: a walker that goes on after the first answer (it unwinds through
	// its siblings) must not see it undone
	b.over = b.Repeated() > b.limit
	return b.over
}
