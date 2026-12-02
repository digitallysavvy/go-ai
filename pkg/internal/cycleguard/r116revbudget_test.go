package cycleguard

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"
	"time"
)

type r116zero struct{}

// A plain tree has no shared container; its values must never be identified
// by an address the runtime hands to every zero-size value.
func TestR116revbudgetZeroSizeValuesAreNotIdentities(t *testing.T) {
	const n = 60000 // 120,000 units against a limit of 40,000
	cases := map[string]any{
		"pointers to struct{}": func() any {
			s := make([]*r116zero, n)
			for i := range s {
				s[i] = new(r116zero)
			}
			return s
		}(),
		"slices of struct{}": func() any {
			s := make([][]r116zero, n)
			for i := range s {
				s[i] = make([]r116zero, 1)
			}
			return s
		}(),
		"pointers to [0]int": func() any {
			s := make([]*[0]int, n)
			for i := range s {
				s[i] = new([0]int)
			}
			return s
		}(),
	}
	for name, v := range cases {
		b := NewBudget(40000)
		b.CountJSON(v)
		if b.Exceeded() || b.Reentered() {
			t.Errorf("%s: plain tree of %d values: reentered=%v repeated=%d total=%d", name, n, b.Reentered(), b.Repeated(), b.Total())
		}
	}
}

// ---- CountJSON against encoding/json over generated values ----------------

type r116mv struct{ A, B any }              // marshaler by value
func (r116mv) MarshalJSON() ([]byte, error) { return []byte(`1`), nil }

type r116mp struct{ A, B any }               // marshaler by pointer
func (*r116mp) MarshalJSON() ([]byte, error) { return []byte(`2`), nil }

type r116tm struct{ A, B any }               // text marshaler by pointer
func (*r116tm) MarshalText() ([]byte, error) { return []byte(`t`), nil }

type r116key struct{ s string }                // map key text marshaler
func (k r116key) MarshalText() ([]byte, error) { return []byte(k.s), nil }

type r116Emb struct{ X, Y any }
type r116emb2 struct{ P, Q any }
type r116Node struct {
	r116Emb                   // embedded exported
	*r116emb2                 // embedded unexported pointer
	A         any             `json:"a"`
	B         []any           `json:"b,omitempty"`
	C         map[string]any  `json:"c"`
	D         *r116Node       `json:"d"`
	E         [2]any          `json:"e"`
	F         json.RawMessage `json:"f"`
	G         json.Number     `json:"g"`
	H         time.Time       `json:"h"`
	I         []byte          `json:"i"`
	J         r116mp          `json:"j"`
	K         *r116mp         `json:"k"`
	L         map[r116key]any `json:"l"`
	M         map[int]any     `json:"m"`
	N         any             `json:"-"`
	O         any             `json:"o,string"`
	hidden    any
}

type r116gen struct {
	r *rand.Rand
	// omit is set when the value uses omitempty fields that are empty
}

func (g *r116gen) val(d int) any {
	if d <= 0 {
		switch g.r.Intn(4) {
		case 0:
			return g.r.Intn(100)
		case 1:
			return "s"
		case 2:
			return nil
		}
		return true
	}
	switch g.r.Intn(9) {
	case 0:
		return map[string]any{"x": g.val(d - 1), "y": g.val(d - 1)}
	case 1:
		return []any{g.val(d - 1), g.val(d - 1)}
	case 2:
		return g.node(d - 1)
	case 3:
		return *g.node(d - 1)
	case 4:
		return r116mv{A: g.val(d - 1)}
	case 5:
		return &r116mp{A: g.val(d - 1)}
	case 6:
		p := r116mp{A: g.val(d - 1)}
		return p // value: pointer receiver not called when held in an interface
	case 7:
		return &r116tm{A: g.val(d - 1)}
	}
	return []any{g.val(d - 1)}
}

