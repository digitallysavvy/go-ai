package adversarial

import (
	"fmt"
	"strings"
)

// Round 115 review generators: legitimate shared values (RevEnum*, RevDefault*,
// RevOptions*, RevPoly, RevWide) and adversarial ones (RevPad, RevAlias,
// RevMixed, RevBytes, RevTyped*). Every one is a pure builder.

// RevEnumSchema is a schema of `props` properties sharing one object that holds
// an enum of `entries` strings.
func RevEnumSchema(entries, props int) map[string]any {
	enum := make([]any, entries)
	for i := range enum {
		enum[i] = fmt.Sprintf("value-%04d", i)
	}
	shared := map[string]any{"type": "string", "enum": enum}
	p := make(map[string]any, props)
	for i := 0; i < props; i++ {
		p[fmt.Sprintf("p%05d", i)] = shared
	}
	return map[string]any{"type": "object", "properties": p}
}

// RevDefaultList is `tools` tool definitions sharing one default list of n strings.
func RevDefaultList(n, tools int) []any {
	def := make([]any, n)
	for i := range def {
		def[i] = fmt.Sprintf("d%d", i)
	}
	out := make([]any, tools)
	for i := range out {
		out[i] = map[string]any{"name": fmt.Sprintf("t%d", i), "parameters": map[string]any{"type": "object", "default": def}}
	}
	return out
}

// RevOptionsMessages is n messages sharing one options map of ten members.
func RevOptionsMessages(n int) []any {
	opts := map[string]any{}
	for i := 0; i < 10; i++ {
		opts[fmt.Sprintf("o%d", i)] = "v"
	}
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"role": "user", "content": "hi", "options": opts}
	}
	return out
}

// RevPoly is `levels` levels of sharing: level 0 is a map of `leaf` strings,
// every level above holds `fan` references to the level below (fan^levels
// repeated leaves: polynomial, not exponential).
func RevPoly(levels, fan, leaf int) any {
	l0 := make(map[string]any, leaf)
	for i := 0; i < leaf; i++ {
		l0[fmt.Sprintf("k%d", i)] = "v"
	}
	var cur any = l0
	for l := 0; l < levels; l++ {
		s := make([]any, fan)
		for i := range s {
			s[i] = cur
		}
		cur = s
	}
	return cur
}

// RevWide is n references to one list of m strings (n*m repeated values).
func RevWide(n, m int) []any {
	l := make([]any, m)
	for i := range l {
		l[i] = "v"
	}
	return RevPlaces(l, n)
}

// RevPad is a k-level map ladder plus `pad` distinct values at the top (the
// amplification of the ladder is held down by the padding).
func RevPad(k, pad int) any {
	p := make([]any, pad)
	for i := range p {
		p[i] = fmt.Sprintf("p%d", i)
	}
	return map[string]any{"pad": p, "ladder": revLadderMap(k)}
}

// RevPadAfterProbe is a list: 70,000 distinct strings (past the budget probe),
// `pad` distinct one-member maps (distinct work after the probe), then a k-level map ladder. The ladder's
// amplification is Repeated / pad.
func RevPadAfterProbe(k, pad int) []any {
	out := make([]any, 0, 70000+pad+1)
	for i := 0; i < 70000; i++ {
		out = append(out, "p")
	}
	for i := 0; i < pad; i++ {
		out = append(out, map[string]any{"i": i}) // distinct containers, recorded after the probe
	}
	return append(out, revLadderMap(k))
}

// RevAlias is a slice a of n elements where a[i] is the prefix a[:i] of the
// same backing array (distinct lengths, one data pointer): 2^n paths.
func RevAlias(n int) []any {
	a := make([]any, n)
	a[0] = 1
	for i := 1; i < n; i++ {
		a[i] = a[:i]
	}
	return a
}

// RevMixedNode is the struct of the mixed ladder.
type RevMixedNode struct{ A, B any }

// RevMixed is k levels whose container kind rotates map, slice, pointer,
// struct value, all reached through interface values.
func RevMixed(k int) any {
	var cur any = map[string]any{"leaf": 1}
	for i := 0; i < k; i++ {
		switch i % 4 {
		case 0:
			cur = map[string]any{"a": cur, "b": cur}
		case 1:
			cur = []any{cur, cur}
		case 2:
			cur = &RevMixedNode{A: cur, B: cur}
		default:
			cur = RevMixedNode{A: cur, B: cur}
		}
	}
	return cur
}

