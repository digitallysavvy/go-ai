package workflow

import (
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r110wfvResult is the outcome of one validator call.
type r110wfvResult struct {
	class string // valid, invalid, error, panic, hang, skipped
	text  string
	// full is the uncapped issue text when text ends with "and <n> more
	// issues" (ajvMaxIssueBytes): the wording rule needs every path.
	full string
	// hasPath reads the same call again and reports whether an issue (before
	// the cap) is at the instance path p, without building any text; set on a
	// capped result by r110wfvCurrentCapped.
	hasPath func(p string) bool
	// uncapped is the whole issue text of the capped call (see full), set
	// with hasPath.
	uncapped func() string
}

// The cost of one case is bounded by what it allocates and the schema
// applications it makes, which do not depend on how fast the machine is
// (CI run 46673173040: the former 1 s wall-clock bound failed on a starved
// runner for a cell that takes 20 ms).
//
// Matrix cells (r110wfvEvaluate: the matrix and the fuzz target's kind x
// shape cases): the costliest cell takes 31 MB (kind=adv/bytes-5mb
// shape=root/type-object, the input built inside the guarded call; 6 MB is
// the maximum under -race, where heavy kinds are deferred) and 65,650 schema
// applications (kind=deep-chain-any-70 shape=loop/dag-doubling-data-22@root,
// plain and -race), measured on the round-111 integration tree (r111g-wfv
// merged). The matrix bounds are about 2x that: 64 MB and 132,000 steps.
//
// Arbitrary inputs (the fuzz target's decoded bytes, the deep-data test):
// r110wfvCaseAllocBound and r110wfvCaseStepBound, 512 MB and 2,000,000 steps,
// far below the quadratic walk of round 111 (8.5 GB for a 60 KB input); the
// per-call budget of the largest input, 100,005 values, is 20 million steps.
const (
	r110wfvMatrixAllocBound = 64 << 20
	r110wfvMatrixStepBound  = 132000
	r110wfvCaseAllocBound   = 512 << 20
	r110wfvCaseStepBound    = 2000000
	// r110wfvSafetyNet is not a bound on the cost of a case: it only ends
	// the wait for a case that never returns (a hang), which is then
	// reported by name. No case comes within a factor of 100 of it.
	r110wfvSafetyNet = time.Minute
)

// r110wfvCost is what one guarded call cost. elapsed is for logs only.
type r110wfvCost struct {
	elapsed time.Duration
	alloc   uint64 // runtime TotalAlloc delta
	steps   int    // schema applications counted by the walker (ajvHook)
}

// r110wfvMaxCosts keeps the costliest cases seen by r110wfvEvaluate, for the
// log line of the matrix (tests run one at a time).
type r110wfvMaxCosts struct {
	alloc, steps         int
	allocCase, stepsCase string
}

var r110wfvMax r110wfvMaxCosts

func (m *r110wfvMaxCosts) note(name string, c r110wfvCost) {
	if int(c.alloc) > m.alloc {
		m.alloc, m.allocCase = int(c.alloc), name
	}
	if c.steps > m.steps {
		m.steps, m.stepsCase = c.steps, name
	}
}

// over describes the arbitrary-input bound the call broke, or "".
func (c r110wfvCost) over() string { return c.overBounds(r110wfvCaseAllocBound, r110wfvCaseStepBound) }

// overMatrix describes the matrix-cell bound the call broke, or "".
func (c r110wfvCost) overMatrix() string {
	return c.overBounds(r110wfvMatrixAllocBound, r110wfvMatrixStepBound)
}

func (c r110wfvCost) overBounds(alloc uint64, steps int) string {
	switch {
	case c.alloc > alloc:
		return fmt.Sprintf("allocated %d MB, bound %d MB", c.alloc>>20, alloc>>20)
	case c.steps > steps:
		return fmt.Sprintf("%d steps, bound %d", c.steps, steps)
	}
	return ""
}

// r110wfvGuard runs f with a watchdog: a hang or a panic becomes a result.
// A hung goroutine is leaked; the case fails by name and the run goes on.
// The cost counts the bytes allocated and the walker steps of f (ajvHook is
// set for the call; tests that use the guard run one at a time).
func r110wfvGuard(f func() r110wfvResult) (res r110wfvResult, cost r110wfvCost) {
	done := make(chan r110wfvResult, 1)
	prev := ajvHook
	steps := 0
	ajvHook = func(ev ajvEvent) {
		if prev != nil {
			prev(ev) // a test that counts events itself still sees them
		}
		if (ev.kind == 's' || ev.kind == 'h') && ev.steps > steps {
			steps = ev.steps
		}
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- r110wfvResult{class: "panic", text: fmt.Sprint(p)}
			}
		}()
		done <- f()
	}()
	select {
	case res = <-done:
		runtime.ReadMemStats(&after)
		ajvHook = prev
		return res, r110wfvCost{elapsed: time.Since(start), alloc: after.TotalAlloc - before.TotalAlloc, steps: steps}
	case <-time.After(r110wfvSafetyNet):
		ajvHook = prev
		return r110wfvResult{class: "hang", text: "no result after " + r110wfvSafetyNet.String()}, r110wfvCost{elapsed: time.Since(start)}
	}
}

