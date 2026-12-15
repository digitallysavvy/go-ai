// Package term holds the terminaldefer, rootedcall, godone and isolated
// fixtures.
package term

import (
	"context"
	"sync"

	"example.com/fx/pkg/api"
	"example.com/fx/pkg/internal/guard"
)

type stream struct {
	ch   chan int
	done chan struct{}
	mu   sync.Mutex
}

// a defer in the body itself.
func (s *stream) Start() {
	guard.Go("s", func() {
		defer close(s.ch) // want terminaldefer "close\\(s.ch\\)"
		work()
	}, func(*guard.Fault) {})
}

// depth 2: body -> run -> finish, whose defer publishes.
func (s *stream) Start2() { guard.Go("s2", s.run, func(*guard.Fault) {}) }

func (s *stream) run() { s.finish() }
func (s *stream) finish() {
	defer s.markDone() // want terminaldefer "markDone"
	work()
}
func (s *stream) markDone() { close(s.done) }

// clean: unlock, a channel the function made and shares with nobody.
func (s *stream) Start3() {
	guard.Go("s3", func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		local := make(chan int, 1)
		defer close(local)
		work()
	}, func(*guard.Fault) { close(s.ch) })
}

func work() {}

// rootedcall: guard.Call on a bare goroutine.
func Bare(o api.Options) {
	go func() { // want callerreach "guard.Call runs"
		guard.Call("hook", o.Hook) // want rootedcall "not rooted"
	}()
}

// clean: guard.Call inside a guard.Go body.
func Rooted(o api.Options) {
	guard.Go("r", func() { guard.Call("hook", o.Hook) }, func(*guard.Fault) {})
}

// godone.
func NilDone(o api.Options) {
	guard.Go("n", o.Hook, nil) // want godone "nil done"
}

var goValue = guard.Go // want godone "used as a value"

// isolated: a CallIsolated with no row.
func Iso(ctx context.Context, o api.Options) {
	guard.CallIsolated(ctx, "i", o.Hook, nil) // want isolated "not listed"
}

// isolated: listed in tables/isolated.tsv.
func IsoListed(ctx context.Context, o api.Options) {
	guard.CallIsolated(ctx, "i", o.Hook, nil)
}
