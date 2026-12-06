// Package gosnap is the identity leak check for tests: a whole-process
// goroutine COUNT is not a sound assertion (other tests', the runtime's and the
// harness's goroutines come and go), so the check is by identity. A goroutine
// that a test started (created by the test goroutine, or by a goroutine started
// after the snapshot) and that is still inside this module's code once the test
// has ended is a leak. It is the shared form of the helper the round-116 core
// branch wrote for pkg/ai (r116goSnapshot).
package gosnap

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Module is the import path prefix that marks a frame as this module's code.
const Module = "github.com/digitallysavvy/go-ai/pkg/"

// SettleFor bounds how long Settled waits for goroutines to end.
const SettleFor = 15 * time.Second

// Snap identifies the goroutines that exist when it was taken.
type Snap struct {
	old  map[int]bool
	self int
}

// Take records the running goroutines and the caller's own id.
func Take() Snap {
	s := Snap{old: map[int]bool{}}
	for _, g := range stacks() {
		s.old[g.id] = true
	}
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	s.self = parseID(string(buf))
	return s
}

type stack struct {
	id      int
	creator int // 0: none
	text    string
}

func parseID(first string) int {
	first = strings.TrimPrefix(first, "goroutine ")
	if i := strings.IndexByte(first, ' '); i > 0 {
		n, _ := strconv.Atoi(first[:i])
		return n
	}
	return 0
}

func stacks() []stack {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	var out []stack
	for _, blk := range bytes.Split(buf, []byte("\n\n")) {
		text := string(blk)
		if !strings.HasPrefix(text, "goroutine ") {
			continue
		}
		g := stack{id: parseID(text), text: text}
		if i := strings.LastIndex(text, "created by "); i >= 0 {
			if j := strings.LastIndex(text[i:], " in goroutine "); j >= 0 {
				rest := text[i+j+len(" in goroutine "):]
				if k := strings.IndexAny(rest, "\n \t"); k >= 0 {
					rest = rest[:k]
				}
				g.creator, _ = strconv.Atoi(rest)
			}
		}
		out = append(out, g)
	}
	return out
}

// Started returns the stacks of the goroutines started since the snapshot that
// are still alive and inside this module's code.
func (s Snap) Started() []string {
	var out []string
	for _, g := range stacks() {
		if s.old[g.id] || g.creator == 0 {
			continue
		}
		if g.creator != s.self && s.old[g.creator] {
			continue // started by something that was already running: not this test's
		}
		if !strings.Contains(g.text, Module) {
			continue
		}
		out = append(out, g.text)
	}
	return out
}

// Settled waits (polling, never a fixed sleep as synchronisation) until no
// goroutine started since the snapshot is left in this module's code, and
// fails the test with the stacks otherwise.
func (s Snap) Settled(t testing.TB) {
	t.Helper()
	if left := s.Wait(SettleFor); len(left) > 0 {
		t.Fatalf("%d goroutine(s) started by this test are still running:\n%s", len(left), strings.Join(left, "\n\n"))
	}
}

// Wait polls up to d and returns the stacks still left (nil: none). Each poll
// that still sees a goroutine runs a collection first: a goroutine bound to the
// cleanup of an object the test dropped (guard.Worker's loop ends through
// runtime.AddCleanup) only ends once the collector ran, and in a process that
// already ran minutes of heavy tests the heap goal is so high that no automatic
// cycle comes within the wait (a CI flake of round 120).
func (s Snap) Wait(d time.Duration) []string {
	deadline := time.Now().Add(d)
	left := s.Started()
	for len(left) > 0 && time.Now().Before(deadline) {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		left = s.Started()
	}
	return left
}
