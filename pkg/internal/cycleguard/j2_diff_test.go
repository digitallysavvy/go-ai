package cycleguard

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
)

// J2: the loop check agrees with the running encoder. A generated corpus of
// values built from pointers, interfaces, slices, maps, structs, marshalers
// held by value and by pointer, and regions the encoder never reads
// (json:"-", unexported and embedded-unexported fields, names that conflict,
// a marshaler's own value). A loop is planted at a chosen place, so the truth
// is known by construction; on Go 1.26 the encoder confirms it for every value
// (cycle error, or none), on Go 1.27 it confirms it for every value the check
// passes (a fatal error there is a false negative: the test process dies) and
// for every value whose loop passes through a container (a cycle error).

type gPR struct{ X any }

func (*gPR) MarshalJSON() ([]byte, error) { return []byte(`"pr"`), nil }

type gVR struct{ X any }

func (gVR) MarshalJSON() ([]byte, error) { return []byte(`"vr"`), nil }

type gIgn struct {
	Hidden any `json:"-"`
	hid    any //nolint:unused // unexported: the encoder never reads it
	vHidden
	gConf1
	gConf2
	K any `json:"k"`
}

// two embedded structs promoting the same name at the same depth: the encoder
// writes neither.
type gConf1 struct{ Dup any }
type gConf2 struct{ Dup any }

type gN struct {
	A any
	B []any
	C map[string]any
}

type gbox struct {
	p       *any
	visible bool
	anc     []gAnc
}

type gAnc struct {
	b    *gbox
	pure bool // only boxes between the ancestor and this box
}

type gen struct {
	rng   *rand.Rand
	boxes []*gbox
}

func (g *gen) value(depth int, visible bool, anc []gAnc) any {
	if depth <= 0 {
		switch g.rng.Intn(4) {
		case 0:
			return nil
		case 1:
			return g.rng.Intn(100)
		case 2:
			return "s"
		}
		return 1.5
	}
	cont := func() []gAnc { // through a container: no ancestor is a pure chain any more
		out := make([]gAnc, len(anc))
		for i, a := range anc {
			out[i] = gAnc{b: a.b, pure: false}
		}
		return out
	}
	switch g.rng.Intn(11) {
	case 0, 1, 2: // a pointer box
		b := &gbox{p: new(any), visible: visible, anc: append([]gAnc(nil), anc...)}
		g.boxes = append(g.boxes, b)
		*b.p = g.value(depth-1, visible, append(append([]gAnc(nil), anc...), gAnc{b: b, pure: true}))
		return b.p
	case 3:
		n := g.rng.Intn(3)
		s := make([]any, n)
		for i := range s {
			s[i] = g.value(depth-1, visible, cont())
		}
		return s
	case 4:
		m := map[string]any{}
		for i := g.rng.Intn(3); i >= 0; i-- {
			m[fmt.Sprint("k", i)] = g.value(depth-1, visible, cont())
		}
		return m
	case 5: // marshaler with a pointer receiver, held by value: the encoder descends
		return gPR{X: g.value(depth-1, visible, cont())}
	case 6: // the same behind a pointer: the encoder calls the method
		return &gPR{X: g.value(depth-1, false, nil)}
	case 7: // marshaler with a value receiver: the encoder calls the method
		return gVR{X: g.value(depth-1, false, nil)}
	case 8: // regions the encoder never reads, and one it does
		return gIgn{
			Hidden:  g.value(depth-1, false, nil),
			hid:     g.value(depth-1, false, nil),
			vHidden: g.value(depth-1, false, nil),
			gConf1:  gConf1{Dup: g.value(depth-1, false, nil)},
			gConf2:  gConf2{Dup: g.value(depth-1, false, nil)},
			K:       g.value(depth-1, visible, cont()),
		}
	case 9:
		return &gN{A: g.value(depth-1, visible, cont()), B: []any{g.value(depth-1, visible, cont())}, C: map[string]any{"c": g.value(depth-1, visible, cont())}}
	}
	return gN{A: g.value(depth-1, visible, cont())}
}

type gtruth struct {
	loop    bool
	pure    bool // the loop is made of pointers and interfaces alone
	selfBox bool // one *any that points at itself: one type in the cycle
}

func (g *gen) plant(root any) gtruth {
	switch g.rng.Intn(5) {
	case 0: // a visible box loops to an ancestor box
		for _, b := range g.shuffled() {
			if b.visible && len(b.anc) > 0 {
				a := b.anc[g.rng.Intn(len(b.anc))]
				*b.p = a.b.p
				return gtruth{loop: true, pure: a.pure}
			}
		}
	case 1: // a visible box points at itself
		for _, b := range g.shuffled() {
			if b.visible {
				*b.p = b.p
				return gtruth{loop: true, pure: true, selfBox: true}
			}
		}
	case 2: // a loop the encoder never sees
		for _, b := range g.shuffled() {
			if !b.visible && len(b.anc) > 0 {
				a := b.anc[g.rng.Intn(len(b.anc))]
				*b.p = a.b.p
				return gtruth{}
			}
		}
	}
	return gtruth{}
}

func (g *gen) shuffled() []*gbox {
	out := append([]*gbox(nil), g.boxes...)
	g.rng.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	return out
}

func TestJ2DifferentialAgainstTheRunningEncoder(t *testing.T) {
	const n = 24000
	loops, pureLoops, clean := 0, 0, 0
	for seed := int64(0); seed < n; seed++ {
		g := &gen{rng: rand.New(rand.NewSource(seed))}
		root := g.value(2+g.rng.Intn(5), true, nil)
		truth := g.plant(root)
		cerr := FindJSONLoop(root)
		if (cerr != nil) != truth.loop {
			t.Fatalf("seed %d: FindJSONLoop = %v, the value has a visible loop: %v (%#v)", seed, cerr, truth.loop, truth)
		}
		if truth.loop {
			loops++
			var u *json.UnsupportedValueError
			if !errors.As(cerr, &u) || !strings.HasPrefix(u.Str, "encountered a cycle via ") {
				t.Fatalf("seed %d: error %v is not the encoder's cycle error", seed, cerr)
			}
		} else {
			clean++
		}
		// The encoder: always on Go 1.26; on Go 1.27 for what the check
		// passes (a fatal error is a false negative) and for loops that pass
		// through a container.
		if !truth.loop || !truth.pure || !jsontag.StdV2 {
			b, eerr := json.Marshal(root)
			switch {
			case !truth.loop && eerr != nil:
				t.Fatalf("seed %d: no loop, the encoder fails: %v", seed, eerr)
			case truth.loop && eerr == nil:
				t.Fatalf("seed %d: loop, the encoder wrote %.80s", seed, b)
			case truth.loop && !strings.Contains(eerr.Error(), "cycle"):
				t.Fatalf("seed %d: loop, the encoder's error is %v", seed, eerr)
			case truth.loop && truth.selfBox && !jsontag.StdV2 && eerr.Error() != "json: unsupported value: "+u2(cerr):
				t.Fatalf("seed %d: text differs: encoder %q, check %q", seed, eerr, cerr)
			}
		}
		if truth.pure {
			pureLoops++
		}
	}
	t.Logf("%d values: %d with a visible loop (%d pointer-only), %d clean", n, loops, pureLoops, clean)
	if loops < 3000 || clean < 3000 || pureLoops < 800 {
		t.Fatalf("corpus too lopsided: %d loops, %d pointer-only, %d clean", loops, pureLoops, clean)
	}
}

func u2(err error) string {
	var u *json.UnsupportedValueError
	if errors.As(err, &u) {
		return u.Str
	}
	return err.Error()
}
