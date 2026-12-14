package adversarial

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
)

// A generated corpus of small shared DAGs for the differential tests of the
// round-115 budget: every value is far below any budget, so a walker that
// copies, serializes or validates it must give the same result before and
// after the budget (the golden files of the packages are made from the
// round-113 code at 8c5fdb72b). Values mix maps, slices (also sub-slices of
// one backing array), pointers, structs with embedded / unexported / tagged
// fields, interfaces and marshalers, with a sharing degree that varies with
// the seed. It depends on nothing but the standard library, so the same file
// compiles in an older export.

// CorpusNode is a plain pointer node.
type CorpusNode struct {
	A, B *CorpusNode
	V    int
	S    string
}

// CorpusTagged has tags, an ignored field and an unexported field.
type CorpusTagged struct {
	X      *CorpusTagged `json:"x,omitempty"`
	Y      any           `json:"why"`
	Skip   *CorpusTagged `json:"-"`
	hidden *CorpusTagged
	N      int `json:"n,string"`
}

// CorpusEmbInner is embedded by value in CorpusEmb.
type CorpusEmbInner struct {
	L *CorpusEmb
	R any
}

type corpusEmbHidden struct {
	P *CorpusEmb
	Q []any
}

// CorpusEmb embeds an exported struct and a pointer to an unexported one.
type CorpusEmb struct {
	CorpusEmbInner
	*corpusEmbHidden
	Z any
}

// CorpusMarsh marshals itself.
type CorpusMarsh struct {
	V   int
	Kid *CorpusNode
}

// MarshalJSON writes only V.
func (m CorpusMarsh) MarshalJSON() ([]byte, error) { return []byte(fmt.Sprintf(`{"m":%d}`, m.V)), nil }

// CorpusText marshals itself as text.
type CorpusText struct{ V string }

// MarshalText writes V.
func (t CorpusText) MarshalText() ([]byte, error) { return []byte("t:" + t.V), nil }

// CorpusSeeds is the number of seeds the differential tests run.
const CorpusSeeds = 400

type corpusGen struct {
	r     *rand.Rand
	pool  []any
	size  []int // values of the JSON form of each pool member
	cap   int
	plain bool
}

func (g *corpusGen) pick() int {
	n := len(g.pool)
	// bias to recent members: sharing of the last levels
	if g.r.Intn(3) > 0 && n > 4 {
		return n - 1 - g.r.Intn(4)
	}
	return g.r.Intn(n)
}

func (g *corpusGen) add(v any, size int) {
	g.pool = append(g.pool, v)
	g.size = append(g.size, size)
}

// kids picks up to n members within the size cap.
func (g *corpusGen) kids(n int) ([]any, int) {
	var out []any
	total := 0
	for i := 0; i < n; i++ {
		j := g.pick()
		if total+g.size[j] > g.cap {
			continue
		}
		out = append(out, g.pool[j])
		total += g.size[j]
	}
	return out, total
}

// Corpus returns the shared DAG of the seed.
func Corpus(seed int64) any { return corpus(seed, false) }

// CorpusPlain is Corpus without the leaves and kinds a config sanitizer drops
// (marshalers, invalid UTF-8, empty containers), so that most of it survives.
func CorpusPlain(seed int64) any { return corpus(seed, true) }

func corpus(seed int64, plain bool) any {
	g := &corpusGen{r: rand.New(rand.NewSource(seed)), cap: 1500, plain: plain}
	leaves := []any{1, 2.5, "s", "", true, nil, json.Number("7"), "\xff\xfe bad", "<&>", int8(3), uint16(9), []any{}, map[string]any{}, CorpusMarsh{V: 3}, CorpusText{V: "x"}, float32(1.5)}
	if plain {
		leaves = []any{1, 2.5, "s", true, nil, int8(3), uint16(9), float32(1.5), "<&>"}
	}
	for _, l := range leaves {
		g.add(l, 1)
	}
	levels := 3 + int(seed%6)
	width := 2 + int(seed%5)
	for lv := 0; lv < levels; lv++ {
		for w := 0; w < width; w++ {
			g.build(seed)
		}
	}
	// a root holding the last few members
	root := map[string]any{}
	for i := 0; i < 3 && i < len(g.pool); i++ {
		j := len(g.pool) - 1 - i
		root[fmt.Sprintf("r%d", i)] = g.pool[j]
	}
	return root
}

