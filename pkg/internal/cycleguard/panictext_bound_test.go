package cycleguard

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
	"unsafe"
)

const ptMarkerTail = " characters omitted.]"

// ptSplitMarker splits a bounded text into the kept prefix and the omitted
// count of its marker.
func ptSplitMarker(t *testing.T, got string) (kept string, omitted int) {
	t.Helper()
	i := strings.LastIndex(got, "\n[Output truncated: ")
	if i < 0 || !strings.HasSuffix(got, ptMarkerTail) {
		t.Fatalf("no truncation marker at the end of a %d-byte text", len(got))
	}
	n := strings.TrimSuffix(got[i+len("\n[Output truncated: "):], ptMarkerTail)
	v, err := strconv.Atoi(n)
	if err != nil {
		t.Fatalf("marker count %q: %v", n, err)
	}
	return got[:i], v
}

// P1: the bound, the rune boundary, the marker, the count.
func TestPanicTextBoundAndMarker(t *testing.T) {
	for _, unit := range []string{"x", "é", "日", "\U0001F600", "ab日", "\xff", "a\xc3", "\xe6\x97"} {
		for _, n := range []int{MaxText + 1, MaxText + 7, 10 << 20} {
			s := strings.Repeat(unit, n/len(unit)+1)
			s = s[:n]
			got := PanicText(s)
			if len(got) > MaxText {
				t.Fatalf("unit %q n %d: %d bytes", unit, n, len(got))
			}
			if !utf8.ValidString(got) {
				t.Fatalf("unit %q n %d: not valid UTF-8", unit, n)
			}
			kept, omitted := ptSplitMarker(t, got)
			if utf8.ValidString(s) {
				if kept != s[:len(kept)] {
					t.Fatalf("unit %q n %d: kept is not a prefix", unit, n)
				}
				if utf8.RuneCountInString(kept)+omitted != utf8.RuneCountInString(s) {
					t.Fatalf("unit %q n %d: kept %d + omitted %d != %d characters", unit, n,
						utf8.RuneCountInString(kept), omitted, utf8.RuneCountInString(s))
				}
			}
			if len(got) < MaxText-markerReserve-8 {
				t.Fatalf("unit %q n %d: cut far below the bound: %d", unit, n, len(got))
			}
		}
	}
}

// P1/P3: a text at or under the bound is returned byte for byte, even when it is
// not UTF-8; one byte over is cut.
func TestPanicTextUnderBoundIsIdentical(t *testing.T) {
	for _, s := range []string{"", "x", "\xff\xfe", strings.Repeat("\xff", MaxText), strings.Repeat("a", MaxText)} {
		if got := PanicText(s); got != s {
			t.Errorf("%d-byte text changed", len(s))
		}
	}
	if got := PanicText(strings.Repeat("a", MaxText+1)); len(got) > MaxText || !strings.HasSuffix(got, ptMarkerTail) {
		t.Errorf("MaxText+1 bytes: len %d", len(got))
	}
	if got := BoundText(strings.Repeat("a", MaxText)); len(got) != MaxText {
		t.Errorf("BoundText at the bound: %d", len(got))
	}
}

type ptBigStringer struct{ n int }

func (v ptBigStringer) String() string { return strings.Repeat("sé", v.n) }

type ptBigErr struct{ n int }

func (v *ptBigErr) Error() string { return strings.Repeat("e", v.n) }

type ptBigFmt struct{ n int }

func (v ptBigFmt) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(strings.Repeat("f", v.n))) }

type ptNamed string

type ptNamedErr string

func (v ptNamedErr) Error() string { return "E:" + string(v) }

type ptByteName byte

func (b ptByteName) String() string { return "B" }

// Every shape gives BoundText(Sprint(v)): the fast paths change nothing visible.
func TestPanicTextEqualsBoundedSprint(t *testing.T) {
	bytesOf := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i * 7)
		}
		return b
	}
	var nilErr *ptBigErr
	vals := []any{
		strings.Repeat("a日", 100000), ptNamed(strings.Repeat("n", 200000)), ptNamed("short"),
		bytesOf(0), bytesOf(1), bytesOf(16383), bytesOf(16384), bytesOf(MaxText), bytesOf(100001), bytesOf(1 << 20),
		[]ptByteName{1, 2}, ptBigStringer{100000}, ptBigStringer{3}, &ptBigErr{300000}, &ptBigErr{4},
		ptBigFmt{200000}, ptNamedErr(strings.Repeat("q", 100000)), nilErr, errors.New(strings.Repeat("z", 70000)),
		[]string{strings.Repeat("l", 40000), strings.Repeat("m", 40000)}, map[string]string{"k": strings.Repeat("v", 90000)},
		fmt.Errorf("w: %w", errors.New(strings.Repeat("y", 90000))), nil, 12, [3]byte{1, 2, 3},
	}
	for i, v := range vals {
		want := BoundText(Sprint(v))
		if got := PanicText(v); got != want {
			t.Errorf("value %d (%T): len %d, want len %d", i, v, len(got), len(want))
		}
		if len(want) > MaxText {
			t.Errorf("value %d: BoundText len %d", i, len(want))
		}
	}
}