// r110wfvCurrent is r110wfvCurrentCapped with the uncapped issue list read
// into full when the result was capped.
func r110wfvCurrent(schema map[string]interface{}, input interface{}) r110wfvResult {
	res := r110wfvCurrentCapped(schema, input)
	if res.uncapped != nil {
		res.full = res.uncapped()
	}
	return res
}

func r110wfvCurrentCapped(schema map[string]interface{}, input interface{}) r110wfvResult {
	def := SerializableToolDef{Name: "t", Parameters: schema}
	_, err := ValidateSerializableToolInput(def, input)
	switch {
	case err == nil:
		return r110wfvResult{class: "valid"}
	case strings.HasPrefix(err.Error(), "workflow: invalid schema"):
		return r110wfvResult{class: "error", text: err.Error()}
	}
	res := r110wfvResult{class: "invalid", text: err.Error()}
	if strings.HasSuffix(res.text, " more issues") {
		// The 1 MiB issue cap (round 111) lists the leading issues only; the
		// wording rule compares v0.5.2's one path with every current path, so
		// it reads the same call again without the cap (hundreds of MB of
		// text for a deep chain: not part of the cost of the call). Tests
		// run this sequentially; production never changes the cap.
		res.hasPath = func(p string) bool {
			found := false
			ajvIssueSink = func(issues []ajvIssue) {
				for _, is := range issues {
					switch {
					case is.path == nil:
						if ptr, ok := strings.CutPrefix(p, "$ref:"); ok && strings.HasPrefix(is.msg, "can't resolve reference "+ptr+" ") {
							found = true
						}
					case is.path.len() == len(p) && is.path.String() == p:
						found = true
					}
				}
			}
			defer func() { ajvIssueSink = nil }()
			_, _ = ValidateSerializableToolInput(def, input)
			return found
		}
		res.uncapped = func() string {
			saved := ajvIssueBytesOverride.Swap(math.MaxInt64)
			defer ajvIssueBytesOverride.Store(saved)
			if _, err2 := ValidateSerializableToolInput(def, input); err2 != nil {
				return err2.Error()
			}
			return ""
		}
	}
	return res
}

func r110wfvOracle(schema map[string]interface{}, input interface{}) r110wfvResult {
	def := SerializableToolDef{Name: "t", Parameters: schema}
	_, err := v052ValidateSerializableToolInput(def, input)
	switch {
	case err == nil:
		return r110wfvResult{class: "valid"}
	case strings.Contains(err.Error(), "circular"):
		return r110wfvResult{class: "error", text: err.Error()}
	}
	return r110wfvResult{class: "invalid", text: err.Error()}
}

// r110wfvCycleText reports whether text says the input is cyclic or too deep.
func r110wfvCycleText(s string) bool {
	return strings.Contains(s, "reference cycle") || strings.Contains(s, "nested more than")
}

type r110wfvCase struct {
	kind  r110wfvKind
	shape r110wfvShape
	idx   int
}

func (c r110wfvCase) name() string {
	return fmt.Sprintf("kind=%s shape=%s seed=%d", c.kind.name, c.shape.name, c.idx)
}

