package callerclient

import (
	"net/http"
	"sync"
	"testing"
)

// fakeT records a Fatalf without stopping the goroutine (the real one calls
// runtime.Goexit, so the test body runs it on its own goroutine).
type fakeT struct {
	testing.TB
	mu       sync.Mutex
	cleanups []func()
	failed   string
}

func (f *fakeT) Helper() {}
func (f *fakeT) Cleanup(fn func()) {
	f.mu.Lock()
	f.cleanups = append(f.cleanups, fn)
	f.mu.Unlock()
}
func (f *fakeT) Fatalf(format string, args ...interface{}) {
	f.mu.Lock()
	f.failed = format
	f.mu.Unlock()
	panic(f) // stop newKit the way Fatalf does
}
func (f *fakeT) runCleanups() {
	for i := len(f.cleanups) - 1; i >= 0; i-- {
		f.cleanups[i]()
	}
}

// A second Kit while one is alive fails loudly (it would race on the process
// defaults), leaves the first kit's refusing defaults in place, and the defaults
// are restored when the first kit ends.
func TestSecondKitFailsLoudlyAndDefaultsAreRestored(t *testing.T) {
	orig := http.DefaultTransport
	first := &fakeT{TB: t}
	k1 := newKit(first)
	if k1 == nil {
		t.Fatal("no kit")
	}
	if _, refusing := http.DefaultTransport.(refuser); !refusing {
		t.Fatal("the first kit did not install the refusing default")
	}
	second := &fakeT{TB: t}
	func() {
		defer func() {
			if r := recover(); r != second {
				panic(r)
			}
		}()
		newKit(second)
		t.Fatal("a second Kit was created")
	}()
	if second.failed == "" {
		t.Fatal("the second Kit did not fail its test")
	}
	if rf, _ := http.DefaultTransport.(refuser); rf.k != k1 {
		t.Fatal("the failed second kit disturbed the first kit's defaults")
	}
	first.runCleanups()
	if http.DefaultTransport != orig {
		t.Fatal("the default transport was not restored")
	}
	// a kit can be made again after the first ended
	third := &fakeT{TB: t}
	newKit(third)
	third.runCleanups()
	if http.DefaultTransport != orig {
		t.Fatal("the default transport was not restored after the third kit")
	}
}

// Kits made one after another (the flow tests, serially) work, and the real
// *testing.T path restores the defaults through t.Cleanup after a skip.
func TestKitsInSequence(t *testing.T) {
	orig := http.DefaultTransport
	for i := 0; i < 3; i++ {
		t.Run("kit", func(t *testing.T) {
			newKit(t)
			if http.DefaultTransport == orig {
				t.Fatal("not installed")
			}
		})
		if http.DefaultTransport != orig {
			t.Fatalf("round %d: defaults not restored", i)
		}
	}
}