func (g *corpusGen) build(seed int64) {
	k := g.r.Intn(9)
	if g.plain && k == 7 {
		k = 2
	}
	switch k {
	case 0, 1:
		ks, n := g.kids(2 + g.r.Intn(3))
		m := map[string]any{}
		for i, k := range ks {
			m[fmt.Sprintf("k%d", i)] = k
		}
		g.add(m, 1+n)
	case 2:
		ks, n := g.kids(1 + g.r.Intn(4))
		g.add(append([]any(nil), ks...), 1+n)
	case 3:
		// sub-slices of one backing array, at different lengths
		back := make([]any, 6)
		total := 0
		for i := range back {
			j := g.pick()
			back[i] = g.pool[j]
			total += g.size[j]
		}
		if total > g.cap {
			return
		}
		a, b := back[0:3], back[1:5]
		g.add(a, 1+total/2)
		g.add(b, 1+total/2)
		g.add(back, 1+total)
	case 4:
		ks, n := g.kids(2)
		nd := &CorpusNode{V: g.r.Intn(9), S: "n"}
		if len(ks) > 0 {
			nd.A = ptrNode(ks[0])
		}
		if len(ks) > 1 {
			nd.B = ptrNode(ks[1])
		}
		g.add(nd, 1+n)
	case 5:
		ks, n := g.kids(2)
		t := &CorpusTagged{N: g.r.Intn(5)}
		if len(ks) > 0 {
			t.Y = ks[0]
			if tt, ok := ks[0].(*CorpusTagged); ok {
				t.X = tt
				t.Skip = tt
			}
		}
		if len(ks) > 1 {
			t.hidden, _ = ks[1].(*CorpusTagged)
		}
		g.add(t, 1+n)
	case 6:
		ks, n := g.kids(3)
		e := &CorpusEmb{corpusEmbHidden: &corpusEmbHidden{}}
		if len(ks) > 0 {
			e.R = ks[0]
		}
		if len(ks) > 1 {
			e.Q = []any{ks[1]}
			if ee, ok := ks[1].(*CorpusEmb); ok {
				e.L = ee
				e.P = ee
			}
		}
		if len(ks) > 2 {
			e.Z = ks[2]
		}
		g.add(e, 1+n)
	case 7:
		ks, n := g.kids(1)
		var kid any = CorpusMarsh{V: g.r.Intn(9)}
		if len(ks) > 0 {
			kid = ks[0]
		}
		g.add([]any{kid, CorpusMarsh{V: 1}}, 2+n)
	case 8:
		// a typed map and a typed slice
		ks, n := g.kids(2)
		tm := map[string]*CorpusNode{}
		for i, k := range ks {
			tm[fmt.Sprintf("t%d", i)] = ptrNode(k)
		}
		g.add(tm, 1+n)
	}
}

func ptrNode(v any) *CorpusNode {
	if n, ok := v.(*CorpusNode); ok {
		return n
	}
	return &CorpusNode{V: 1, S: "w"}
}

// CorpusSchema returns a JSON Schema-shaped shared DAG for the seed (a map
// with "type": "object" and shared subschemas, also under anyOf / items), and
// a value that may or may not satisfy it.
func CorpusSchema(seed int64) (schema map[string]any, value any) {
	r := rand.New(rand.NewSource(seed ^ 0x5a5a))
	pool := []map[string]any{
		{"type": "string"}, {"type": "number"}, {"type": "boolean"}, {"type": "integer", "minimum": float64(1)},
		{"type": "string", "enum": []any{"a", "b"}},
	}
	levels := 2 + int(seed%5)
	for lv := 0; lv < levels; lv++ {
		for w := 0; w < 2+int(seed%3); w++ {
			pick := func() map[string]any {
				if r.Intn(2) == 0 && len(pool) > 3 {
					return pool[len(pool)-1-r.Intn(3)]
				}
				return pool[r.Intn(len(pool))]
			}
			switch r.Intn(3) {
			case 0:
				props := map[string]any{}
				req := []any{}
				for i := 0; i < 1+r.Intn(3); i++ {
					k := fmt.Sprintf("p%d", i)
					props[k] = pick()
					if r.Intn(2) == 0 {
						req = append(req, k)
					}
				}
				pool = append(pool, map[string]any{"type": "object", "properties": props, "required": req})
			case 1:
				pool = append(pool, map[string]any{"type": "array", "items": pick()})
			case 2:
				pool = append(pool, map[string]any{"anyOf": []any{pick(), pick()}})
			}
		}
	}
	root := map[string]any{"type": "object", "properties": map[string]any{
		"a": pool[len(pool)-1], "b": pool[len(pool)-1], "c": pool[len(pool)-2],
	}}
	// a value: the shared generated DAG under the keys
	v := Corpus(seed).(map[string]any)
	return root, map[string]any{"a": v["r0"], "b": v["r0"], "c": r.Intn(3)}
}