// r110wfvCases is the cross product kinds x shapes (heavy kinds only against
// the shapes marked light).
func r110wfvCases() []r110wfvCase {
	kinds, shapes := r110wfvKinds(), r110wfvShapes()
	var out []r110wfvCase
	for _, s := range shapes {
		for _, k := range kinds {
			if k.heavy && !s.light {
				continue
			}
			if !s.full && !r110wfvCore[k.name] {
				continue
			}
			if len(s.only) > 0 && !r110wfvIn(s.only, k.name) {
				continue
			}
			out = append(out, r110wfvCase{kind: k, shape: s, idx: len(out)})
		}
	}
	return out
}

func r110wfvIn(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// r110wfvRaceDeferredKinds cost most of the matrix time under the race
// detector (up to 1 s a case, one goroutine, nothing for -race to find): a
// -race run skips them, a plain run (and the CI test job without -race) runs
// every one. Same list and reasoning as pkg/internal/fuzzkit raceDeferred,
// plus this matrix's heavy kinds.
var r110wfvRaceDeferredKinds = map[string]bool{
	"adv/wide-map-10k": true, "adv/deep-chain-map-10k": true, "adv/deep-chain-slice-10k": true,
	"adv/deep-chain-ptr-10k": true, "adv/deep-chain-map-20k": true, "adv/shared-dag-ladder-14": true,
	"adv/bytes-5mb": true, "adv/float64-100k": true, "adv/any-100k": true,
	"deep-chain-any-10k": true, "wide-map-slices-10k": true, "string-1mb": true,
}

// r110wfvJSONView is jsonValueOf (the JSON form Tool.ValidateInput validates)
// that reports a panicking MarshalJSON instead of crashing.
func r110wfvJSONView(v interface{}) (out interface{}, panicked bool) {
	defer func() {
		if recover() != nil {
			out, panicked = nil, true
		}
	}()
	// jsonValueOf reports a panicking marshaler as an error (corefix CR-5);
	// the recover stays for any other panic.
	jv, err := jsonValueOf(v)
	if err != nil {
		return nil, true
	}
	return jv, false
}

const r110wfvPrefix = "workflow: invalid input for t: "

// r110wfvCurPaths returns the instance paths of the current issues ("data",
// "data/x/0", ...); an unresolvable reference counts as "$ref:<pointer>".
func r110wfvCurPaths(text string) map[string]bool {
	out := map[string]bool{}
	rest := strings.TrimPrefix(text, r110wfvPrefix)
	for _, part := range strings.Split(rest, ", ") {
		switch {
		case strings.HasPrefix(part, "can't resolve reference "):
			out["$ref:"+strings.Fields(part)[3]] = true
		case part == "data" || strings.HasPrefix(part, "data ") || strings.HasPrefix(part, "data/"):
			out[strings.Fields(part)[0]] = true
		}
	}
	return out
}

var r110wfvOldCombinator = regexp.MustCompile(`\.(allOf|anyOf|oneOf)\[\d+\]`)

// r110wfvOldPath returns the instance path of v0.5.2's (single, first) error
// in the current notation. v0.5.2 writes "$.a[0]", puts the subschema of a
// combinator into the path ("$.allOf[1].x") and the property itself into the
// path of a "required" / "additionalProperties" / "propertyNames" error, where
// Ajv names the object.
func r110wfvOldPath(text string) string {
	rest := strings.TrimPrefix(text, r110wfvPrefix)
	i := strings.Index(rest, ": ")
	if i < 0 {
		return ""
	}
	p, msg := rest[:i], rest[i+2:]
	if strings.HasPrefix(msg, "$ref: \"") {
		ptr := msg[len("$ref: \""):]
		if j := strings.Index(ptr, "\""); j >= 0 {
			return "$ref:" + ptr[:j]
		}
	}
	p = r110wfvOldCombinator.ReplaceAllString(p, "")
	if strings.HasSuffix(p, " (property name)") || strings.HasPrefix(msg, "required: property is missing") || strings.HasPrefix(msg, "additionalProperties: property is not allowed") {
		p = strings.TrimSuffix(p, " (property name)")
		if j := strings.LastIndex(p, "."); j >= 0 {
			p = p[:j]
		}
	}
	p = strings.ReplaceAll(p, "[", ".")
	p = strings.ReplaceAll(p, "]", "")
	return "data" + strings.ReplaceAll(strings.TrimPrefix(p, "$"), ".", "/")
}

// r110wfvWording is the "wording only" rule: both results reject the input
// and the instance path of v0.5.2's error is one of the current issues'
// paths. (v0.5.2 stops at the first error; the current code reports all of
// them, Ajv allErrors, so the path sets are compared by inclusion.)
func r110wfvWording(old, cur r110wfvResult) bool {
	if old.class != "invalid" || cur.class != "invalid" {
		return false
	}
	p := r110wfvOldPath(old.text)
	if p == "" {
		return false
	}
	if cur.hasPath != nil && cur.full == "" {
		return cur.hasPath(p)
	}
	text := cur.text
	if cur.full != "" {
		text = cur.full
	}
	return r110wfvCurPaths(text)[p]
}

// r110wfvLeafSchema returns the matrix leaf schema with this name, at the root.
func r110wfvLeafSchema(name string) map[string]interface{} {
	for _, l := range r110wfvLeaves {
		if l.name == name {
			return r110wfvHoist(func(s string) string { return s }, l.schema)()
		}
	}
	return nil
}

func r110wfvObj(v interface{}) (map[string]interface{}, bool) {
	m, ok := v.(map[string]interface{})
	return m, ok
}

// r110wfvDefaulted is the value ValidateSerializableToolInput validates and
// returns: the input with the schema's defaults applied (schema.ApplyDefaults
// on the normalized schema), in its JSON form.
func r110wfvDefaulted(sch map[string]interface{}, in interface{}) (interface{}, bool) {
	if sch == nil {
		return r110wfvJSONView(in)
	}
	norm, err := MarshalSchema(sch)
	if err != nil {
		return nil, true
	}
	return r110wfvJSONView(schema.ApplyDefaults(in, schema.NewSimpleJSONSchema(stripSchemaFormats(norm).(map[string]interface{}))))
}

// r110wfvTSExpect returns the verdict the TS / Ajv semantics give for a shape
// that uses a keyword v0.5.2 lacks (or a schema form v0.5.2 misread), with
// the r110wfv_semantics_test.go case ids that establish the rule; ok is false
// for any other shape. p is the JSON form of the defaulted input. A leaf
// schema under such a keyword gets the verdict the current code gives the
// leaf at the root, which the root cells of the matrix check against v0.5.2.
func r110wfvTSExpect(shape string, p interface{}) (valid bool, ids []string, ok bool) {
	switch shape {
	case "go/typed-map-props@root", "go/typed-map-props@prop":
		// The schema is the root at both places (prop puts the value under x).
		m, isObj := r110wfvObj(p)
		if !isObj {
			return false, []string{"sem/properties-typed-map"}, true
		}
		x, has := m["x"]
		_, isStr := x.(string)
		return !has || isStr, []string{"sem/properties-typed-map"}, true
	case "loop/loop-uneval@root":
		m, isObj := r110wfvObj(p)
		for k := range m {
			if k != "x" {
				return false, []string{"sem/unevaluatedProperties"}, true
			}
		}
		_ = isObj // a non-object has no properties to evaluate: valid
		return true, []string{"sem/unevaluatedProperties"}, true
	}
	place, leaf, cut := strings.Cut(shape, "/")
	if !cut {
		return false, nil, false
	}
	placeIDs := map[string]string{"contains": "sem/contains", "depschema": "sem/dependentSchemas", "unevalprops": "sem/unevaluatedProperties", "unevalitems": "sem/unevaluatedItems"}
	leafIDs := map[string]string{"false": "sem/false-schema", "if-then-else": "sem/if-then-else", "obj-deps": "sem/dependencies", "obj-depreq": "sem/dependentRequired", "str-format": "sem/format-annotation"}
	if placeIDs[place] == "" && leafIDs[leaf] == "" {
		return false, nil, false
	}
	for _, id := range []string{placeIDs[place], leafIDs[leaf]} {
		if id != "" {
			ids = append(ids, id)
		}
	}
	// The value the leaf schema applies to (r110wfvPlaces).
	pm, _ := r110wfvObj(p)
	pa, _ := p.([]interface{})
	var arg interface{}
	switch place {
	case "root", "depschema": // dependentSchemas applies to the object itself
		arg = p
	case "prop", "unevalprops":
		arg = pm["x"]
	case "addl":
		arg = pm["a"]
	case "patprop":
		arg = pm["k1"]
	case "items", "prefix", "contains", "unevalitems":
		if len(pa) > 0 {
			arg = pa[0]
		}
	}
	m, isObj := r110wfvObj(arg)
	_, isStr := arg.(string)
	switch leaf {
	case "false":
		return false, ids, true
	case "if-then-else":
		if isObj {
			_, has := m["x"]
			return has, ids, true
		}
		return isStr, ids, true
	case "obj-deps", "obj-depreq":
		if leaf == "obj-depreq" && place != "root" {
			// A nested "$schema" does not switch the draft: the root is
			// draft-07, where dependentRequired is not a keyword.
			return true, ids, true
		}
		if !isObj {
			return leaf == "obj-depreq", ids, true
		}
		_, hx := m["x"]
		_, hk := m["k1"]
		return !hx || hk, ids, true
	case "str-format":
		return isStr, ids, true
	}
	return r110wfvCurrent(r110wfvLeafSchema(leaf), arg).class == "valid", ids, true
}

// r110wfvOutcome is how one case was explained.
type r110wfvOutcome struct {
	rule string // same, wording, json-view, marshal-panic, ref-loop, ts-parity, cyclic, explosive, hides-cycle, deferred
	fail string // non-empty: a defect
}

// r110wfvEvaluate runs one case through the current code and, where v0.5.2
// terminates (r110wfvSkippedCell), through the oracle, and explains every
// difference by a rule that is checked on this case.
func r110wfvEvaluate(c r110wfvCase, skipped map[string]string) r110wfvOutcome {
	sch := c.shape.schema
	cur, cost := r110wfvGuard(func() r110wfvResult { return r110wfvCurrentCapped(sch(), c.shape.place(c.kind.build())) })
	if cur.class == "panic" || cur.class == "hang" {
		return r110wfvOutcome{fail: fmt.Sprintf("current %s: %s", cur.class, cur.text)}
	}
	r110wfvMax.note(c.name(), cost)
	if o := cost.overMatrix(); o != "" {
		return r110wfvOutcome{fail: "current " + o}
	}
	if strings.Contains(cur.text, "too complex to validate") && cur.text != r110wfvPrefix+"data is too deeply nested or too complex to validate" {
		// r111wfv: the backstop is reported alone, never after a partial walk.
		return r110wfvOutcome{fail: "backstop issue not alone: " + cur.text[:min(len(cur.text), 200)]}
	}
	unsafe := c.kind.cyclic || c.shape.cyclic || c.shape.explosive
	if unsafe {
		key := c.kind.name + "\t" + c.shape.name
		oc, ok := skipped[key]
		if !ok {
			return r110wfvOutcome{fail: "cyclic / explosive cell missing from testdata/v052_skipped_cells.tsv (run with R110WFV_CONFIRM=write)"}
		}
		if oc == "valid" || oc == "invalid" || oc == "error" {
			// v0.5.2 terminates here (the child said so): run it.
			old, _ := r110wfvGuard(func() r110wfvResult { return r110wfvOracle(sch(), c.shape.place(c.kind.build())) })
			if old.class != oc {
				return r110wfvOutcome{fail: fmt.Sprintf("v0.5.2 returned %s, v052_skipped_cells.tsv records %s", old.class, oc)}
			}
			if old.class == cur.class && cur.class != "invalid" {
				return r110wfvOutcome{rule: "same"}
			}
			if r110wfvWording(old, cur) {
				return r110wfvOutcome{rule: "wording"}
			}
		}
		switch {
		case strings.Contains(c.kind.name, "hides-cycle"):
			// A cycle behind MarshalJSON: the input view is the marshaler's
			// output (a leaf for cycleguard); any verdict, no crash.
			return r110wfvOutcome{rule: "hides-cycle"}
		case c.shape.explosive:
			tooComplex := strings.Contains(cur.text, "too complex to validate")
			// The backstop is reported alone (r111wfv: never appended to a partial walk).
			if tooComplex && cur.text == r110wfvPrefix+"data is too deeply nested or too complex to validate" || !tooComplex && cur.class == oc {
				return r110wfvOutcome{rule: "explosive"}
			}
			return r110wfvOutcome{fail: fmt.Sprintf("exponential schema: current %s %q, v0.5.2 %s", cur.class, cur.text, oc)}
		case c.shape.cyclic:
			if cur.class == "error" && strings.Contains(cur.text, "invalid schema") || c.kind.cyclic && cur.class == "invalid" && r110wfvCycleText(cur.text) {
				return r110wfvOutcome{rule: "cyclic"}
			}
			return r110wfvOutcome{fail: fmt.Sprintf("cyclic schema: current %s %q, want a schema error", cur.class, cur.text)}
		default:
			if cur.class == "invalid" && r110wfvCycleText(cur.text) {
				return r110wfvOutcome{rule: "cyclic"}
			}
			return r110wfvOutcome{fail: fmt.Sprintf("cyclic input: current %s %q, want the cycle issue", cur.class, cur.text)}
		}
	}
	if cur.class == "invalid" && strings.HasSuffix(cur.text, "data must not be nested more than 10000 levels deep") && errors.Is(cycleguard.Check(c.shape.place(c.kind.build())), cycleguard.ErrTooDeep) {
		// #self-referencing-values-error: deeper than cycleguard.MaxDepth.
		return r110wfvOutcome{rule: "too-deep"}
	}
	if r110wfvCycleText(cur.text) {
		return r110wfvOutcome{fail: "acyclic input reported as a cycle: " + cur.text}
	}
	jv, panicked := r110wfvJSONView(c.kind.build())
	if panicked && cur.class == "invalid" && strings.Contains(cur.text, "must be JSON-encodable (encoding ") {
		return r110wfvOutcome{rule: "marshal-panic"}
	}
	// r111wfv: a value encoding/json cannot encode (an error, a func, a chan,
	// NaN, an unsupported map key), in the defaulted input, is the issue
	// "<path> must be JSON-encodable" (round-110 ruling 2), whatever v0.5.2 did.
	if r111wfvUnencodable(sch(), c.shape.place(c.kind.build())) {
		if cur.class == "invalid" && strings.Contains(cur.text, "must be JSON-encodable (encoding ") {
			return r110wfvOutcome{rule: "unencodable"}
		}
		return r110wfvOutcome{fail: fmt.Sprintf("unencodable input: current %s %q, want a \"must be JSON-encodable\" issue", cur.class, cur.text)}
	}
	// (schema.ApplyDefaults may have replaced the marshaler by a map of its
	// fields first, as v0.5.2 did: then the rules below apply.)
	p, pPanicked := r110wfvDefaulted(sch(), c.shape.place(c.kind.build()))
	if valid, ids, ok := r110wfvTSExpect(c.shape.name, p); ok && !pPanicked {
		for _, id := range ids {
			if _, known := r110wfvSemIDs[id]; !known {
				return r110wfvOutcome{fail: "ts-parity rule cites unknown semantics case " + id}
			}
		}
		if (cur.class == "valid") != valid || cur.class == "error" {
			return r110wfvOutcome{fail: fmt.Sprintf("ts-parity (%s): current %s %q, the TS / Ajv semantics give valid=%v", strings.Join(ids, ","), cur.class, cur.text, valid)}
		}
		return r110wfvOutcome{rule: "ts-parity"}
	}
	old, _ := r110wfvGuard(func() r110wfvResult { return r110wfvOracle(sch(), c.shape.place(c.kind.build())) })
	if old.class == cur.class && cur.class != "invalid" {
		return r110wfvOutcome{rule: "same"}
	}
	if r110wfvWording(old, cur) {
		return r110wfvOutcome{rule: "wording"}
	}
	refLoop := func(o r110wfvResult) bool {
		// #workflow-ref-loop-no-error: v0.5.2 failed on the loop itself.
		return o.class == "error" && strings.Contains(o.text, "circular") && strings.HasPrefix(c.shape.name, "loop/") && cur.class != "error"
	}
	if refLoop(old) {
		return r110wfvOutcome{rule: "ref-loop"}
	}
	// The JSON form: v0.5.2 run on exactly what encoding/json makes of the
	// input gives the current verdict.
	if panicked {
		return r110wfvOutcome{fail: fmt.Sprintf("panicking MarshalJSON: v0.5.2 %s %q, current %s %q", old.class, old.text, cur.class, cur.text)}
	}
	// The JSON form of the defaulted input, which is what the current code
	// validates and returns (schema.ApplyDefaults ran first, as in v0.5.2).
	_ = jv
	oldJ, _ := r110wfvGuard(func() r110wfvResult { return r110wfvOracle(sch(), p) })
	if (oldJ.class == cur.class && cur.class != "invalid") || r110wfvWording(oldJ, cur) || refLoop(oldJ) {
		return r110wfvOutcome{rule: "json-view"}
	}
	if r110wfvUniqueTypedSkip(c.shape.name, old, cur, p) {
		return r110wfvOutcome{rule: "ts-parity"}
	}
	if r := r110wfvExactRow(c, old.class, cur.class); r != nil {
		return r110wfvOutcome{rule: "row:" + r.class}
	}
	return r110wfvOutcome{fail: fmt.Sprintf("v0.5.2 %s %q, on the JSON form %s %q, current %s %q", old.class, old.text, oldJ.class, oldJ.text, cur.class, cur.text)}
}

func r110wfvLoadSkipped(t *testing.T) map[string]string {
	out, err := r110wfvReadSkippedFile()
	if err != nil {
		t.Fatalf("r110wfv: %v (R110WFV_CONFIRM=write confirms the cells v0.5.2 cannot run)", err)
	}
	return out
}

func r110wfvReadSkippedFile() (map[string]string, error) {
	b, err := os.ReadFile("testdata/v052_skipped_cells.tsv")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		c := strings.Split(line, "\t")
		if len(c) != 3 {
			return nil, fmt.Errorf("v052_skipped_cells.tsv: bad line %q", line)
		}
		out[c[0]+"\t"+c[1]] = c[2]
	}
	return out, nil
}

