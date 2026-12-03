package mcp

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"time"
)

// Verifier (round 116, verify-sweep-lifecycle3): StdioTransport.Receive with N
// waiters x message arrival x ctx cancel of some waiters x Close / peer exit.
// Contract: every waiter returns exactly once; a message is delivered at most
// once and none is lost (what is not taken by a waiter is taken by a later
// Receive); a cancelled waiter does not hold a message back.

type r116v3Result struct {
	id   int
	msg  string
	err  error
	took time.Duration
}

func TestR116VerifyLifecycle3StdioWaitersMessages(t *testing.T) {
	for seed := int64(1); seed <= 12; seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			n := 1 + rng.Intn(5)
			msgs := rng.Intn(n + 3)
			tr := NewStdioTransport(StdioTransportConfig{Command: "/bin/cat"})
			if err := tr.Connect(context.Background()); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tr.Close() }()

			results := make(chan r116v3Result, n)
			cancels := make([]context.CancelFunc, n)
			for i := 0; i < n; i++ {
				ctx, cancel := context.WithCancel(context.Background())
				cancels[i] = cancel
				go func(i int, ctx context.Context) {
					m, err := tr.Receive(ctx)
					r := r116v3Result{id: i, err: err}
					if m != nil {
						r.msg = m.Method
					}
					results <- r
				}(i, ctx)
			}
			time.Sleep(time.Duration(rng.Intn(5)) * time.Millisecond)
			sent := 0
			cancelled := map[int]bool{}
			// interleave sends and cancels in a random order
			ops := make([]int, 0, msgs+n)
			for i := 0; i < msgs; i++ {
				ops = append(ops, -1)
			}
			for i := 0; i < n; i++ {
				if rng.Intn(2) == 0 {
					ops = append(ops, i)
				}
			}
			rng.Shuffle(len(ops), func(a, b int) { ops[a], ops[b] = ops[b], ops[a] })
			for _, op := range ops {
				if op < 0 {
					m, _ := CreateNotification(fmt.Sprintf("m%d", sent), nil)
					if err := tr.Send(context.Background(), m); err != nil {
						t.Fatal(err)
					}
					sent++
				} else {
					cancels[op]()
					cancelled[op] = true
				}
				if rng.Intn(3) == 0 {
					time.Sleep(time.Millisecond)
				}
			}
			delivered := map[string]int{}
			returned := 0
			// Waiters that are not cancelled and have no message to take stay
			// blocked: collect what returned so far.
			collect := func(d time.Duration) {
				for {
					select {
					case r := <-results:
						returned++
						if r.msg != "" {
							delivered[r.msg]++
						}
					case <-time.After(d):
						return
					}
				}
			}
			collect(150 * time.Millisecond)
			// Drain whatever is not yet delivered with fresh Receives.
			for len(delivered) < sent {
				ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
				m, err := tr.Receive(ctx)
				cancel()
				if err != nil {
					break
				}
				delivered[m.Method]++
			}
			if len(delivered) != sent {
				t.Fatalf("n=%d sent=%d delivered=%d (lost messages): %v", n, sent, len(delivered), delivered)
			}
			for k, c := range delivered {
				if c != 1 {
					t.Fatalf("message %s delivered %d times", k, c)
				}
			}
			// Close: every remaining waiter returns, exactly once.
			_ = tr.Close()
			collect(2 * time.Second)
			if returned != n {
				t.Fatalf("n=%d: %d waiters returned (cancelled=%v); a waiter hung or returned twice", n, returned, cancelled)
			}
		})
	}
}

func TestR116VerifyLifecycle3StdioPeerExitWakesEveryWaiter(t *testing.T) {
	for _, n := range []int{1, 2, 3, 6} {
		tr := NewStdioTransport(StdioTransportConfig{Command: "/bin/sh", Args: []string{"-c", "sleep 0.3"}})
		if err := tr.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var mu sync.Mutex
		errs := 0
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := tr.Receive(context.Background()); err != nil {
					mu.Lock()
					errs++
					mu.Unlock()
				}
			}()
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = tr.Close()
			t.Fatalf("n=%d: a waiter stayed blocked after the peer exited", n)
		}
		if errs != n {
			t.Fatalf("n=%d: %d waiters got an error", n, errs)
		}
		// and a later Receive does not hang either
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := tr.Receive(ctx)
		timedOut := ctx.Err() != nil
		cancel()
		if err == nil || timedOut {
			t.Fatalf("Receive after peer exit: %v (timed out %v)", err, timedOut)
		}
		_ = tr.Close()
	}
}
