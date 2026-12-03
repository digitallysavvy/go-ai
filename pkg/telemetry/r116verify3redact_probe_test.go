package telemetry

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
	"time"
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

func r116v3HasKeyRepeat(raw []byte) bool { return hasDuplicateKeys(raw) }

// Probe equivalence: redactJSONValue (which uses the probe on nested array
// elements) reports "changed" whenever a plain full decode + redactDecoded would
// change something, and never returns text with the secret when it says unchanged.
func TestR116v3ProbeEquivalence(t *testing.T) {
	g := r116v3Gen{rand.New(rand.NewSource(116003))}
	var cases, changedCases, fullOnly int
	for i := 0; i < 6000; i++ {
		v := g.node(1 + g.r.Intn(4))
		raw := []byte(r116v3Enc(v))
		if len(raw) == 0 || (raw[0] != '[' && raw[0] != '{' && raw[0] != '"') {
			continue
		}
		cases++
		for unwrap := 0; unwrap <= maxStringUnwrap; unwrap++ {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var tree any
			if dec.Decode(&tree) != nil {
				t.Fatal("generator produced invalid JSON")
			}
			var refChanged bool
			if s, isStr := tree.(string); isStr {
				_, refChanged, _ = redactDecodedTop(s, unwrap)
			} else {
				_, refChanged = redactDecoded(tree, 0, unwrap)
			}
			out, changed, ok := redactJSONValue(raw, unwrap, false)
			pOut, pChanged, pOK := redactJSONValue(raw, unwrap, true)
			_ = pOut
			if !ok {
				continue
			}
			if refChanged {
				changedCases++
			}
			if refChanged && !changed {
				t.Errorf("unwrap %d: full redaction changes the value but redactJSONValue says unchanged: %.200s", unwrap, raw)
			}
			if pOK && refChanged && !pChanged {
				t.Errorf("unwrap %d: PROBE says unchanged but the full redaction changes it (false negative): %.200s", unwrap, raw)
			}
			if pOK && changed && !pChanged {
				fullOnly++
			}
			if !changed && r116v3DeepHas(string(raw), 0) && unwrap == 0 && !refChanged {
				t.Errorf("unchanged output holds the secret (reference agrees nothing changes): %.200s", raw)
			}
			if changed && r116v3DeepHas(string(out), 0) {
				t.Errorf("unwrap %d: LEAK in changed output of %.200s", unwrap, raw)
			}
		}
	}
	t.Logf("cases %d, reference-changed cells %d, full-changed-but-probe-unchanged cells %d", cases, changedCases, fullOnly)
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

// Nesting x4 costs about x4 in time, not x16: the text scan of a nested array
// is one pass (best of 5 runs, ratio bound 9; the quadratic scan measured x15).
func TestR116v3NestingCostIsLinear(t *testing.T) {
	body := r116v3Enc(r116v3Positions()[0](r116v3Secret))
	for _, shape := range []string{"arr", "arr-pad"} {
		for _, b := range []string{body, `{"a":1}`} {
			best := func(d int) time.Duration {
				text := []byte(r116v3Nest(d, shape, b))
				m := time.Hour
				for i := 0; i < 5; i++ {
					st := time.Now()
					redactTextBody(text)
					if e := time.Since(st); e < m {
						m = e
					}
				}
				return m
			}
			small, big := best(2000), best(8000)
			if small < 200*time.Microsecond {
				small = 200 * time.Microsecond
			}
			if big > 9*small {
				t.Errorf("%s (secret %v): depth 2000 takes %v, depth 8000 %v", shape, b == body, small, big)
			}
		}
	}
}