func TestR110wfvMatrixAgainstV052(t *testing.T) {
	skipped := r110wfvLoadSkipped(t)
	rows, err := r110wfvLoadRows()
	if err != nil {
		t.Fatalf("r110wfv: %v", err)
	}
	cases := r110wfvCases()
	if len(cases) < 3000 {
		t.Fatalf("r110wfv: matrix has %d cases, want thousands", len(cases))
	}
	rules := map[string]int{}
	start := time.Now()
	for _, c := range cases {
		if r110wfvRace && (c.kind.heavy || r110wfvRaceDeferredKinds[c.kind.name]) {
			rules["deferred"]++
			continue
		}
		t0 := time.Now()
		o := r110wfvEvaluate(c, skipped)
		if os.Getenv("R110WFV_TRACE") != "" && time.Since(t0) > 100*time.Millisecond {
			fmt.Fprintf(os.Stderr, "slow %v %s\n", time.Since(t0), c.name())
		}
		if o.fail != "" {
			t.Errorf("%s: %s", c.name(), o.fail)
			continue
		}
		rules[o.rule]++
	}
	for _, r := range rows {
		if !r.used && !r110wfvRace && !t.Failed() {
			t.Errorf("r110wfv: v052_differences.tsv row %s %s (%s -> %s) matched no case: remove it", r.kind, r.shape, r.v052, r.current)
		}
	}
	keys := make([]string, 0, len(rules))
	for k := range rules {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, rules[k]))
	}
	t.Logf("r110wfv: %d cases in %v: %s", len(cases), time.Since(start), strings.Join(parts, " "))
	t.Logf("r110wfv: costliest case by bytes %d MB (%s), by steps %d (%s)", r110wfvMax.alloc>>20, r110wfvMax.allocCase, r110wfvMax.steps, r110wfvMax.stepsCase)
}

