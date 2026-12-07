//go:build darwin || linux || freebsd

package mcp

import (
	"context"
	"math/rand"
	"testing"
	"time"
)

// Generated: child shape x random interleaving of the exit watcher (Receive to
// EOF), Close, cancelled Receive, repeated; nothing of the group survives and
// Close is bounded.
func TestR118transportStdioRandomOrderings(t *testing.T) {
	rng := rand.New(rand.NewSource(118))
	n := 40
	if testing.Short() {
		n = 10
	}
	shapes := r117Shapes()
	for i := 0; i < n; i++ {
		sh := shapes[rng.Intn(len(shapes))]
		d1 := time.Duration(rng.Intn(30)) * time.Millisecond
		d2 := time.Duration(rng.Intn(30)) * time.Millisecond
		mode := rng.Intn(4)
		tr, child, gc := r117Start(t, sh)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			switch mode {
			case 0, 1:
				_, _ = tr.Receive(ctx)
			case 2:
				_, _ = tr.Receive(ctx)
				_ = tr.Close()
			}
		}()
		time.Sleep(d1)
		if mode == 1 {
			cancel()
		}
		time.Sleep(d2)
		closed := make(chan struct{})
		go func() { _ = tr.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(10 * time.Second):
			t.Fatalf("iter %d shape %s mode %d: Close hung", i, sh.name, mode)
		}
		cancel()
		<-done
		r117Gone(t, "child", child)
		if gc > 0 {
			r117Gone(t, "grandchild", gc)
		}
	}
}
