package adversarial

import (
	"encoding/json"
	"fmt"
	"math/rand"
)

// chooser supplies the choices of the builder: a seeded generator or fuzz bytes.
type chooser interface {
	// intn returns a value in [0, n). A byte chooser that ran out returns 0,
	// which always selects a leaf, so a short input ends the value.
	intn(n int) int
}

type rngChooser struct{ r *rand.Rand }

func (c rngChooser) intn(n int) int { return c.r.Intn(n) }

type byteChooser struct {
	b []byte
	i int
}

func (c *byteChooser) intn(n int) int {
	if c.i >= len(c.b) {
		return 0
	}
	v := int(c.b[c.i]) % n
	c.i++
	return v
}

const (
	maxDepth  = 6
	maxBudget = 120
)

// builder builds one random value. Containers under construction are kept on
// path so a back edge can point at an ancestor; finished containers are kept
// in made so a node can be shared (reached twice) without being cyclic.
type builder struct {
	c      chooser
	budget int
	path   []any
	made   []any
}

func (b *builder) scalar() any {
	switch b.c.intn(9) {
	case 0:
		return nil
	case 1:
		return b.c.intn(1000)
	case 2:
		return fmt.Sprintf("s%d", b.c.intn(100))
	case 3:
		return float64(b.c.intn(100)) / 4
	case 4:
		return b.c.intn(2) == 0
	case 5:
		return json.Number(fmt.Sprint(b.c.intn(500)))
	case 6:
		return NamedString("n")
	case 7:
		return []byte("b")
	default:
		return "leaf"
	}
}

func (b *builder) keys() []string {
	n := b.c.intn(4)
	ks := make([]string, n)
	for i := range ks {
		ks[i] = fmt.Sprintf("k%d", i) // fixed names in a fixed order: no map-order dependence
	}
	return ks
}

// ancestor returns a container under construction, or nil.
func (b *builder) ancestor() any {
	if len(b.path) == 0 {
		return nil
	}
	return b.path[b.c.intn(len(b.path))]
}

func (b *builder) value(depth int) any {
	b.budget--
	if b.budget <= 0 || depth > maxDepth {
		return b.scalar()
	}
	switch b.c.intn(14) {
	case 0, 1:
		return b.scalar()
	case 2, 3:
		return b.mapValue(depth)
	case 4, 5:
		return b.sliceValue(depth)
	case 6, 7:
		return b.nodeValue(depth)
	case 8:
		return b.marshalerValue(depth)
	case 9:
		return b.typedNil()
	case 10:
		if len(b.made) > 0 { // shared, acyclic unless it was cyclic already
			return b.made[b.c.intn(len(b.made))]
		}
		return b.scalar()
	case 11:
		if a := b.ancestor(); a != nil { // back edge: a cycle through the ancestor
			return a
		}
		return b.scalar()
	case 12:
		m := b.mapValue(depth)
		return &m
	default:
		o := &OuterExported{Inner: &Inner{Label: "g"}, N: b.c.intn(5)}
		if b.c.intn(4) == 0 {
			o.Inner = nil
		} else {
			o.Back = b.value(depth + 1)
		}
		return o
	}
}

func (b *builder) mapValue(depth int) map[string]any {
	m := map[string]any{}
	b.path = append(b.path, m)
	for _, k := range b.keys() {
		m[k] = b.value(depth + 1)
	}
	b.path = b.path[:len(b.path)-1]
	b.made = append(b.made, m)
	return m
}

func (b *builder) sliceValue(depth int) []any {
	n := b.c.intn(4)
	s := make([]any, n)
	if n == 0 {
		return s
	}
	b.path = append(b.path, s)
	for i := range s {
		s[i] = b.value(depth + 1)
	}
	b.path = b.path[:len(b.path)-1]
	b.made = append(b.made, s)
	return s
}

func (b *builder) nodeValue(depth int) *Node {
	n := &Node{Name: "g"}
	b.path = append(b.path, n)
	if b.c.intn(2) == 0 {
		if next, ok := b.value(depth + 1).(*Node); ok {
			n.Next = next
		}
	}
	if b.c.intn(2) == 0 {
		n.Kids = b.sliceValue(depth + 1)
	}
	if b.c.intn(2) == 0 {
		n.Meta = b.mapValue(depth + 1)
	}
	b.path = b.path[:len(b.path)-1]
	b.made = append(b.made, n)
	return n
}

func (b *builder) marshalerValue(depth int) any {
	// A back edge from inside the marshaler to an ancestor that holds the
	// marshaler makes encoding/json recurse through MarshalJSON forever (each
	// nested json.Marshal restarts its own cycle counter), which overflows in
	// encoding/json itself. So the held value may only point at its own
	// ancestors: the outer path is hidden, and so are the outer finished
	// values, since a shared value may hold a back edge to an outer ancestor
	// (fuzz input "1(100(78X8XC0022ebB" shared such a map into the marshaler:
	// a cycle through MarshalJSON, CI ci/r110 FuzzStableJSONString). The
	// values finished inside stay shareable outside (their back edges reach
	// only ancestors inside the marshaler, which are finished by then).
	savedPath, savedMade := b.path, b.made
	b.path, b.made = nil, nil
	h := HiddenCycle{V: b.value(depth + 1)}
	b.path, b.made = savedPath, append(savedMade, b.made...)
	if b.c.intn(2) == 0 {
		return &PtrHiddenCycle{V: h.V}
	}
	return h
}

func (b *builder) typedNil() any {
	switch b.c.intn(4) {
	case 0:
		return (*Node)(nil)
	case 1:
		return map[string]any(nil)
	case 2:
		return []any(nil)
	default:
		return (*PtrHiddenCycle)(nil)
	}
}

// Case is one generated value.
type Case struct {
	Name    string
	Value   any
	Verdict Verdict // Oracle(Value), computed when the case was made
}

// Gen is a reproducible value generator: the same seed gives the same
// sequence of shapes. It is not safe for concurrent use.
type Gen struct {
	seed int64
	r    *rand.Rand
	n    int
}

// NewGen returns a generator for seed.
func NewGen(seed int64) *Gen {
	return &Gen{seed: seed, r: rand.New(rand.NewSource(seed))}
}

// Next returns the next value. Values are json.Marshal-able unless Verdict is
// VerdictCycle (a back edge or a shared cyclic node); a cyclic value is
// produced for roughly one case in five.
func (g *Gen) Next() Case {
	g.n++
	b := &builder{c: rngChooser{g.r}, budget: maxBudget}
	v := b.value(0)
	return Case{Name: fmt.Sprintf("gen/seed%d/%d", g.seed, g.n), Value: v, Verdict: Oracle(v)}
}
