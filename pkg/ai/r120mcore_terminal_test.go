package ai

// Round 120 (migration slice mcore): every goroutine of pkg/ai that runs a
// caller's function and has a consumer-visible terminal state publishes that
// state in the done of its guard.Go, after the fault is recorded. The shape of
// TestR119integPipeFaultIsNeverACleanEnd for the other sites: the faulting
// function's panic value makes its text only after the consumer got its
// terminal result (or after a bound), so a terminal published before the
// record is seen by the consumer every time instead of in a window of a few
// instructions. Each cell runs with a slow value and with every hostile panic
// value of panicvals.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r120mcPanicStream struct{ v any }

func (s r120mcPanicStream) Next() (*provider.StreamChunk, error) { panic(s.v) }
func (r120mcPanicStream) Err() error                             { return nil }
func (r120mcPanicStream) Close() error                           { return nil }

// r120mcTextStream is a normal two-chunk text stream.
type r120mcTextStream struct{ i int }

func (s *r120mcTextStream) Next() (*provider.StreamChunk, error) {
	s.i++
	switch s.i {
	case 1:
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "hi"}, nil
	case 2:
		return &provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}, nil
	}
	return nil, io.EOF
}
func (*r120mcTextStream) Err() error   { return nil }
func (*r120mcTextStream) Close() error { return nil }

// r120mcModel is a LanguageModel whose stream is whatever mk returns.
func r120mcModel(mk func() provider.TextStream) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return mk(), nil
	}}
}

// r120mcReadStream reads a stream to its end and returns what ended it, nil
// for a clean end.
func r120mcReadStream(s provider.TextStream) error {
	for {
		_, err := s.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// r120mcCells runs body once per panic value. body observes the consumer-visible
// terminal state and returns the error it carries (nil: a clean end). The value
// passed to body panics inside the caller function; consumerDone closes when
// body has returned. A clean end is a failure for every cell.
func r120mcCells(t *testing.T, body func(v any) error) {
	t.Helper()
	values := []panicvals.Value{{Name: "slow"}}
	values = append(values, panicvals.All()...)
	for _, pv := range values {
		pv := pv
		t.Run(pv.Name, func(t *testing.T) {
			t.Parallel()
			consumerDone := make(chan struct{})
			var v any = r119integSlowPanic{consumerDone}
			if pv.Name != "slow" {
				v = pv.V
			}
			got := make(chan error, 1)
			go func() {
				err := body(v)
				close(consumerDone)
				got <- err
			}()
			select {
			case err := <-got:
				if err == nil || errors.Is(err, io.EOF) {
					t.Fatalf("the caller's function faulted, the consumer got a clean end: %v", err)
				}
			case <-time.After(60 * time.Second): // failure net only
				t.Fatal("the consumer never got a terminal result (hang)")
			}
		})
	}
}

func TestR120mcoreStreamTextFaultIsNeverACleanEnd(t *testing.T) {
	t.Run("model-stream-next", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			res, err := StreamText(context.Background(), StreamTextOptions{Model: r120mcModel(func() provider.TextStream { return r120mcPanicStream{v} }), Prompt: "p"})
			if err != nil {
				return err
			}
			defer res.Close() //nolint:errcheck
			return r120mcReadStream(res.Stream())
		})
	})
	t.Run("transform", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			res, err := StreamText(context.Background(), StreamTextOptions{
				Model:  r120mcModel(func() provider.TextStream { return &r120mcTextStream{} }),
				Prompt: "p",
				ExperimentalTransform: []StreamTransformFunc{func(context.Context, provider.StreamChunk) []provider.StreamChunk {
					panic(v)
				}},
			})
			if err != nil {
				return err
			}
			defer res.Close() //nolint:errcheck
			return r120mcReadStream(res.Stream())
		})
	})
	t.Run("external-source", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			res := NewStreamTextResultFromParts(context.Background(), r120mcPanicStream{v}, ExternalStreamOptions{})
			defer res.Close() //nolint:errcheck
			return r120mcReadStream(res.Stream())
		})
	})
}