// RevBytes is a k-level map ladder whose every level holds a string of pad bytes.
func RevBytes(k, pad int) map[string]any {
	s := strings.Repeat("x", pad)
	m := map[string]any{"leaf": 1}
	for i := 0; i < k; i++ {
		m = map[string]any{"a": m, "b": m, "pad": s}
	}
	return m
}

// RevKeyBytes is a k-level map ladder whose every level holds a map key of pad bytes.
func RevKeyBytes(k, pad int) map[string]any {
	key := strings.Repeat("k", pad)
	m := map[string]any{"leaf": 1}
	for i := 0; i < k; i++ {
		m = map[string]any{"a": m, "b": m, key: 1}
	}
	return m
}

// RevTyped is a struct with a list of m ints and a string.
type RevTyped struct {
	L []int  `json:"l"`
	S string `json:"s"`
}

// RevTypedWide is n pointers to one RevTyped holding m ints.
func RevTypedWide(n, m int) []*RevTyped {
	t := &RevTyped{L: make([]int, m), S: "s"}
	out := make([]*RevTyped, n)
	for i := range out {
		out[i] = t
	}
	return out
}

// RevPtrNode is the typed ladder node with a padding string field.
type RevPtrNode struct {
	A, B *RevPtrNode
	Pad  string
}

// RevTypedBytes is k levels of &RevPtrNode{A: below, B: below, Pad: pad bytes}.
func RevTypedBytes(k, pad int) *RevPtrNode {
	s := strings.Repeat("x", pad)
	n := &RevPtrNode{Pad: s}
	for i := 0; i < k; i++ {
		n = &RevPtrNode{A: n, B: n, Pad: s}
	}
	return n
}

// RevPlaces is a list of n references to obj.
func RevPlaces(obj any, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = obj
	}
	return out
}

func revLadderMap(k int) map[string]any {
	m := map[string]any{"leaf": 1}
	for i := 0; i < k; i++ {
		m = map[string]any{"a": m, "b": m}
	}
	return m
}

// RevCase is one named value of the review matrix; Accept is what the rule
// says (true: must be accepted, false: must be rejected).
type RevCase struct {
	Name   string
	Accept bool
	Build  func() any
}

// RevCases is the generated matrix of the round-115 review (untyped values).
func RevCases() []RevCase {
	c := []RevCase{
		{"enum200x5000", true, func() any { return RevEnumSchema(200, 5000) }},
		{"default2000x500", true, func() any { return RevDefaultList(2000, 500) }},
		{"options10x10000", true, func() any { return RevOptionsMessages(10000) }},
		{"poly3x30", true, func() any { return RevPoly(3, 30, 10) }},
		{"poly3x40", true, func() any { return RevPoly(3, 40, 10) }},
		{"poly2x300", true, func() any { return RevPoly(2, 300, 10) }},
		{"wide1000x2000", true, func() any { return RevWide(1000, 2000) }},
		{"ladderMap30", false, func() any { return revLadderMap(30) }},
		{"pad1100ladder40", false, func() any { return RevPad(40, 1100) }},
		{"pad3000ladder40", false, func() any { return RevPad(40, 3000) }},
		{"pad30000ladder40", false, func() any { return RevPad(40, 30000) }},
		{"padAfterProbe2000ladder40", false, func() any { return RevPadAfterProbe(40, 2000) }},
		{"padAfterProbe200000ladder40", false, func() any { return RevPadAfterProbe(40, 200000) }},
		{"alias40", false, func() any { return RevAlias(40) }},
		{"mixed40", false, func() any { return RevMixed(40) }},
		{"typedWide1000x3500", true, func() any { return RevTypedWide(1000, 3500) }},
		{"typedLadder40", false, func() any { return RevTypedBytes(40, 0) }},
		{"bytes40pad1k", false, func() any { return RevBytes(40, 1024) }},
		{"keybytes40pad1k", false, func() any { return RevKeyBytes(40, 1024) }},
		{"typedBytes40pad1k", false, func() any { return RevTypedBytes(40, 1024) }},
	}
	return c
}
