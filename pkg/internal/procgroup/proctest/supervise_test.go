//go:build unix

package proctest

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"testing"
	"time"
)

// fakeChild records the order of kill and reap. It fails the test when the
// group is signalled after (or while) the child is reaped, or reaped twice.
type fakeChild struct {
	t       *testing.T
	mu      sync.Mutex
	exitAt  int // exited() turns true at this call (0: never)
	calls   int
	reaped  bool
	events  []string
	reapErr error
}

func (f *fakeChild) child() unreapedChild {
	return unreapedChild{
		exited: func() bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.calls++
			return f.exitAt > 0 && f.calls >= f.exitAt
		},
		killGroup: func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.reaped {
				f.t.Errorf("killGroup after the reap: a reaped group id may name another group")
			}
			f.events = append(f.events, "kill")
		},
		reap: func() error {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.reaped {
				f.t.Errorf("reaped twice")
			}
			f.reaped = true
			f.events = append(f.events, "reap")
			return f.reapErr
		},
	}
}

func ready() <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- time.Time{}
	return c
}

func closed() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// alwaysReady is a poll channel that never runs dry.
func alwaysReady() <-chan time.Time {
	c := make(chan time.Time)
	close(c)
	return c
}

// The interleavings of the failure net of EnterPTY: whatever fires first, the
// group is signalled only before the one reap, and only when the net fired
// before the exit was seen.
func TestSuperviseUnreapedInterleavings(t *testing.T) {
	never := make(chan time.Time)
	for _, tc := range []struct {
		name       string
		exitAt     int
		poll       <-chan time.Time
		copied     <-chan struct{}
		net        <-chan time.Time
		wantEvents []string
		wantTO     bool
	}{
		{"exit seen at once, no net", 1, never, closed(), never, []string{"reap"}, false},
		{"exit after polls", 4, alwaysReady(), closed(), never, []string{"reap"}, false},
		{"net while running", 0, never, nil, ready(), []string{"kill", "reap"}, true},
		{"copy ends first, then exit", 3, alwaysReady(), closed(), never, []string{"reap"}, false},
		{"exit, survivor holds the slave (grace runs out)", 2, alwaysReady(), make(chan struct{}), never, []string{"reap"}, false},
		{"net and exit ready together, exit seen first", 1, alwaysReady(), closed(), ready(), []string{"reap"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeChild{t: t, exitAt: tc.exitAt, reapErr: errors.New("exit status 3")}
			to, err := superviseUnreaped(f.child(), tc.poll, tc.copied, tc.net, 20*time.Millisecond)
			if to != tc.wantTO || err == nil || err.Error() != "exit status 3" {
				t.Fatalf("timedOut %v err %v, want %v and the reap error", to, err, tc.wantTO)
			}
			if len(f.events) != len(tc.wantEvents) {
				t.Fatalf("events %v, want %v", f.events, tc.wantEvents)
			}
			for i := range f.events {
				if f.events[i] != tc.wantEvents[i] {
					t.Fatalf("events %v, want %v", f.events, tc.wantEvents)
				}
			}
		})
	}
}

// Generated: the exit and the net race in every order the select can pick
// (both ready on the same iteration, the exit seen on iteration n). In each
// run the kill, if any, precedes the one reap.
func TestSuperviseUnreapedRaceNetAgainstExit(t *testing.T) {
	for n := 1; n <= 5; n++ {
		for i := 0; i < 200; i++ {
			f := &fakeChild{t: t, exitAt: n}
			to, _ := superviseUnreaped(f.child(), alwaysReady(), closed(), ready(), time.Millisecond)
			last := f.events[len(f.events)-1]
			if last != "reap" || (to && f.events[0] != "kill") || (!to && len(f.events) != 1) {
				t.Fatalf("exitAt %d: events %v timedOut %v", n, f.events, to)
			}
		}
	}
}

// exitedUnreaped sees a direct child of the test that has exited but was not
// waited for (a zombie) and does not take a running child for one. The child
// is a perl wait that ends when the test creates a file; nothing is signalled.
func TestExitedUnreapedSeesTheZombie(t *testing.T) {
	dir := t.TempDir()
	run := exec.Command("perl", "-e", waiterPerl, dir+"/go")
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	if exitedUnreaped(run.Process.Pid) {
		t.Fatal("a running child is taken for an exited one")
	}
	if err := os.WriteFile(dir+"/go", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !exitedUnreaped(run.Process.Pid) {
		if time.Now().After(deadline) {
			t.Fatal("the exited child was never seen as a zombie")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = run.Wait()
}
