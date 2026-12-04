package telemetry

import (
	"encoding/json"
	"math/rand"
	"runtime"
	"strings"
	"testing"
)

type r116v3Gen struct{ r *rand.Rand }

func (g r116v3Gen) body() any {
	pos := r116v3Positions()
	if g.r.Intn(3) == 0 {
		return map[string]any{"model": "m", "input": []any{"a", 1, nil}}
	}
	return pos[g.r.Intn(len(pos))](r116v3Secret)
}

func (g r116v3Gen) wrapStr(v any) any {
	s := r116v3Enc(v)
	for i := g.r.Intn(5); i > 0; i-- {
		s = r116v3Enc(s)
	}
	return s
}

func (g r116v3Gen) node(depth int) any {
	switch n := g.r.Intn(10); {
	case depth <= 0 || n < 3:
		switch g.r.Intn(5) {
		case 0:
			return g.body()
		case 1:
			return g.wrapStr(g.body())
		case 2:
			return []string{"x", "[DONE]", "{", "[1", "\"q\"", ""}[g.r.Intn(6)]
		case 3:
			return float64(g.r.Intn(9))
		}
		return nil
	case n < 8:
		k := g.r.Intn(4)
		a := make([]any, 0, k)
		for i := 0; i < k; i++ {
			a = append(a, g.node(depth-1))
		}
		return a
	}
	return g.wrapStr(g.node(depth - 1))
}

// Pre-filter equivalence (r116 redact-normal: the probe of the old scanner is
// now the byte pre-filter mayRedact): a value the pre-filter lets through
// changes exactly when a plain full decode + bodyNode changes it, and the
// pre-filter never says "clean" for a value the full redaction changes.
func TestR116v3ProbeEquivalence(t *testing.T) {
	g := r116v3Gen{rand.New(rand.NewSource(116003))}
	var cases, changedCases int
	for i := 0; i < 6000; i++ {
		v := g.node(1 + g.r.Intn(4))
		raw := []byte(r116v3Enc(v))
		if len(raw) == 0 || (raw[0] != '[' && raw[0] != '{' && raw[0] != '"') {
			continue
		}
		cases++
		for layer := 0; layer <= maxStringUnwrap; layer++ {
			tree, ok := decodeTree(raw)
			if !ok {
				t.Fatal("generator produced invalid JSON")
			}
			_, refChanged := bodyNode(tree, layer, 0)
			if raw[0] == '"' {
				// a string value is a text layer of its own
				var str string
				_ = json.Unmarshal(raw, &str)
				_, refChanged = redactString(str, layer+1)
			}
			out, changed, ok := redactJSONValues(raw, layer)
			if !ok {
				continue
			}
			if refChanged {
				changedCases++
			}
			if refChanged != changed {
				t.Errorf("layer %d: full redaction changed=%v, redactJSONValues changed=%v: %.200s", layer, refChanged, changed, raw)
			}
			if raw[0] == '{' && !mayRedact(raw, false, bodyWords...) && refChanged {
				t.Errorf("layer %d: pre-filter says clean but the full redaction changes it: %.200s", layer, raw)
			}
			if !changed && r116v3DeepHas(string(raw), 0) && layer == 0 && !refChanged {
				t.Errorf("unchanged output holds the secret (reference agrees nothing changes): %.200s", raw)
			}
			if changed && r116v3DeepHas(string(out), 0) {
				t.Errorf("layer %d: LEAK in changed output of %.200s", layer, raw)
			}
		}
	}
	t.Logf("cases %d, reference-changed cells %d", cases, changedCases)
	_ = strings.Contains
}

func r116v3Nest(depth int, shape string, body string) string {
	s := body
	for i := 0; i < depth; i++ {
		switch shape {
		case "arr":
			s = "[" + s + "]"
		case "arr-pad":
			s = `["x",` + s + `,{"a":1}]`
		case "sse":
			s = "[" + s + "]"
		case "arrstr":
			s = "[" + r116v3Enc(s) + "]"
		}
	}
	if shape == "sse" {
		return "data: " + s + "\n\n"
	}
	return s
}

