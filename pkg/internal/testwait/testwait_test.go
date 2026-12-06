package testwait

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeTB records Errorf instead of failing, and has a context the test controls.
type fakeTB struct {
	testing.TB
	ctx  context.Context
	mu   sync.Mutex
	errs []string
}

func newFake(ctx context.Context) *fakeTB { return &fakeTB{TB: &testing.T{}, ctx: ctx} }

func (f *fakeTB) Helper()                  {}
func (f *fakeTB) Context() context.Context { return f.ctx }
func (f *fakeTB) Errorf(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs = append(f.errs, format)
}
func (f *fakeTB) failures() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.errs...)
}

func shortBound(t *testing.T) {
	old := bound
	bound = 20 * time.Millisecond
	t.Cleanup(func() { bound = old })
}

func TestRecvValue(t *testing.T) {
	ch := make(chan int, 1)
	ch <- 7
	f := newFake(context.Background())
	if v, ok := Recv(f, ch); v != 7 || !ok || len(f.failures()) != 0 {
		t.Errorf("v=%d ok=%v failures=%v", v, ok, f.failures())
	}
}

func TestRecvClosedChannelIsNotAFailure(t *testing.T) {
	ch := make(chan int)
	close(ch)
	f := newFake(context.Background())
	if v, ok := Recv(f, ch); v != 0 || ok || len(f.failures()) != 0 {
		t.Errorf("v=%d ok=%v failures=%v", v, ok, f.failures())
	}
	ch2 := make(chan int)
	close(ch2)
	if !RecvOK(f, ch2) || len(f.failures()) != 0 {
		t.Errorf("RecvOK of a closed channel: failures=%v", f.failures())
	}
}

func TestRecvFailsAfterTheBound(t *testing.T) {
	shortBound(t)
	f := newFake(context.Background())
	if v, ok := Recv(f, make(chan int)); v != 0 || ok {
		t.Errorf("v=%d ok=%v", v, ok)
	}
	fs := f.failures()
	if len(fs) != 1 || !strings.Contains(fs[0], "testwait:") {
		t.Errorf("failures=%v", fs)
	}
	if RecvOK(f, make(chan int)) || Wait(f, make(chan struct{})) {
		t.Error("RecvOK / Wait returned true for a channel nothing is sent on")
	}
	if n := len(f.failures()); n != 3 {
		t.Errorf("%d failures, want 3", n)
	}
}

func TestRecvEndsQuietlyWhenTheTestEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	f := newFake(ctx)
	done := make(chan bool)
	go func() { _, ok := Recv(f, make(chan int)); done <- ok }()
	cancel() // the test ended
	if ok := <-done; ok {
		t.Error("ok after the test ended")
	}
	if got := f.failures(); len(got) != 0 {
		t.Errorf("a wait that outlives its test reported %v", got)
	}
}

func TestWaitValueAndClose(t *testing.T) {
	f := newFake(context.Background())
	ch := make(chan struct{})
	go close(ch)
	if !Wait(f, ch) || len(f.failures()) != 0 {
		t.Errorf("Wait: failures=%v", f.failures())
	}
}

func TestRealTestingTSatisfiesTheContract(t *testing.T) {
	ch := make(chan string, 1)
	ch <- "x"
	if v, ok := Recv(t, ch); v != "x" || !ok {
		t.Errorf("v=%q ok=%v", v, ok)
	}
}