func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// P2: a huge string / []byte / named string value costs a small multiple of the
// bound, not of the input.
func TestPanicTextHugeValuesAreNotCopied(t *testing.T) {
	big := strings.Repeat("x", 64<<20)
	bb := make([]byte, 64<<20)
	for i := range bb {
		bb[i] = byte(i)
	}
	named := ptNamed(big)
	limit := uint64(16 * MaxText)
	for name, v := range map[string]any{"string": big, "[]byte": bb, "named": named} {
		var got string
		n := allocated(func() { got = PanicText(v) })
		if n > limit {
			t.Errorf("%s: %d bytes allocated for a 64 MiB value (limit %d)", name, n, limit)
		}
		if len(got) > MaxText {
			t.Errorf("%s: %d bytes", name, len(got))
		}
		if unsafe.StringData(got) == unsafe.StringData(big) {
			t.Errorf("%s: shares the caller's text", name)
		}
	}
}

type ptPinErr struct{ buf *[64 << 20]byte }

func (e ptPinErr) Error() string { return unsafe.String(&e.buf[0], len(e.buf)) }

// P2: a value whose Error returns a huge string is built by the caller's code;
// the result keeps no reference to it.
func TestPanicTextDoesNotPinTheCallersText(t *testing.T) {
	freed := make(chan struct{})
	func() {
		buf := new([64 << 20]byte)
		for i := range buf {
			buf[i] = 'p'
		}
		runtime.SetFinalizer(buf, func(*[64 << 20]byte) { close(freed) })
		got = PanicText(ptPinErr{buf})
	}()
	if len(got) > MaxText {
		t.Fatalf("%d bytes", len(got))
	}
	for i := 0; i < 20; i++ {
		runtime.GC()
		select {
		case <-freed:
			runtime.KeepAlive(got)
			return
		default:
			runtime.Gosched()
		}
	}
	t.Fatal("the 64 MiB text is still reachable after PanicText returned a result that is alive")
}

var got string

// A method that panics or calls Goexit still gives Sprint's text / the constant,
// and the text of a panic inside the method is bounded too.
func TestPanicTextFaultingMethodsStayBounded(t *testing.T) {
	if g := PanicText(ptPanicErr{strings.Repeat("P", 1<<20)}); len(g) > MaxText || g == "" {
		t.Errorf("panicking Error: %d bytes", len(g))
	}
	if g := PanicText(r119ptFault{1}); g != "[panic value could not be printed]" && !strings.Contains(g, "PANIC") {
		t.Errorf("Goexit: %q", g)
	}
}

type ptPanicErr struct{ msg string }

func (e ptPanicErr) Error() string { panic(e.msg) }

// The []byte path decides from the exact length of the text: around every
// threshold (the old len/4 one, the bound, the kept prefix) and for every digit
// width the text is the plain fmt text when it fits, else bounded with a marker
// whose count is exact and never 0.
func TestPanicTextBytesAroundEveryThreshold(t *testing.T) {
	keep := MaxText - markerReserve
	lens := map[int]bool{0: true, 1: true, 2: true}
	for _, v := range []byte{0, 9, 10, 99, 100, 200, 255} {
		w := len(strconv.Itoa(int(v))) + 1 // bytes per element with its separator
		for _, edge := range []int{MaxText, keep, MaxText - 1, MaxText + 1} {
			n := (edge - 1) / w
			for d := -2; d <= 2; d++ {
				lens[n+d] = true
			}
		}
		for _, n := range []int{MaxText / 4, 16383, 16385} {
			lens[n] = true
			lens[n-1] = true
			lens[n+1] = true
		}
		for n := range lens {
			if n < 0 {
				continue
			}
			b := make([]byte, n)
			for i := range b {
				b[i] = v
			}
			full := fmt.Sprint(b) //nolint:staticcheck // the numbers form
			got := PanicText(b)
			if len(full) <= MaxText {
				if got != full {
					t.Fatalf("v=%d n=%d: text of %d bytes changed (got %d bytes)", v, n, len(full), len(got))
				}
				continue
			}
			if len(got) > MaxText {
				t.Fatalf("v=%d n=%d: %d bytes", v, n, len(got))
			}
			kept, omitted := ptSplitMarker(t, got)
			if omitted == 0 || omitted != len(full)-len(kept) || !strings.HasPrefix(full, kept) {
				t.Fatalf("v=%d n=%d: omitted %d, want %d", v, n, omitted, len(full)-len(kept))
			}
		}
	}
}
