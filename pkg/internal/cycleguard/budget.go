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
//     passed a large fixed budget. The budget is two numbers over Repeated:
//     - Hard (the limit given to NewBudget, WorkLimit for the SDK walkers):
//     Repeated above it is rejected whatever the shape; this is the bound on
//     the work and the memory of any call;
//     - Floor (Hard/8) together with an amplification of more than 4096: below
//     Hard, a walk is rejected once Repeated has passed Floor AND is more
//     than 4096 times the distinct work (the work done outside re-visits
//     since identities were recorded: the size of the value itself). A ladder has an amplification of 2^k/k, so
//     it is rejected after Floor units of work (a small fraction of Hard),
//     whereas an object referenced from a thousand places has an
//     amplification of about a thousand and is accepted up to Hard.
//     Consequences, all tested:
//     - a plain tree is never rejected, at any size: it never re-enters a
//     container, so Repeated is 0;
//     - modest sharing is never rejected: one object referenced from a
//     thousand places repeats that object's size a thousand times, below
//     both numbers; a large tree that also shares one small object repeats
//     only that object;
//     - a ladder is rejected after bounded work (at most Hard units of work,
//     in practice Floor), whatever the number of levels.
//     Repeated counts the work of the OUTERMOST open re-visit only, so a
//     re-visit nested in a re-visit is not counted twice.
//     Identities are recorded only after the first budgetProbe units of
//     work, so a small value pays nothing and the memory of the seen set is
//     bounded by the containers of the value; a container first entered
//     before the probe is detected at its second entry after it.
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
	floor  int // Hard / 8
	probe  int // work before identities are recorded
	work   int // all units of work, saturating
	repeat int // units of work of closed outermost re-visits
	open   int // re-visits open now (nested ones included)
	from   int // value of work when the outermost open re-visit began
	base   int // work when identities began to be recorded
	seen   map[Ref]struct{}
	// reentered is set at the first re-entry of a recorded container.
	reentered bool
	over      bool // Exceeded has been true
}

// WorkLimit is the Hard limit of the SDK walkers: the work (one unit per value
// a walker visits, scalar or container) a walk may spend inside re-entered
// containers. It is chosen so that an object of 1,000 maps whose maps hold
// three values, referenced from 1,000 places (3.0M repeated units, an
// amplification of about 750), is accepted by every walker (v0.5.2 accepted
// it), and so that the memory of any call that fails is bounded by it (a
// copy costs 230 to 380 bytes a unit: about 1 to 1.6 GB at worst, for a value
// built just under both numbers). A ladder is rejected at Floor =
// WorkLimit / 8 units: 67 MB for SerializableConfig, 133 MB for the MFJS copy,
// under 10 MB for the canonical writers.
const WorkLimit = 1 << 22

// budgetAmp is the amplification (Repeated divided by the distinct work) past
// Floor that is rejected.
const budgetAmp = 1 << 12

// budgetProbe is the work after which a Budget starts to record container
// identities (at most; a Budget with a smaller limit starts at its limit).
const budgetProbe = 1 << 16

// NewBudget returns a Budget that is Exceeded once more than limit units of
// work were done inside re-entered containers.
func NewBudget(limit int) *Budget {
	return &Budget{limit: limit, floor: limit / 8, probe: min(limit, budgetProbe)}
}

// BudgetToken is returned by Enter and handed back to Leave.
type BudgetToken struct{ revisit bool }

// satAdd is a + b for a, b >= 0, saturating at max.
func satAdd(a, b, max int) int {
	if b > max-a {
		return max
	}
	return a + b
}

// Work records n units of work (n >= 0).
func (b *Budget) Work(n int) {
	if b == nil || n <= 0 {
		return
	}
	b.work = satAdd(b.work, n, math.MaxInt)
}

// Enter records that the walk enters the container v (a non-empty map or
// slice, a non-nil pointer; any other value is ignored) and reports, in the
// token, whether it had already entered it. Every Enter must be paired with a
// Leave of its token.
func (b *Budget) Enter(v interface{}) BudgetToken {
	if b == nil || b.work < b.probe {
		return BudgetToken{}
	}
	ref, ok := refOf(reflect.ValueOf(v))
	return b.enter(ref, ok)
}

// EnterValue is Enter for a reflect.Value (no Interface call).
func (b *Budget) EnterValue(rv reflect.Value) BudgetToken {
	if b == nil || b.work < b.probe {
		return BudgetToken{}
	}
	ref, ok := refOf(rv)
	return b.enter(ref, ok)
}

func (b *Budget) enter(ref Ref, ok bool) BudgetToken {
	if !ok {
		return BudgetToken{}
	}
	if _, dup := b.seen[ref]; !dup {
		if b.seen == nil {
			b.seen = map[Ref]struct{}{}
			b.base = b.work
		}
		b.seen[ref] = struct{}{}
		return BudgetToken{}
	}
	b.reentered = true
	if b.open == 0 {
		b.from = b.work
	}
	b.open++
	return BudgetToken{revisit: true}
}

// Leave closes the container Enter opened.
func (b *Budget) Leave(t BudgetToken) {
	if b == nil || !t.revisit {
		return
	}
	if b.open--; b.open == 0 {
		b.repeat = satAdd(b.repeat, b.work-b.from, math.MaxInt)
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
		return satAdd(b.repeat, b.work-b.from, math.MaxInt)
	}
	return b.repeat
}

// Exceeded reports whether the walk has re-entered a container and the work
// inside re-entered containers has passed Hard, or has passed Floor at an
// amplification above budgetAmp. It stays true.
func (b *Budget) Exceeded() bool {
	if b == nil || !b.reentered {
		return false
	}
	if b.over {
		return true
	}
	r := b.Repeated()
	if r > b.floor && (r > b.limit || r/budgetAmp > b.work-b.base-r) {
		// sticky: a walker that goes on after the first answer (it unwinds
		// through its siblings) adds distinct work, which must not undo it
		b.over = true
	}
	return b.over
}
