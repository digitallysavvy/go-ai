package deepagents

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/testwait"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge/bridgetest"
)

const r116sl3Wait = 3 * time.Second

func r116sl3Finish() map[string]any {
	return map[string]any{
		"type": "finish", "finishReason": map[string]any{"unified": "stop", "raw": "stop"},
		"totalUsage": map[string]any{"inputTokens": map[string]any{"total": 1}, "outputTokens": map[string]any{"total": 1}},
	}
}

// r116sl3Goroutines lists goroutines running pkg/harness code other than the test.
func r116sl3Goroutines() map[string]bool {
	buf := make([]byte, 1<<22)
	buf = buf[:runtime.Stack(buf, true)]
	out := map[string]bool{}
	for _, blk := range strings.Split(string(buf), "\n\n") {
		if !strings.Contains(blk, "go-ai/pkg/harness") || strings.Contains(blk, "testing.tRunner") || strings.Contains(blk, "runtime.Stack") {
			continue
		}
		out[blk] = true
	}
	return out
}

func r116sl3WaitNoNew(t *testing.T, before map[string]bool, what string) {
	t.Helper()
	deadline := time.Now().Add(r116sl3Wait)
	for {
		var left []string
		for b := range r116sl3Goroutines() {
			if !before[strings.SplitN(b, "[", 2)[0]] {
				seen := false
				for k := range before {
					if strings.SplitN(k, "[", 2)[0] == strings.SplitN(b, "[", 2)[0] {
						seen = true
					}
				}
				if !seen {
					left = append(left, b)
				}
			}
		}
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d goroutine(s) left:\n%s", what, len(left), strings.Join(left, "\n\n"))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type r116sl3Env struct {
	t    *testing.T
	mb   *bridgetest.MemBridge
	ch   *bridge.Channel
	sess *session
}

func r116sl3New(t *testing.T) *r116sl3Env {
	t.Helper()
	mb := bridgetest.NewMemBridge()
	ch := bridge.NewChannel(bridge.ChannelOptions{Connect: mb.Connect, Reconnect: bridgetest.LifecycleReconnect()})
	if err := ch.Open(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	return &r116sl3Env{t: t, mb: mb, ch: ch, sess: newSession(sessionParams{sessionID: "s1", channel: ch, homeDir: "/home/user", sandbox: bridgetest.NewSandbox()})}
}

func r116sl3Bounded(t *testing.T, what string, fn func() error) error {
	t.Helper()
	c := make(chan error, 1)
	go func() { c <- fn() }()
	select {
	case err := <-c:
		return err
	case <-time.After(r116sl3Wait):
		t.Fatalf("%s blocked", what)
		return nil
	}
}

func (e *r116sl3Env) prompt() (harness.PromptControl, error) {
	var ctl harness.PromptControl
	err := r116sl3Bounded(e.t, "DoPromptTurn", func() error {
		c, err := e.sess.DoPromptTurn(context.Background(), harness.PromptTurnOptions{Prompt: harness.TextPrompt("hi"), Emit: func(harness.StreamPart) {}})
		ctl = c
		return err
	})
	return ctl, err
}

func (e *r116sl3Env) op(name string) error {
	return r116sl3Bounded(e.t, name, func() error {
		ctx := context.Background()
		switch name {
		case "stop":
			_, err := e.sess.DoStop(ctx)
			return err
		case "destroy":
			return e.sess.DoDestroy(ctx)
		case "detach":
			_, err := e.sess.DoDetach(ctx)
			return err
		case "suspend":
			_, err := e.sess.DoSuspendTurn(ctx)
			return err
		}
		panic(name)
	})
}

// TestR116SweepLifecycle3DeepagentsSessionExit tables (first exit op x moment x
// second call): the first op returns, a second stop / detach / suspend fails at
// once, a second destroy is nil, a turn started afterwards fails or settles, the
// turn that was running settles, the channel ends, and no goroutine is left.
func TestR116SweepLifecycle3DeepagentsSessionExit(t *testing.T) {
	firsts := []string{"stop", "destroy", "detach", "suspend"}
	moments := []string{"idle", "mid-turn", "after-finish"}
	seconds := []string{"stop", "destroy", "detach", "suspend", "prompt", "prompt-ctx-cancelled"}
	for _, first := range firsts {
		for _, moment := range moments {
			for _, second := range seconds {
				first, moment, second := first, moment, second
				t.Run(fmt.Sprintf("%s/%s/%s", first, moment, second), func(t *testing.T) {
					before := r116sl3Goroutines()
					e := r116sl3New(t)
					var ctl harness.PromptControl
					switch moment {
					case "mid-turn":
						c, err := e.prompt()
						if err != nil {
							t.Fatal(err)
						}
						ctl = c
						e.mb.WaitSent("start", 1, r116sl3Wait)
					case "after-finish":
						c, err := e.prompt()
						if err != nil {
							t.Fatal(err)
						}
						e.mb.WaitSent("start", 1, r116sl3Wait)
						e.mb.Emit(r116sl3Finish())
						select {
						case <-c.Done():
						case <-time.After(r116sl3Wait):
							t.Fatal("finish never settled")
						}
					}
					if first == "stop" {
						// the bridge replies to a stop frame; without a reply DoStop only
						// closes the channel, which must also return.
						go func() {
							if e.mb.WaitSent("stop", 1, r116sl3Wait) {
								e.mb.Emit(map[string]any{"type": "bridge-stop", "data": map[string]any{}})
							}
						}()
					}
					if err := e.op(first); err != nil {
						t.Fatalf("first %s: %v", first, err)
					}
					if ctl != nil {
						select {
						case <-ctl.Done():
						case <-time.After(r116sl3Wait):
							t.Fatalf("running turn never settled after %s", first)
						}
					}
					switch second {
					case "destroy":
						if err := e.op("destroy"); err != nil {
							t.Fatalf("second destroy: %v", err)
						}
					case "stop", "detach", "suspend":
						if err := e.op(second); err == nil {
							t.Fatalf("second %s after %s succeeded", second, first)
						}
					case "prompt", "prompt-ctx-cancelled":
						ctx := context.Background()
						if second == "prompt-ctx-cancelled" {
							var cancel context.CancelFunc
							ctx, cancel = context.WithCancel(ctx)
							cancel()
						}
						var c2 harness.PromptControl
						err := r116sl3Bounded(t, "prompt after exit", func() error {
							var err error
							c2, err = e.sess.DoPromptTurn(ctx, harness.PromptTurnOptions{Prompt: harness.TextPrompt("again"), Emit: func(harness.StreamPart) {}})
							return err
						})
						if err == nil {
							select {
							case <-c2.Done():
							case <-time.After(r116sl3Wait):
								t.Fatal("turn started after exit never settled")
							}
						}
					}
					// Close / Destroy idempotent, channel done
					for i := 0; i < 2; i++ {
						if err := e.op("destroy"); err != nil {
							t.Fatalf("destroy #%d: %v", i, err)
						}
					}
					if first != "detach" && first != "suspend" {
						select {
						case <-e.ch.Done():
						case <-time.After(r116sl3Wait):
							t.Fatal("channel still open")
						}
					} else {
						e.ch.Close()
						select {
						case <-e.ch.Done():
						case <-time.After(r116sl3Wait):
							t.Fatal("channel not closable after " + first)
						}
					}
					r116sl3WaitNoNew(t, before, "exit")
				})
			}
		}
	}
}

// TestR116SweepLifecycle3DeepagentsSessionRace calls the four exit ops
// concurrently while a turn runs: every call returns, exactly one of
// stop / detach / suspend wins (or none when destroy won), the turn settles and
// nothing is left running.
func TestR116SweepLifecycle3DeepagentsSessionRace(t *testing.T) {
	for i := 0; i < 20; i++ {
		before := r116sl3Goroutines()
		e := r116sl3New(t)
		c, err := e.prompt()
		if err != nil {
			t.Fatal(err)
		}
		e.mb.WaitSent("start", 1, r116sl3Wait)
		var wg sync.WaitGroup
		var wins, destroyErrs atomic.Int32
		for _, name := range []string{"stop", "detach", "suspend", "destroy", "stop", "detach", "destroy"} {
			name := name
			wg.Add(1)
			go func() {
				defer wg.Done()
				err := e.op(name)
				if name == "destroy" {
					if err != nil {
						destroyErrs.Add(1)
					}
				} else if err == nil {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		if wins.Load() > 1 || destroyErrs.Load() != 0 {
			t.Fatalf("wins=%d destroyErrs=%d", wins.Load(), destroyErrs.Load())
		}
		select {
		case <-c.Done():
		case <-time.After(r116sl3Wait):
			t.Fatal("turn never settled")
		}
		e.ch.Close()
		testwait.Recv(t, e.ch.Done())
		r116sl3WaitNoNew(t, before, "race")
	}
}
