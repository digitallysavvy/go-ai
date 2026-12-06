package deepgram

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// blockedInRunDone reports whether some goroutine is parked on a mutex inside
// runDone (found from the stacks: no clock, the caller yields while it looks).
func blockedInRunDone() bool {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	for _, gr := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(gr, "(*deepgramSpeechStream).runDone") && strings.Contains(gr, "sync.Mutex.Lock") {
			return true
		}
	}
	return false
}

// Round 120 confC: runDone records the fault BEFORE it cancels the stream
// context. The recording needs s.mu; with the test holding s.mu, a runDone that
// is parked on it has not cancelled yet (killed by the mutation "s.cancel()
// before s.failFault(f)", where the context is already cancelled when runDone
// reaches the mutex).
func TestR120confCRunDoneRecordsBeforeCancel(t *testing.T) {
	{
		ctx, cancel := context.WithCancel(context.Background())
		s := &deepgramSpeechStream{ctx: ctx, cancel: cancel, changed: make(chan struct{}), done: make(chan struct{})}
		s.textExhausted.Store(true)
		s.mu.Lock()
		fin := make(chan struct{})
		go func() { defer close(fin); s.runDone(&guard.Fault{What: "run", Kind: guard.Panic, Text: "boom"}) }()
		for !blockedInRunDone() {
			runtime.Gosched()
		}
		if ctx.Err() != nil {
			t.Fatal("the stream context was cancelled before the fault was recorded")
		}
		s.mu.Unlock()
		<-fin
		if s.err == nil || !strings.Contains(s.err.Error(), "boom") {
			t.Fatalf("err = %v", s.err)
		}
		if ctx.Err() == nil {
			t.Fatal("context not cancelled after runDone")
		}
	}
}