func (g *r116gen) node(d int) *r116Node {
	n := &r116Node{}
	if g.r.Intn(2) == 0 {
		n.r116Emb = r116Emb{X: g.val(d), Y: g.val(d)}
	}
	if g.r.Intn(2) == 0 {
		n.r116emb2 = &r116emb2{P: g.val(d), Q: g.val(d)}
	}
	n.A = g.val(d)
	n.B = []any{g.val(d)} // omitempty: the empty case is the one documented over-count
	n.C = map[string]any{"k": g.val(d)}
	if g.r.Intn(2) == 0 && d > 0 {
		n.D = g.node(d - 1)
	}
	n.E = [2]any{g.val(d), g.val(d)}
	n.F = json.RawMessage(`7`)
	n.G = "12"
	n.H = time.Unix(1, 0).UTC()
	n.I = []byte("abc")
	n.J = r116mp{A: g.val(d)}
	if g.r.Intn(2) == 0 {
		n.K = &r116mp{A: g.val(d)}
	}
	n.L = map[r116key]any{{"a"}: g.val(d)}
	n.M = map[int]any{1: g.val(d)}
	n.N = g.val(d)
	n.O = 5
	n.hidden = g.val(d)
	return n
}

// jsonValues counts the JSON values of text, except that a value inside a
// marshaler's output is not seen (the generated marshalers write one scalar,
// RawMessage is subtracted by the caller).
func r116jsonValues(t *testing.T, text []byte) int {
	dec := json.NewDecoder(bytes.NewReader(text))
	n, depthKey := 0, 0
	_ = depthKey
	var walk func(tok json.Token, isKeyPos bool)
	_ = walk
	// count: every scalar, and every object/array start, not object keys
	type frame struct {
		obj    bool
		expKey bool
	}
	var stack []frame
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		if len(stack) > 0 && stack[len(stack)-1].obj && stack[len(stack)-1].expKey {
			stack[len(stack)-1].expKey = false
			if _, ok := tok.(string); ok {
				continue // a key
			}
		}
		switch tk := tok.(type) {
		case json.Delim:
			switch tk {
			case '{', '[':
				n++
				stack = append(stack, frame{obj: tk == '{', expKey: tk == '{'})
				continue
			default:
				stack = stack[:len(stack)-1]
			}
		default:
			n++
		}
		if len(stack) > 0 && stack[len(stack)-1].obj {
			stack[len(stack)-1].expKey = true
		}
	}
	return n
}

func TestR116revbudgetCountJSONNeverUnderCountsEncodingJSON(t *testing.T) {
	g := &r116gen{r: rand.New(rand.NewSource(116))}
	under, equal, over := 0, 0, 0
	for i := 0; i < 3000; i++ {
		v := g.val(4)
		text, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		b := NewBudget(1 << 30)
		b.CountJSON(v)
		written := r116jsonValues(t, text)
		switch {
		case b.Total() < written:
			under++
			if under < 4 {
				t.Errorf("value %d (%T): CountJSON %d < %d values written (%d bytes of JSON)", i, v, b.Total(), written, len(text))
			}
		case b.Total() == written:
			equal++
		default:
			over++
		}
	}
	t.Logf("3000 generated values: under %d, equal %d, over %d (over = omitempty / unexported / json:\"-\" fields counted, never written)", under, equal, over)
}

// A caller that has entered a container itself must not have it entered a
// second time by the count: that made it a re-entry of itself, and every
// value inside it repeated work.
func TestR116revbudgetCountJSONEnteredDoesNotReenterTheRoot(t *testing.T) {
	big := make([]int, 2*WorkLimit)
	for _, entered := range []bool{false, true} {
		b := NewBudget(WorkLimit)
		b.Work(budgetProbe + 1) // past the probe: identities are recorded
		tok := b.Enter(&big)
		var exceeded bool
		if entered {
			exceeded = b.CountJSONEntered(&big)
		} else {
			exceeded = b.CountJSON(&big)
		}
		b.Leave(tok)
		if entered && (exceeded || b.Reentered()) {
			t.Fatalf("CountJSONEntered of a plain %d-value slice: exceeded=%v reentered=%v", len(big), exceeded, b.Reentered())
		}
		if !entered && !b.Reentered() {
			t.Fatal("CountJSON must enter the root itself (the pair of the two calls is the control)")
		}
	}
}