// r110wfvRow is one exact line of testdata/v052_differences.tsv: a cell whose
// difference from v0.5.2 no checked rule explains, judged one by one. No
// globs: a row names one kind and one shape.
type r110wfvRow struct {
	kind, shape, v052, current, class, note string
	used                                    bool
}

var (
	r110wfvRowsOnce sync.Once
	r110wfvRows     map[string]*r110wfvRow
	r110wfvRowsErr  error
)

func r110wfvLoadRows() (map[string]*r110wfvRow, error) {
	r110wfvRowsOnce.Do(func() {
		b, err := os.ReadFile("testdata/v052_differences.tsv")
		if err != nil {
			r110wfvRowsErr = err
			return
		}
		r110wfvRows = map[string]*r110wfvRow{}
		for n, line := range strings.Split(string(b), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			c := strings.Split(line, "\t")
			if len(c) != 6 || strings.Contains(c[0]+c[1], "*") || (c[4] != "intended" && c[4] != "ts-parity") {
				r110wfvRowsErr = fmt.Errorf("v052_differences.tsv line %d: want kind, shape (exact, no glob), v052, current, class (intended or ts-parity), note", n+1)
				return
			}
			key := c[0] + "\t" + c[1]
			if r110wfvRows[key] != nil {
				r110wfvRowsErr = fmt.Errorf("v052_differences.tsv line %d: duplicate cell %s", n+1, key)
				return
			}
			r110wfvRows[key] = &r110wfvRow{kind: c[0], shape: c[1], v052: c[2], current: c[3], class: c[4], note: c[5]}
		}
	})
	return r110wfvRows, r110wfvRowsErr
}

