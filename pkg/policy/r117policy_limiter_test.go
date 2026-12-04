package policy

import (
	"context"
	"math/rand"
	"sync"
	"testing"
	"time"
)

// Model test of the late-evaluation limiter: random sequences of hung calls,
// healthy calls, clock advances and releases of hung clients against a
// reference (a list of live slots with their abandon time). Whether a call is
// refused must equal "reference count >= max", the client must not be invoked
// when it is refused, and a hung call must never produce an answer.
func TestR117policyLimiterModel(t *testing.T) {
	const timeout = 60 * time.Millisecond
	for seed := int64(1); seed <= 8; seed++ {
		rng := rand.New(rand.NewSource(seed))
		maxLate := 1 + rng.Intn(3)
		var mu sync.Mutex
		var gates []chan struct{}
		invoked := 0
		mode := "healthy"
		client := r117policyClient(func(ctx context.Context, _ string, _ any) (any, error) {
			mu.Lock()
			invoked++
			m := mode
			var g chan struct{}
			if m == "hang" {
				g = make(chan struct{})
				gates = append(gates, g)
			}
			mu.Unlock()
			if g != nil {
				<-g // ignores ctx on purpose
			}
			return map[string]any{"decision": "allow"}, nil
		})
		c := newPolicyCaller(client, "p", timeout, maxLate)
		now := time.Unix(1000, 0)
		var clockMu sync.Mutex
		c.now = func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
		type slot struct {
			at   time.Time
			gate chan struct{}
			done bool
		}
		var slots []*slot
		live := func() int {
			expiry := c.lateExpiry()
			n := 0
			for _, s := range slots {
				if !s.done && s.at.After(now.Add(-expiry)) {
					n++
				}
			}
			return n
		}
		for step := 0; step < 30; step++ {
			switch op := rng.Intn(5); op {
			case 0, 1: // hung call
				mu.Lock()
				mode = "hang"
				before := invoked
				mu.Unlock()
				refused := live() >= maxLate
				res, err := c.call(context.Background(), map[string]any{"a": step})
				mu.Lock()
				ran := invoked != before
				mode = "healthy"
				var g chan struct{}
				if ran {
					g = gates[len(gates)-1]
				}
				mu.Unlock()
				if res != nil || err == nil {
					t.Fatalf("seed %d step %d: a hung call answered (%v, %v)", seed, step, res, err)
				}
				if refused == ran {
					t.Fatalf("seed %d step %d: refused=%v but invoked=%v (live %d, max %d)", seed, step, refused, ran, live(), maxLate)
				}
				if ran {
					slots = append(slots, &slot{at: now, gate: g})
				}
			case 2: // healthy call
				mu.Lock()
				before := invoked
				mu.Unlock()
				refused := live() >= maxLate
				res, err := c.call(context.Background(), map[string]any{"a": step})
				mu.Lock()
				ran := invoked != before
				mu.Unlock()
				if refused {
					if ran || err == nil || res != nil {
						t.Fatalf("seed %d step %d: healthy call not refused at the limit (ran=%v err=%v)", seed, step, ran, err)
					}
				} else if !ran || err != nil || res == nil {
					t.Fatalf("seed %d step %d: healthy call below the limit failed (ran=%v err=%v)", seed, step, ran, err)
				}
			case 3: // time passes
				clockMu.Lock()
				now = now.Add(time.Duration(rng.Intn(int(c.lateExpiry()/3 + 1))))
				clockMu.Unlock()
			case 4: // a hung client returns
				var open []*slot
				for _, s := range slots {
					if !s.done {
						open = append(open, s)
					}
				}
				if len(open) == 0 {
					continue
				}
				s := open[rng.Intn(len(open))]
				s.done = true
				close(s.gate)
				// wait until the goroutine has freed (or found expired) its slot
				deadline := time.Now().Add(5 * time.Second)
				for {
					c.mu.Lock()
					n := len(c.late)
					c.mu.Unlock()
					want := 0
					for _, x := range slots {
						if !x.done {
							want++ // still registered (maybe expired but not yet purged)
						}
					}
					if n <= want {
						break
					}
					if time.Now().After(deadline) {
						t.Fatalf("seed %d: slot not released", seed)
					}
					time.Sleep(time.Millisecond)
				}
			}
		}
		for _, s := range slots {
			if !s.done {
				close(s.gate)
			}
		}
	}
}
