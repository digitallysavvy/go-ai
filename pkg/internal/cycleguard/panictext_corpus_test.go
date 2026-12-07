// Corpus of panic values (from the verifier of the panic text bound): PanicText equals
// the old text whenever that fits, and is bounded and correct otherwise.
package cycleguard_test

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
)

const corpMaxT = 64 << 10

type corpErr struct{ s string }

func (e corpErr) Error() string { return e.s }

type corpStr struct{ s string }

func (e corpStr) String() string { return e.s }

type corpFmt struct{ s string }

func (e corpFmt) Format(f fmt.State, c rune) { _, _ = fmt.Fprint(f, e.s) }

type corpNamed string
type vStrPanic struct{}

func (vStrPanic) String() string { panic("x") }

type vErrGoexit struct{}

func (vErrGoexit) Error() string { runtime.Goexit(); return "" }

type corpNilRecv struct{ s string }

func (v *corpNilRecv) Error() string { return v.s }

type corpNest struct {
	A []int
	B map[string]string
	C *corpNest
}

func corpCorpus() map[string]interface{} {
	c := map[string]interface{}{}
	for _, v := range panicvals.All() {
		c["pv-"+v.Name] = v.V
	}
	sizes := []int{0, 1, corpMaxT - 1, corpMaxT, corpMaxT + 1, corpMaxT - 64, corpMaxT - 63, corpMaxT + 64, 10 << 20}
	for _, n := range sizes {
		c[fmt.Sprintf("str-%d", n)] = strings.Repeat("a", n)
		c[fmt.Sprintf("err-%d", n)] = corpErr{strings.Repeat("e", n)}
		c[fmt.Sprintf("strg-%d", n)] = corpStr{strings.Repeat("s", n)}
		c[fmt.Sprintf("fmt-%d", n)] = corpFmt{strings.Repeat("f", n)}
		c[fmt.Sprintf("named-%d", n)] = corpNamed(strings.Repeat("n", n))
	}
	for _, r := range []string{"é", "世", "😀", "\xff", "\xe4\xb8", "a\xf0\x9f"} {
		for _, off := range []int{0, 1, 2, 3, 4} {
			for _, n := range []int{corpMaxT - 64 - 8, corpMaxT - 64, corpMaxT - 4, corpMaxT - 1, corpMaxT, corpMaxT + 3, corpMaxT + 100} {
				s := strings.Repeat("a", off) + strings.Repeat(r, n/len(r)+1)
				if len(s) > n {
					s = s[:n]
				}
				c[fmt.Sprintf("rune-%q-%d-%d", r, off, n)] = s
			}
		}
	}
	// invalid utf8 big
	c["bad-big"] = strings.Repeat("\xff\xfe", corpMaxT)
	c["nil"] = nil
	c["panicnil"] = corpPanicNil()
	c["vErrGoexit"] = vErrGoexit{}
	c["vStrPanic"] = vStrPanic{}
	var nr *corpNilRecv
	c["nilrecv"] = nr
	c["err-nil-iface-ptr"] = (*corpErr)(nil)
	for _, n := range []int{0, 1, 5, 16383, 16384, 16385, 20000, 40000, 65535, 65536, 65537, 100000} {
		for _, fill := range []byte{0, 7, 42, 200} {
			b := make([]byte, n)
			for i := range b {
				b[i] = fill
			}
			c[fmt.Sprintf("bytes-%d-%d", n, fill)] = b
		}
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i * 7)
		}
		c[fmt.Sprintf("bytesmix-%d", n)] = b
	}
	c["nested"] = corpNest{A: []int{1, 2}, B: map[string]string{"k": "v"}, C: &corpNest{A: []int{3}}}
	c["bigslice"] = make([]string, 20000)
	c["int"] = 42
	se := &corpSelfErr{}
	se.Self = se
	c["selferr-ptr"] = se
	m := map[string]interface{}{}
	m["m"] = m
	c["selferr-map"] = corpMapErr{M: m}
	c["selfstringer"] = &corpSelfStr{Self: nil, S: "x"}
	ss := &corpSelfStr{S: "y"}
	ss.Self = ss
	c["selfstringer2"] = ss
	c["err-wrapped"] = fmt.Errorf("w: %w", corpErr{"in"})
	return c
}

func corpPanicNil() (r interface{}) {
	defer func() { r = recover() }()
	panic(nil)
}

func corpRefText(v interface{}) string {
	var text string
	ok := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		text = cycleguard.Sprint(v)
		ok = true
	}()
	<-done
	if !ok {
		return "[panic value could not be printed]"
	}
	return text
}

func TestPanicTextCorpusProperties(t *testing.T) {
	c := corpCorpus()
	var keys []string
	for k := range c {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := c[k]
		ref := corpRefText(v)
		got := cycleguard.PanicText(v)
		if len(ref) <= corpMaxT {
			if got != ref {
				t.Errorf("%s: under bound (ref len %d) differs: got len %d: %.80q vs %.80q", k, len(ref), len(got), got, ref)
			}
			continue
		}
		if len(got) > corpMaxT {
			t.Errorf("%s: len %d > bound", k, len(got))
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: invalid utf8", k)
		}
		i := strings.LastIndex(got, "\n[Output truncated: ")
		if i < 0 || !strings.HasSuffix(got, " characters omitted.]") {
			t.Errorf("%s: no marker: %.60q", k, got[max(0, len(got)-80):])
			continue
		}
		p := got[:i]
		var n int
		if _, err := fmt.Sscanf(got[i:], "\n[Output truncated: %d characters omitted.]", &n); err != nil {
			t.Errorf("%s: parse %v", k, err)
			continue
		}
		norm := string([]rune(ref))
		if !strings.HasPrefix(norm, p) {
			t.Errorf("%s: prefix not a prefix of ref", k)
			continue
		}
		if want := utf8.RuneCountInString(ref) - utf8.RuneCountInString(p); want != n {
			t.Errorf("%s: N=%d want %d", k, n, want)
		}
		rest := norm[len(p):]
		_, w := utf8.DecodeRuneInString(rest)
		if len(p)+w <= corpMaxT-64 {
			t.Errorf("%s: cut earlier than needed: len(p)=%d next w=%d", k, len(p), w)
		}
	}
}

type corpSelfErr struct{ Self *corpSelfErr }

func (e *corpSelfErr) Error() string { return "selferr" }

type corpMapErr struct{ M map[string]interface{} }

func (e corpMapErr) Error() string { return "maperr" }

type corpSelfStr struct {
	Self *corpSelfStr
	S    string
}

func (e *corpSelfStr) String() string { return "selfstr" + e.S }