func r110wfvExactRow(c r110wfvCase, oldClass, curClass string) *r110wfvRow {
	rows, err := r110wfvLoadRows()
	if err != nil {
		return nil
	}
	r := rows[c.kind.name+"\t"+c.shape.name]
	if r == nil || r.v052 != oldClass || r.current != curClass {
		return nil
	}
	r.used = true
	return r
}

var r110wfvDupIndex = regexp.MustCompile(`uniqueItems: duplicate item at index (\d+)`)

// r110wfvUniqueTypedSkip is the sem/uniqueItems-typed rule: under the
// arr-items leaf (items of type string, uniqueItems), v0.5.2 reported a
// duplicate whose item is not a string, which Ajv's typed fast path skips
// (the items keyword reports it): the current issues have that item's type
// error and no duplicate issue.
func r110wfvUniqueTypedSkip(shape string, old, cur r110wfvResult, p interface{}) bool {
	if old.class != "invalid" || cur.class != "invalid" || strings.Contains(cur.text, "duplicate items") {
		return false
	}
	base := ""
	switch shape {
	case "root/arr-items":
	case "prop/arr-items":
		m, _ := r110wfvObj(p)
		p, base = m["x"], "/x"
	default:
		return false
	}
	arr, _ := p.([]interface{})
	mt := r110wfvDupIndex.FindStringSubmatch(old.text)
	if mt == nil {
		return false
	}
	i, _ := strconv.Atoi(mt[1])
	if i >= len(arr) {
		return false
	}
	if _, isStr := arr[i].(string); isStr {
		return false
	}
	return r110wfvCurPaths(cur.text)[fmt.Sprintf("data%s/%d", base, i)]
}

