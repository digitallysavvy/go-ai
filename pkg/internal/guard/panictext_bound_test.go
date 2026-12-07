package guard

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
	"unsafe"
)

func TestMaxErrorTextIsTheSharedBound(t *testing.T) {
	if MaxErrorText != 64<<10 {
		t.Fatalf("MaxErrorText = %d", MaxErrorText)
	}
}

// P3/P4: every fault of a guarded call carries a bounded text, Error() is
// bounded, the value stays reachable.
func TestFaultTextOfAHugePanicIsBounded(t *testing.T) {
	big := strings.Repeat("日", 4<<20) // 12 MiB
	bound := MaxErrorText + len("site panicked: ")
	check := func(name string, f *Fault) {
		t.Helper()
		if f == nil || f.Kind != Panic {
			t.Fatalf("%s: fault %v", name, f)
		}
		if len(f.Text) > MaxErrorText || len(f.Error()) > bound {
			t.Errorf("%s: Text %d, Error %d bytes", name, len(f.Text), len(f.Error()))
		}
		if !utf8.ValidString(f.Error()) || !strings.Contains(f.Text, "[Output truncated: ") {
			t.Errorf("%s: invalid or unmarked text", name)
		}
		if s, ok := f.Value.(string); !ok || s != big {
			t.Errorf("%s: the panic value is not reachable", name)
		}
	}
	check("Call", Call("site", func() { panic(big) }))
	check("CallIsolated", CallIsolated(context.Background(), "site", func() { panic(big) }, nil))
	ch := make(chan *Fault, 1)
	Go("site", func() { panic(big) }, func(f *Fault) { ch <- f })
	check("Go", <-ch)
	w := NewWorker("site", func(*Fault) {})
	defer w.Close()
	check("Worker", w.Do(func() { panic(big) }))
	_, f := Inspect(context.Background(), "site", errString(big), func(e error) int { panic(big) })
	check("Inspect", f)
}

type errString string

func (e errString) Error() string { return string(e) }

// A fault under the bound is unchanged.
func TestFaultTextUnderTheBoundIsUnchanged(t *testing.T) {
	f := Call("site", func() { panic("boom\xff") })
	if f.Text != "boom\xff" || f.Error() != "site panicked: boom\xff" {
		t.Errorf("%q / %q", f.Text, f.Error())
	}
}

// A Canceled fault whose cause has a huge text has a bounded Error().
func TestCanceledFaultErrorIsBounded(t *testing.T) {
	f := &Fault{What: "site", Kind: Canceled, Err: errString(strings.Repeat("c", 1<<20))}
	if len(f.Error()) > MaxErrorText+len("site: ") {
		t.Errorf("%d bytes", len(f.Error()))
	}
}

type pinErr struct{ buf *[64 << 20]byte }

func (e pinErr) Error() string { return unsafe.String(&e.buf[0], len(e.buf)) }

var pinResult string

// ErrorText keeps no reference to the caller's text: its 64 MiB buffer is
// collected while the (bounded) result is alive. This does not look at the
// result's content or marker.
func TestErrorTextDoesNotKeepTheCallersBufferAlive(t *testing.T) {
	freed := make(chan struct{})
	func() {
		buf := new([64 << 20]byte)
		for i := range buf {
			buf[i] = 'p'
		}
		runtime.SetFinalizer(buf, func(*[64 << 20]byte) { close(freed) })
		pinResult = ErrorText(context.Background(), "site", pinErr{buf}, "fb")
	}()
	for i := 0; i < 20; i++ {
		runtime.GC()
		select {
		case <-freed:
			runtime.KeepAlive(pinResult)
			return
		default:
			runtime.Gosched()
		}
	}
	t.Fatal("the 64 MiB text of the error is still reachable after ErrorText returned")
}
