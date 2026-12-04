package ai

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// r116goSnap identifies the goroutines that exist at the start of a test.
// A whole-process goroutine COUNT is not a sound leak assertion (other tests'
// goroutines, the runtime's and the harness's come and go); the check is by
// identity instead: a goroutine that this test started (created by the test
// goroutine or by a goroutine started after the snapshot) and that is still
// inside this module's code once the test has ended is a leak.
type r116goSnap struct {
	old  map[int]bool
	self int
}

const r116goModule = "github.com/digitallysavvy/go-ai/pkg/"

func r116goSnapshot() r116goSnap {
	s := r116goSnap{old: map[int]bool{}}
	for _, g := range r116goStacks() {
		s.old[g.id] = true
	}
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	s.self = r116goParseID(string(buf))
	return s
}

type r116goStack struct {
	id      int
	creator int // 0: none
	text    string
}

func r116goParseID(first string) int {
	first = strings.TrimPrefix(first, "goroutine ")
	if i := strings.IndexByte(first, ' '); i > 0 {
		n, _ := strconv.Atoi(first[:i])
		return n
	}
	return 0
}

func r116goStacks() []r116goStack {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	var out []r116goStack
	for _, blk := range bytes.Split(buf, []byte("\n\n")) {
		text := string(blk)
		if !strings.HasPrefix(text, "goroutine ") {
			continue
		}
		g := r116goStack{id: r116goParseID(text), text: text}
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

// started returns the stacks of the goroutines this test started that are
// still alive and inside the module's code.
func (s r116goSnap) started() []string {
	var out []string
	for _, g := range r116goStacks() {
		if s.old[g.id] || g.creator == 0 {
			continue
		}
		if g.creator != s.self && s.old[g.creator] {
			continue // started by something that was already running: not this test's
		}
		if !strings.Contains(g.text, r116goModule) {
			continue
		}
		out = append(out, g.text)
	}
	return out
}

func r116s2Settled(t *testing.T, base r116goSnap) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	left := base.started()
	for len(left) > 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		left = base.started()
	}
	if len(left) > 0 {
		t.Fatalf("%d goroutine(s) started by this test are still running:\n%s", len(left), strings.Join(left, "\n\n"))
	}
}