// TestR111integOracleReadsUncappedIssues: a result cut by the 1 MiB issue cap
// carries the whole issue list for the wording rule (CI run 46525042743, fuzz
// input 9a10f05929f90d15: the v0.5.2 path was among the issues the cap cut).
func TestR111integOracleReadsUncappedIssues(t *testing.T) {
	var sh r110wfvShape
	for _, s := range r110wfvShapes() {
		if s.name == "loop/loop-addl@root" {
			sh = s
		}
	}
	if sh.name == "" {
		t.Fatal("shape loop/loop-addl@root not found")
	}
	k, ok := adversarial.KindByName("deep-chain-map-10k")
	if !ok {
		t.Fatal("kind deep-chain-map-10k not found")
	}
	cur := r110wfvCurrent(sh.schema(), sh.place(k.Build()))
	if !strings.HasSuffix(cur.text, " more issues") {
		t.Fatalf("expected a capped result, got %d bytes", len(cur.text))
	}
	if len(cur.full) <= len(cur.text) || strings.HasSuffix(cur.full, " more issues") {
		t.Fatalf("full list: %d bytes (capped text %d)", len(cur.full), len(cur.text))
	}
	full, capped := r110wfvCurPaths(cur.full), r110wfvCurPaths(cur.text)
	if len(full) <= len(capped) {
		t.Fatalf("full list has %d paths, capped %d", len(full), len(capped))
	}
	if ajvIssueBytesOverride.Load() != 0 {
		t.Fatal("the cap override was left set")
	}
}