func TestR120mcoreUIStreamFaultIsNeverACleanEnd(t *testing.T) {
	// drain reads the stream to its end: an error is the error channel's, or an
	// error chunk written to the stream (the TS handleError route: an error of
	// Execute is written as an error chunk, not sent on the error channel).
	drain := func(chunks <-chan UIMessageChunk, errs <-chan error) error {
		var chunkErr error
		for c := range chunks {
			if c["type"] == "error" {
				chunkErr = errors.New("error chunk")
			}
		}
		if err := <-errs; err != nil {
			return err
		}
		return chunkErr
	}
	t.Run("to-ui-message-stream/message-metadata", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			chunks, errs := ToUIMessageStream(context.Background(), &r120mcTextStream{}, UIMessageStreamResultOptions{
				MessageMetadata: func(map[string]interface{}) map[string]interface{} { panic(v) },
			})
			return drain(chunks, errs)
		})
	})
	t.Run("create-ui-message-stream/execute", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			chunks, errs := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) { panic(v) },
			})
			return drain(chunks, errs)
		})
	})
	t.Run("create-ui-message-stream/on-end", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			chunks, errs := CreateUIMessageStreamWithOptions(context.Background(), UIMessageStreamOptions{
				Execute: func(UIMessageStreamWriter) {},
				OnEnd:   func(map[string]interface{}) { panic(v) },
			})
			return drain(chunks, errs)
		})
	})
	// ReadUIMessages drops a panic of OnError by design (like the callback's own
	// failure); a runtime.Goexit in it is a fault of the reader's goroutine and
	// the reader gets an error. The window is made by a deferred function of the
	// callback that waits for the consumer (the deferred calls of a Goexit run
	// before the guard records it).
	t.Run("read-ui-messages/on-error-goexit", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			if _, slow := v.(r119integSlowPanic); !slow {
				return errors.New("only the slow cell applies") // the other values are panics, dropped by design
			}
			in := make(chan UIMessageChunk, 1)
			in <- UIMessageChunk{"type": "text-delta", "id": "missing", "delta": "x"} // no text-start: a processing error
			close(in)
			consumerDone := v.(r119integSlowPanic).consumerDone
			msgs, errs := ReadUIMessages(context.Background(), ReadUIMessagesOptions{
				Stream: in,
				OnError: func(error) {
					defer func() {
						select {
						case <-consumerDone:
						case <-time.After(2 * time.Second):
						}
					}()
					runtime.Goexit()
				},
			})
			for range msgs {
			}
			return <-errs
		})
	})
}

func TestR120mcoreElementStreamFaultReachesOnErrorBeforeTheCloseOfTheChannel(t *testing.T) {
	// OnElement ends the goroutine (runtime.Goexit; a panic in it is reported by
	// the body itself): done reports the fault to OnError and only then closes
	// the channel, so a consumer that saw the close finds the report.
	for _, withWait := range []bool{false, true} {
		consumerDone := make(chan struct{})
		var reported atomic.Pointer[error]
		o := ElementStreamOptions[string]{
			ElementSchema: r116sl3StringSchema(),
			OnElement: func(ElementStreamResult[string]) {
				if withWait {
					defer func() {
						select {
						case <-consumerDone:
						case <-time.After(2 * time.Second):
						}
					}()
				}
				runtime.Goexit()
			},
			OnError: func(err error) { reported.Store(&err) },
		}
		for range ElementStream[string](r116sl3ElementResult(t), o) {
		}
		close(consumerDone)
		if reported.Load() == nil {
			t.Errorf("wait=%v: the channel closed before the fault reached OnError", withWait)
		}
	}
}

func TestR120mcoreTextStreamsFaultIsNeverACleanEnd(t *testing.T) {
	t.Run("to-text-stream", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			out, errs := ToTextStream(context.Background(), r120mcPanicStream{v})
			for range out {
			}
			return <-errs
		})
	})
	t.Run("text-stream-response", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			resp, err := CreateTextStreamResponseFromStream(context.Background(), r120mcPanicStream{v}, nil)
			if err != nil {
				return err
			}
			defer resp.Body.Close() //nolint:errcheck
			_, err = io.Copy(io.Discard, resp.Body)
			return err
		})
	})
	t.Run("reader-audio-stream", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			s := NewReaderAudioStream(r120mcPanicReader{v}, 16)
			defer s.Cancel(nil)
			_, err := s.Next(context.Background())
			return err
		})
	})
}

type r120mcPanicReader struct{ v any }

func (r r120mcPanicReader) Read([]byte) (int, error) { panic(r.v) }

