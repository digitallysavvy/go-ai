package cycleguard

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// r114revcoreProbe records that fmt handed it to Format (a verb other than %T
// prints through Formatter; %T never does).
type r114revcoreProbe struct{ seen *bool }

func (p r114revcoreProbe) Format(f fmt.State, verb rune) { *p.seen = true; _, _ = f.Write([]byte("P")) }

type r114revcoreP0 struct{ r114revcoreProbe }
type r114revcoreP1 struct{ r114revcoreProbe }
type r114revcoreP2 struct{ r114revcoreProbe }
type r114revcoreP3 struct{ r114revcoreProbe }

type r114revcoreProbeInt struct {
	seen *bool
	n    int
}

func (p r114revcoreProbeInt) Format(f fmt.State, verb rune) {
	*p.seen = true
	_, _ = f.Write([]byte("I"))
}

// Kind int through an embedded-less trick: fmt's intFromArg accepts any int
// kind, so a named int is a legal width operand.
type r114revcoreWidth int

func (w r114revcoreWidth) Format(f fmt.State, verb rune) { _, _ = f.Write([]byte("W")) }

func r114revcoreFormat(r *rand.Rand, valid bool) string {
	var b strings.Builder
	for n := r.Intn(5); n >= 0; n-- {
		if r.Intn(4) == 0 {
			b.WriteString([]string{"a", " ", "!", "é", "[", "]"}[r.Intn(6)])
			continue
		}
		b.WriteByte('%')
		for _, f := range "+-# 0" {
			if r.Intn(6) == 0 {
				b.WriteRune(f)
			}
		}
		idx := func() {
			if r.Intn(4) == 0 {
				if valid {
					b.WriteString([]string{"[1]", "[2]", "[3]"}[r.Intn(3)])
					return
				}
				b.WriteString([]string{"[1]", "[2]", "[3]", "[0]", "[99]", "[-1]", "[x]", "[", "[]", "[1", "[02]"}[r.Intn(11)])
			}
		}
		idx()
		switch r.Intn(5) {
		case 0:
			b.WriteByte('*')
		case 1:
			b.WriteString([]string{"5", "12", "0", "007"}[r.Intn(4)])
		}
		if r.Intn(3) == 0 {
			b.WriteByte('.')
			idx()
			switch r.Intn(4) {
			case 0:
				b.WriteByte('*')
			case 1:
				b.WriteString([]string{"2", "10"}[r.Intn(2)])
			}
		}
		idx()
		if valid {
			b.WriteByte("vTdsqxX%"[r.Intn(8)])
		} else if r.Intn(12) != 0 { // else trailing % or flags
			b.WriteByte("vTdsqxX%!zUw"[r.Intn(12)])
		}
	}
	return b.String()
}

// typeOnlyOperands against fmt itself: an operand fmt never passes to Format
// (and does not use as a * width) is printed by %T only.
func TestR114revcoreTypeOnlyOperandsAgainstFmt(t *testing.T) {
	r := rand.New(rand.NewSource(114))
	danger, harmless := 0, 0
	for iter := 0; iter < 300000; iter++ {
		valid := iter%2 == 0
		format := r114revcoreFormat(r, valid)
		n := r.Intn(5)
		seen := make([]bool, n)
		args := make([]interface{}, n)
		for i := range args {
			p := r114revcoreProbe{seen: &seen[i]}
			args[i] = []interface{}{r114revcoreP0{p}, r114revcoreP1{p}, r114revcoreP2{p}, r114revcoreP3{p}}[i]
		}
		func() {
			defer func() {
				if x := recover(); x != nil {
					t.Fatalf("typeOnlyOperands(%q, %d) panicked: %v", format, n, x)
				}
			}()
			got := typeOnlyOperands(format, n)
			out := fmt.Sprintf(format, args...)
			hasStar := strings.Contains(format, "*")
			_ = valid
			for i := 0; i < n; i++ {
				if got[i] && seen[i] {
					danger++
					t.Errorf("format %q n=%d: operand %d is reported %%T-only but fmt formats it", format, n, i)
				}
				if valid && !strings.Contains(format, fmt.Sprintf("[%d]", n+1)) && !strings.Contains(format, fmt.Sprintf("[%d]", n+2)) && !got[i] && !seen[i] && !hasStar && !strings.Contains(out, "%!") && strings.Contains(out, fmt.Sprintf("cycleguard.r114revcoreP%d", i)) {
					harmless++
					t.Errorf("format %q n=%d: operand %d is reported printed in full but fmt only prints its type", format, n, i)
				}
			}
		}()
		if t.Failed() && danger+harmless > 10 {
			return
		}
	}
}

// Formats fmt reads differently from a plain left-to-right scan: a cyclic
// operand that fmt prints in full must be guarded, never skipped as %T-only.
func TestR114revcoreTypeOnlyBadIndexForms(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	for _, c := range []struct {
		format string
		want   string
	}{
		{"%[1]12T% 0q", "[false]"},                // index then width: BADINDEX, 'q' takes the operand
		{"%[1][1]T", "[false]"},                   // the second index is not read: '[' is the verb
		{"%+q%[3]v%-0d%.10[2]T", "[false false]"}, // [3] out of range keeps the operand number
		{"%[1].2T%v", "[false]"},
		{"%T", "[true]"},
		{"%[1]T%[1]v", "[false]"},
	} {
		n := 1
		if strings.Contains(c.want, " ") {
			n = 2
		}
		if got := fmt.Sprint(typeOnlyOperands(c.format, n)); got != c.want {
			t.Errorf("%q: got %s want %s", c.format, got, c.want)
		}
		// no stack overflow: the guarded Sprintf must return
		_ = Sprintf(c.format, cyc, cyc)
	}
}
