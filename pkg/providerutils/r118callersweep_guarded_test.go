package providerutils

import (
	"runtime"
	"strings"
	"sync"
	"testing"
)

type r118csStringerPanics struct{}

func (r118csStringerPanics) String() string { return panic0("String") }
func (r118csStringerPanics) Error() string  { return panic0("Error") }
func panic0(s string) string                { panic("inner " + s) }

func TestR118callersweepRunGuardedFaults(t *testing.T) {
	values := []interface{}{"text", nil, r118csStringerPanics{}, 42, error(nil)}
	for i, v := range values {
		var got []error
		RunGuarded("hook", func() { panic(v) }, func(err error) { got = append(got, err) })
		if len(got) != 1 || !strings.Contains(got[0].Error(), "hook panicked") {
			t.Errorf("panic value %d: reports %v", i, got)
		}
	}
	// Goexit: runs on its own goroutine; the report arrives from the deferred exit
	var got []error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		RunGuarded("hook", func() { runtime.Goexit() }, func(err error) { got = append(got, err) })
		t.Error("code after a Goexit ran")
	}()
	wg.Wait()
	if len(got) != 1 || !strings.Contains(got[0].Error(), "runtime.Goexit") {
		t.Errorf("goexit: reports %v", got)
	}
	// normal return and a nil report
	n := 0
	RunGuarded("hook", func() {}, func(error) { n++ })
	RunGuarded("hook", func() { panic("x") }, nil)
	if n != 0 {
		t.Errorf("a normal return reported")
	}
	// a panicking report is dropped
	RunGuarded("hook", func() { panic("x") }, func(error) { panic("report") })
}
