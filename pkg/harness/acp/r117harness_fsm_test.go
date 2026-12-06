package acp

import (
	"context"
	"errors"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

// Round 117 harness: the ACP cancel / aborted-turn grace machine. Every
// sequence over the events up to length 4 (R117_ACP_N overrides, 5 is the
// exhaustive run; repeats allowed) on a real session over the in-memory bridge: a second prompt
// (which waits behind an unanswered abort), cancel of the first prompt's
// context, the bridge's finish frame, its error frame, the bridge's exit and
// Destroy. The grace is shortened to 40 ms so the same sequences also cross it;
// the reference is a set of invariants that hold whichever of the grace, the
// finish or the exit wins the race:
//
//	I1 every control that was returned ends (Done closes) and every prompt call returns;
//	I2 a turn's caller sees at most one finish part, and no part after Done;
//	I3 after the sequence, a final prompt on a session whose channel is open
//	   starts (a start frame goes out) and one finish frame ends it: no stuck
//	   prompt, no stale finish ending it early or leaving it open;
//	I4 a final prompt on a closed channel fails (it never hangs).
func r117acpN() int {
	if v, err := strconv.Atoi(os.Getenv("R117_ACP_N")); err == nil {
		return v
	}
	if testing.Short() {
		return 3
	}
	return 4
}

func TestR117harnessACPCancelGraceEverySequence(t *testing.T) {
	old := abortedTurnGrace
	abortedTurnGrace = 40 * time.Millisecond
	t.Cleanup(func() { abortedTurnGrace = old })
	events := []string{"next", "cancel", "finish", "error", "exit", "destroy"}
	total := 0
	var rec func(seq []string)
	rec = func(seq []string) {
		if len(seq) > 0 {
			total++
			t0 := time.Now()
			r117acpRun(t, seq)
			if d := time.Since(t0); d > 400*time.Millisecond {
				t.Logf("slow %v: %v", seq, d)
			}
			if t.Failed() {
				return
			}
		}
		if len(seq) == r117acpN() {
			return
		}
		for _, e := range events {
			rec(append(append([]string(nil), seq...), e))
			if t.Failed() {
				return
			}
		}
	}
	rec(nil)
	t.Logf("r117harness acp cancel/grace: %d sequences (length <= %d)", total, r117acpN())
}

func r117acpRun(t *testing.T, seq []string) {
	t.Helper()
	name := strings.Join(seq, ",")
	mb := bridgetest.NewMemBridge()
	mb.OnHostFrame(func(ft string) {
		if ft == "stop" || ft == "destroy" {
			mb.Drop(1000, "bye")
		}
	})
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	s := newSession(sessionParams{sessionID: "s1", harnessID: "acp", channel: ch, sandbox: bridgetest.NewSandbox(), acpSessionID: "acp-1", homePath: "/home/user", skillsDir: ".skills", skillsDirectory: ".skills"})
	defer func() { _ = s.DoDestroy(context.Background()) }()

	var mu sync.Mutex
	finishes := map[int]int{} // per prompt number
	afterDone := false
	var controls []harness.PromptControl
	var wg sync.WaitGroup
	var cancels []context.CancelFunc
	nPrompt := 0
	prompt := func() {
		nPrompt++
		id := nPrompt
		ctx, cancel := context.WithCancel(context.Background())
		mu.Lock()
		cancels = append(cancels, cancel)
		mu.Unlock()
		wg.Add(1)
		started := make(chan struct{})
		go func() {
			defer wg.Done()
			var closed bool
			var cmu sync.Mutex
			c, err := s.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("p"), Emit: func(p harness.StreamPart) {
				cmu.Lock()
				defer cmu.Unlock()
				if closed {
					mu.Lock()
					afterDone = true
					mu.Unlock()
				}
				if p.PartType() == harness.PartTypeFinish {
					mu.Lock()
					finishes[id]++
					mu.Unlock()
				}
			}})
			close(started)
			if err != nil {
				return
			}
			mu.Lock()
			controls = append(controls, c)
			mu.Unlock()
			testwait.Recv(t, c.Done())
			cmu.Lock()
			closed = true
			cmu.Unlock()
		}()
		select {
		case <-started:
		case <-time.After(30 * time.Millisecond): // behind an abort: it waits; the next event goes on
		}
	}
	for _, e := range seq {
		switch e {
		case "next":
			prompt()
		case "cancel":
			mu.Lock()
			if len(cancels) > 0 {
				cancels[0]()
			}
			mu.Unlock()
		case "finish":
			mb.Emit(finishFrame())
		case "error":
			mb.Emit(map[string]any{"type": "error", "error": map[string]any{"name": "Error", "message": "boom"}})
		case "exit":
			mb.RefuseConnections(errors.New("bridge gone"))
			mb.Drop(1006, "gone")
			// the reconnect window ends (40 ms) and the channel closes; a
			// Destroy inside that window waits the stop grace (5 s, bounded,
			// by design), which would make every such sequence cost 5 s
			select {
			case <-ch.Done():
			case <-time.After(10 * time.Second): // failure net only
				t.Fatalf("%s: the channel never closed after the bridge exited", name)
			}
		case "destroy":
			_ = s.DoDestroy(context.Background())
		}
		time.Sleep(2 * time.Millisecond)
	}
	// I3 / I4
	fctx, fcancel := context.WithTimeout(context.Background(), 20*time.Second) // failure net only
	defer fcancel()
	before := mb.SentCount("start")
	final := make(chan error, 1)
	var fc harness.PromptControl
	go func() {
		c, err := s.DoPromptTurn(fctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("final"), Emit: func(harness.StreamPart) {}})
		fc = c
		final <- err
	}()
	// The final prompt may sit behind a previous prompt still in flight: end
	// the bridge's story for every earlier turn (finish frames) until it starts.
	var ferr error
	got := false
	for i := 0; i < 400 && !got; i++ {
		select {
		case ferr = <-final:
			got = true
		case <-time.After(5 * time.Millisecond):
			if !ch.IsClosed() {
				mb.Emit(finishFrame())
			}
		}
	}
	if !got {
		t.Fatalf("%s: the final prompt is stuck", name)
	}
	if ferr == nil {
		// Either the start frame goes out and one finish frame ends the turn,
		// or the bridge is gone and the control ends with an error by itself.
		deadline := time.Now().Add(20 * time.Second) // failure net only
		for mb.SentCount("start") <= before && !closedChan(fc.Done()) {
			if time.Now().After(deadline) {
				t.Fatalf("%s: the final prompt neither started nor ended", name)
			}
			time.Sleep(time.Millisecond)
		}
		if mb.SentCount("start") > before && !closedChan(fc.Done()) {
			mb.Emit(finishFrame())
		}
		select {
		case <-fc.Done():
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: one finish frame did not end the final turn", name)
		}
		if mb.SentCount("start") <= before && fc.Err() == nil {
			t.Fatalf("%s: the final control ended without a start frame and without an error", name)
		}
	}
	// I1
	mu.Lock()
	for _, c := range cancels {
		c()
	}
	mu.Unlock()
	_ = s.DoDestroy(context.Background())
	d := make(chan struct{})
	go func() { wg.Wait(); close(d) }()
	select {
	case <-d:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s: a prompt call or a control never ended", name)
	}
	// I2
	mu.Lock()
	defer mu.Unlock()
	for id, n := range finishes {
		if n > 1 {
			t.Fatalf("%s: prompt %d saw %d finish parts", name, id, n)
		}
	}
	if afterDone {
		t.Fatalf("%s: a part reached a caller after its control was done", name)
	}
}

func closedChan(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}
