package toolbash

import (
	"context"
	"testing"
)

type r121slowAsErr struct{ release chan struct{} }

func (e r121slowAsErr) Error() string { return "slow" }
func (e r121slowAsErr) As(any) bool   { <-e.release; return true }
func (e r121slowAsErr) Is(error) bool { <-e.release; return true }

// readWaitError abandoned by a ctx end while the caller error's As / Is is slow
// but honest: the helper left behind must not write what the caller reads (run
// with -race; no sleeps: the end of the ctx and the release race).
func TestR121harnessL1AbandonedWaitErrorReadIsRaceFree(t *testing.T) {
	for i := 0; i < 200; i++ {
		release := make(chan struct{})
		ctx, cancel := context.WithCancel(context.Background())
		go func() { cancel(); close(release) }()
		readWaitError(ctx, r121slowAsErr{release})
	}
}