func TestR120mcoreFanOutFaultIsNeverASuccess(t *testing.T) {
	one := 1
	zero := 0
	t.Run("embed-many", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			m := &testutil.MockEmbeddingModel{MaxEmbeddings: 1, ParallelSupport: true,
				DoEmbedManyFunc: func(context.Context, []string, *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
					panic(v)
				}}
			_, err := EmbedMany(context.Background(), EmbedManyOptions{Model: m, Inputs: []string{"a", "b", "c"}, MaxParallelCalls: 3})
			return err
		})
	})
	t.Run("generate-image", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			m := &testutil.MockImageModel{MaxImages: 1,
				DoGenerateFunc: func(context.Context, *provider.ImageGenerateOptions) (*types.ImageResult, error) { panic(v) }}
			three := 3
			_, err := GenerateImage(context.Background(), GenerateImageOptions{Model: m, Prompt: "p", N: &three, MaxImagesPerCall: one, MaxRetries: &zero})
			return err
		})
	})
	t.Run("generate-video", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			m := &mockVideoModel{maxPerCall: &one, generateFn: func(context.Context, *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				panic(v)
			}}
			_, err := GenerateVideo(context.Background(), GenerateVideoOptions{Model: m, Prompt: VideoPrompt{Text: "p"}, N: 3, MaxRetries: &zero})
			return err
		})
	})
	t.Run("download", func(t *testing.T) {
		r120mcCells(t, func(v any) error {
			dl := CreateDownload(&DownloadOptions{Transport: r120mcPanicTransport{v}})
			_, err := dl(context.Background(), []DownloadRequest{{URL: "https://8.8.8.8/a"}, {URL: "https://8.8.4.4/b"}})
			return err
		})
	})
}

type r120mcPanicTransport struct{ v any }

func (t r120mcPanicTransport) RoundTrip(*http.Request) (*http.Response, error) { panic(t.v) }

// A faulting approval function is a denial recorded before the tool call goes
// on: the tool never runs, whatever the panic value (the denial reason is built
// from the fault, which for the slow value is only known after the consumer
// waited: a tool that ran before the fault was recorded would be seen as run).
func TestR120mcoreApprovalFaultDeniesBeforeTheToolCanRun(t *testing.T) {
	values := []panicvals.Value{{Name: "slow"}}
	values = append(values, panicvals.All()...)
	for _, pv := range values {
		pv := pv
		t.Run(pv.Name, func(t *testing.T) {
			t.Parallel()
			consumerDone := make(chan struct{})
			var v any = r119integSlowPanic{consumerDone}
			if pv.Name != "slow" {
				v = pv.V
			}
			var ran atomic.Bool
			tool := types.Tool{Name: "danger", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				ran.Store(true)
				return "ran", nil
			}}
			var calls atomic.Int32
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				if calls.Add(1) == 1 {
					return &types.GenerateResult{ToolCalls: []types.ToolCall{{ID: "c1", ToolName: "danger", Arguments: map[string]interface{}{}}}, FinishReason: types.FinishReasonToolCalls}, nil
				}
				return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
			}}
			done := make(chan struct{})
			var res *GenerateTextResult
			go func() {
				defer close(done)
				res, _ = GenerateText(context.Background(), GenerateTextOptions{
					Model:        model,
					Prompt:       "go",
					Tools:        []types.Tool{tool},
					ToolApproval: types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { panic(v) }),
					StopWhen:     []StopCondition{IsStepCount(3)},
				})
			}()
			select {
			case <-done:
			case <-time.After(60 * time.Second): // failure net only
				t.Fatal("the call never ended (hang)")
			}
			close(consumerDone)
			if ran.Load() {
				t.Fatal("the tool ran after a faulting approval function")
			}
			if res == nil {
				t.Fatal("no result")
			}
			for _, step := range res.Steps {
				for _, tr := range step.ToolResults {
					if tr.Result != nil && tr.Error == nil {
						t.Fatalf("a tool result with an output after a faulting approval function: %+v", tr)
					}
				}
			}
		})
	}
}

// Notify waits for every listener: a listener that panics (with a value whose
// text is made late) or ends its goroutine releases the wait (done of the
// guard), and the other listeners still run.
func TestR120mcoreNotifyWaitIsReleasedByAFaultingListener(t *testing.T) {
	consumerDone := make(chan struct{})
	var ran atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		Notify(context.Background(), "event",
			func(context.Context, string) { panic(r119integSlowPanic{consumerDone}) },
			func(context.Context, string) { runtime.Goexit() },
			func(context.Context, string) { ran.Add(1) },
		)
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second): // failure net only
		t.Fatal("Notify never returned (hang)")
	}
	close(consumerDone)
	if ran.Load() != 1 {
		t.Fatalf("the healthy listener ran %d times", ran.Load())
	}
}
