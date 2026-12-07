package wsguard

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r120okAudio struct{ chunk []byte }

func (a r120okAudio) Next(context.Context) ([]byte, error) { return a.chunk, nil }
func (r120okAudio) Cancel(error)                           {}

// beforeNext is the form Next had before round 120 (a deferred recover that
// builds the text), kept to compare allocations in one binary.
func beforeNext(src provider.AudioStream, ctx context.Context) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			b, err = nil, errors.New("audio source panicked: "+cycleguard.PanicText(r))
		}
	}()
	return src.Next(ctx)
}

// Round 120: Next runs the caller's source under guard.Call per chunk. The path
// is per audio frame, so it must not allocate more than the recover form it
// replaced and must start no goroutine.
func TestR120mprovNextAllocatesNoMoreThanBefore(t *testing.T) {
	src := r120okAudio{chunk: []byte{1, 2, 3}}
	w := Audio(src)
	ctx := context.Background()
	before := testing.AllocsPerRun(500, func() { _, _ = beforeNext(src, ctx) })
	after := testing.AllocsPerRun(500, func() { _, _ = w.Next(ctx) })
	t.Logf("allocations per Next: before %v, after %v", before, after)
	if after > before {
		t.Errorf("Next allocates %v, the recover form %v", after, before)
	}
	snap := gosnap.Take()
	for i := 0; i < 100; i++ {
		_, _ = w.Next(ctx)
	}
	snap.Settled(t)
}

type r120goexitAudio struct{}

func (r120goexitAudio) Next(context.Context) ([]byte, error) { runtime.Goexit(); return nil, nil }
func (r120goexitAudio) Cancel(error)                         { runtime.Goexit() }

// A source that calls runtime.Goexit in Next ends the pump goroutine, which
// guard.Go reports (Session.Go in the streams): Next itself never swallows it.
func TestR120mprovGoexitReachesTheGuardOfThePump(t *testing.T) {
	got := make(chan *guard.Fault, 1)
	guard.Go("pumpAudio", func() { _, _ = Audio(r120goexitAudio{}).Next(context.Background()) }, func(f *guard.Fault) { got <- f })
	if f := <-got; f == nil || f.Kind != guard.Goexit {
		t.Fatalf("fault = %v, want the Goexit of the pump", f)
	}
}

// The text of a panic is the one the documentation quotes, for every kind of
// source and operation.
func TestR120mprovPanicTexts(t *testing.T) {
	if _, err := Audio(panicAudio{}).Next(context.Background()); err == nil || err.Error() != "audio source panicked: boom" {
		t.Errorf("audio: %v", err)
	}
	if _, err := Text(panicText{}).Next(context.Background()); err == nil || err.Error() != "text source panicked: boom" {
		t.Errorf("text: %v", err)
	}
}