// Cost is linear: allocations (not wall time) of the text redaction grow by at
// most 5x when the nesting grows 4x, for every nesting shape. (arrstr nests
// strings, so its depth is bounded by the unwrap limit: it is measured at 1..3.)
func TestR116v3CostLinear(t *testing.T) {
	body := r116v3Enc(r116v3Positions()[0](r116v3Secret))
	for _, shape := range []string{"arr", "arr-pad", "sse"} {
		allocs := func(d int) float64 {
			text := []byte(r116v3Nest(d, shape, body))
			return testing.AllocsPerRun(2, func() { redactTextBody(text) })
		}
		a1, a2 := allocs(200), allocs(800)
		t.Logf("%s: depth 200 %.0f allocs, depth 800 %.0f allocs", shape, a1, a2)
		if a2 > 5*a1 {
			t.Errorf("%s: nesting x4 costs x%.1f allocations", shape, a2/a1)
		}
		// and the output holds no secret
		out, _ := redactTextBody([]byte(r116v3Nest(800, shape, body)))
		if r116v3DeepHas(string(out), 0) {
			t.Errorf("%s: leak at depth 800", shape)
		}
	}
}

// A body whose size doubles: wide arrays of bodies are linear too.
func TestR116v3CostWide(t *testing.T) {
	body := r116v3Enc(r116v3Positions()[0](r116v3Secret))
	mk := func(n int) []byte {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = body
		}
		return []byte("[" + strings.Join(parts, ",") + "]")
	}
	allocs := func(n int) float64 {
		text := mk(n)
		return testing.AllocsPerRun(2, func() { redactTextBody(text) })
	}
	a1, a2 := allocs(100), allocs(400)
	t.Logf("wide: 100 %.0f 400 %.0f", a1, a2)
	if a2 > 5*a1 {
		t.Errorf("width x4 costs x%.1f allocations", a2/a1)
	}
}

// Nesting x8 costs about x8, not x64: the text of a nested array is read in
// one pass. The bound is on work the test can count, not on time (round 117:
// the wall-clock ratio failed at load 200): allocations and allocated bytes of
// redactTextBody at depth 8000 are at most 16x those at depth 1000 (measured
// about x8 for both shapes, with and without a secret; a pass per nesting
// level allocates per level and comes out near x64). The bytes are read from
// runtime.MemStats with GOMAXPROCS 1 and the GC run first, as
// testing.AllocsPerRun does for counts.
func TestR116v3NestingCostIsLinear(t *testing.T) {
	body := r116v3Enc(r116v3Positions()[0](r116v3Secret))
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	cost := func(text []byte) (allocs, bytes float64) {
		allocs = testing.AllocsPerRun(3, func() { redactTextBody(text) })
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		for i := 0; i < 3; i++ {
			redactTextBody(text)
		}
		runtime.ReadMemStats(&m1)
		return allocs, float64(m1.TotalAlloc-m0.TotalAlloc) / 3
	}
	for _, shape := range []string{"arr", "arr-pad"} {
		for _, b := range []string{body, `{"a":1}`} {
			sa, sb := cost([]byte(r116v3Nest(1000, shape, b)))
			ba, bb := cost([]byte(r116v3Nest(8000, shape, b)))
			if sa < 1 || sb < 1 {
				t.Fatalf("%s (secret %v): depth 1000 allocated nothing (allocs %.0f, bytes %.0f): the measure is broken", shape, b == body, sa, sb)
			}
			if ba > 16*sa || bb > 16*sb {
				t.Errorf("%s (secret %v): depth 1000 costs %.0f allocations / %.0f bytes, depth 8000 %.0f / %.0f (x%.1f / x%.1f, bound x16)",
					shape, b == body, sa, sb, ba, bb, ba/sa, bb/sb)
			}
		}
	}
}
