package ai

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const r2ObjectSeq = `[{},{"value":"Hello, "},{"value":"Hello, world"},{"value":"Hello, world!"}]`

// A reader that starts after the stream ended still gets every publication
// from the first, and every loop gets the whole sequence (TS tees the stream).
func TestAllPartialOutputs_LateAndRepeatedReadersGetFullSequence(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r87cstreambSixDeltas...)), Prompt: "prompt", Output: r87cstreambValueOutput()})
	for i := 0; i < 3; i++ {
		if got := r2Sequence(t, r); got != r2ObjectSeq {
			t.Errorf("loop %d sequence = %s, want %s", i, got, r2ObjectSeq)
		}
	}
	// PartialOutput() is still the latest snapshot.
	r87cstreambAssert(t, "PartialOutput", r.PartialOutput(), `{"value":"Hello, world!"}`)
}

// failingPartialStream yields its chunks, then fails with err.
type failingPartialStream struct {
	chunks []provider.StreamChunk
	err    error
	i      int
}

func (s *failingPartialStream) Next() (*provider.StreamChunk, error) {
	if s.i < len(s.chunks) {
		c := s.chunks[s.i]
		s.i++
		return &c, nil
	}
	return nil, s.err
}
func (s *failingPartialStream) Err() error   { return s.err }
func (s *failingPartialStream) Close() error { return nil }

// The stream's error is yielded once, after the partials published before it.
func TestAllPartialOutputs_SurfacesStreamError(t *testing.T) {
	boom := errors.New("boom")
	model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return &failingPartialStream{chunks: r2TextDeltasNoEnd(`{ `, `"value": `, `"Hello, `), err: boom}, nil
		}}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "prompt", Output: r87cstreambValueOutput(), OnError: func(context.Context, error) {}})
	if err != nil {
		t.Fatal(err)
	}
	var got []interface{}
	var gotErr error
	for v, err := range r.AllPartialOutputs(context.Background()) {
		if err != nil {
			gotErr = err
			continue
		}
		got = append(got, v)
	}
	r87cstreambAssert(t, "partials before the error", got, `[{},{"value":"Hello, "}]`)
	if gotErr == nil || !errors.Is(gotErr, boom) {
		t.Errorf("iterator error = %v, want the stream error", gotErr)
	}
}

// Without an Output a normal result yields the step's text (TS parses with
// text()); a low-memory result without one is a typed error and stays
// unclaimed; with one it yields the same sequence once and claims the stream.
func TestAllPartialOutputs_LowMemory(t *testing.T) {
	ctx := context.Background()
	s, err := StreamTextLowMemory(ctx, StreamTextOptions{Model: r71streamModel(nil, r87cstreambHelloWorldStep()), Prompt: "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	var unsupported *providererrors.UnsupportedFunctionalityError
	n := 0
	for _, err := range s.AllPartialOutputs(ctx) {
		n++
		if !errors.As(err, &unsupported) {
			t.Errorf("error = %v, want UnsupportedFunctionalityError", err)
		}
	}
	if n != 1 {
		t.Errorf("iterations = %d, want 1", n)
	}
	// The stream was not claimed by the failed call.
	if _, err := s.Stream(); err != nil {
		t.Errorf("Stream() after the unsupported call = %v, want it to claim", err)
	}

	s, err = StreamTextLowMemory(ctx, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r87cstreambSixDeltas...)), Prompt: "prompt", Output: r87cstreambValueOutput()})
	if err != nil {
		t.Fatal(err)
	}
	var got []interface{}
	for v, err := range s.AllPartialOutputs(ctx) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, v)
	}
	r87cstreambAssert(t, "low-memory partials", got, r2ObjectSeq)
	for _, err := range s.AllPartialOutputs(ctx) {
		if !errors.Is(err, ErrStreamAlreadyConsumed) {
			t.Errorf("second loop error = %v, want ErrStreamAlreadyConsumed", err)
		}
	}
}

// Concurrent readers, ConsumeStream and the other accessors, under -race: each
// reader starts at a different time and still gets the whole sequence.
func TestAllPartialOutputsConcurrentRace(t *testing.T) {
	r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep(r87cstreambSixDeltas...)), Prompt: "prompt", Output: r87cstreambValueOutput()})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make([]string, 6)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq := []interface{}{}
			for v, err := range r.AllPartialOutputs(context.Background()) {
				if err != nil {
					t.Error(err)
					return
				}
				seq = append(seq, v)
				_ = r.PartialOutput()
			}
			results[i] = r71streamJSON(t, seq)
		}()
	}
	wg.Add(2)
	go func() { defer wg.Done(); _ = r.ConsumeStream() }()
	go func() { defer wg.Done(); _ = r.Text(); _ = r.Output() }()
	wg.Wait()
	for i, got := range results {
		if got != r2ObjectSeq {
			t.Errorf("reader %d sequence = %s", i, got)
		}
	}
}