// CorpusDigest is the line text of one result: the SHA-256 prefix of its JSON
// form (or "unmarshalable" plus the error) and the error of the call.
func CorpusDigest(result any, err error) string {
	return corpusDigest(result, err, false)
}

// CorpusDigestEscapedUTF8 is CorpusDigest for a result whose JSON text may
// carry a string with invalid UTF-8: encoding/json writes the escape \ufffd for
// it up to Go 1.26 and the character U+FFFD from Go 1.27 on, two texts of one
// JSON value, so the digest is taken over the text with the character written
// as the escape. Use it only where no result holds a valid U+FFFD (the golden
// of the package was made on Go 1.26, where the two would differ).
func CorpusDigestEscapedUTF8(result any, err error) string {
	return corpusDigest(result, err, true)
}

func corpusDigest(result any, err error, escapeFFFD bool) string {
	text := "nil"
	if result != nil {
		b, merr := marshal(result)
		if merr != nil {
			text = "unmarshalable:" + merr.Error()
		} else {
			if escapeFFFD {
				b = bytes.ReplaceAll(b, []byte("\uFFFD"), []byte(`\ufffd`))
			}
			sum := sha256.Sum256(b)
			text = hex.EncodeToString(sum[:8]) + fmt.Sprintf("/%d", len(b))
		}
	}
	if err != nil {
		text += " err=" + err.Error()
	}
	return text
}

// CorpusGolden compares lines with testdata/<name> of the calling package.
// With R115_GOLDEN_OUT set to a directory it writes the file there instead (how
// the golden files are made, in an export of 8c5fdb72b).
func CorpusGolden(t testing.TB, name string, lines []string) {
	t.Helper()
	text := strings.Join(lines, "\n") + "\n"
	if dir := os.Getenv("R115_GOLDEN_OUT"); dir != "" {
		if err := os.WriteFile(dir+"/"+name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("golden file: %v", err)
	}
	wl := strings.Split(strings.TrimRight(string(want), "\n"), "\n")
	if len(wl) != len(lines) {
		t.Fatalf("%s: %d lines, golden has %d", name, len(lines), len(wl))
	}
	bad := 0
	for i := range lines {
		if lines[i] != wl[i] {
			if bad++; bad <= 5 {
				t.Errorf("%s line %d differs from 8c5fdb72b:\n got  %s\n want %s", name, i, lines[i], wl[i])
			}
		}
	}
	if bad > 5 {
		t.Errorf("%s: %d lines differ in all", name, bad)
	}
}

// SharedObject is an object of c maps {"type": "string", "n": i} (3c+1 values),
// the unit of the modest-sharing cases: one object referenced from many
// places.
func SharedObject(c int) map[string]any {
	obj := make(map[string]any, c)
	for i := 0; i < c; i++ {
		obj[fmt.Sprintf("k%04d", i)] = map[string]any{"type": "string", "n": i}
	}
	return obj
}

// Places is a list of n references to obj.
func Places(obj any, n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = obj
	}
	return out
}

// PlainTree is a list of n maps of ten string members each (11 values per
// map, no shared container); n = 1,000,000 is the 11M-value tree.
func PlainTree(n int) []any {
	out := make([]any, n)
	for i := range out {
		m := make(map[string]any, 10)
		for j := 0; j < 10; j++ {
			m[fmt.Sprintf("k%d", j)] = "v"
		}
		out[i] = m
	}
	return out
}

// PlainTreeText is the canonical JSON text of PlainTree(n) (sorted keys).
func PlainTreeText(n int) string {
	var sb strings.Builder
	sb.WriteByte('[')
	for i := 0; i < n; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"k0":"v","k1":"v","k2":"v","k3":"v","k4":"v","k5":"v","k6":"v","k7":"v","k8":"v","k9":"v"}`)
	}
	sb.WriteByte(']')
	return sb.String()
}
