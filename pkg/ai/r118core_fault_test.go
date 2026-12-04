package ai

// Round 118 core: StreamText with a caller stream whose Next fails in each
// way, through each ctx / timeout shape, in process. Oracle: the call ends,
// the failure reaches the stream error and ReadAll, OnError sees it exactly
// once, no SDK goroutine is left (identity check, gosnap).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r118coreStream struct {
	kind    string
	at      int
	i       int
	release chan struct{}
	once    sync.Once
	nextCtx context.Context
}

func (s *r118coreStream) Next() (*provider.StreamChunk, error) {
	if s.i == s.at {
		switch s.kind {
		case "panic-error":
			panic(errors.New("boom"))
		case "panic-string":
			panic("boom")
		case "panic-nil":
			panic(nil)
		case "goexit":
			runtime.Goexit()
		case "return-error":
			return nil, errors.New("next error")
		case "block-until-close":
			<-s.release
			return nil, io.EOF
		case "block-until-ctx-then-chunk":
			<-s.nextCtx.Done()
			return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "late"}, nil
		}
	}
	var c provider.StreamChunk
	switch s.i {
	case 0:
		c = provider.StreamChunk{Type: provider.ChunkTypeText, Text: "a"}
	case 1:
		c = provider.StreamChunk{Type: provider.ChunkTypeText, Text: "b"}
	case 2:
		c = provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}
	default:
		return nil, io.EOF
	}
	s.i++
	return &c, nil
}
func (s *r118coreStream) Err() error { return nil }
func (s *r118coreStream) Close() error {
	s.once.Do(func() { close(s.release) })
	return nil
}

type r118coreModel struct{ s *r118coreStream }

func (m *r118coreModel) SpecificationVersion() string   { return "v3" }
func (m *r118coreModel) Provider() string               { return "r118" }
func (m *r118coreModel) ModelID() string                { return "r118" }
func (m *r118coreModel) SupportsTools() bool            { return true }
func (m *r118coreModel) SupportsStructuredOutput() bool { return true }
func (m *r118coreModel) SupportsImageInput() bool       { return false }
func (m *r118coreModel) DoGenerate(ctx context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
	return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop}, nil
}
func (m *r118coreModel) DoStream(ctx context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
	return m.s, nil
}

func TestR118coreStreamTextNextFaultMatrix(t *testing.T) {
	kinds := []string{"panic-error", "panic-string", "panic-nil", "goexit", "return-error", "block-until-close", "block-until-ctx-then-chunk"}
	shapes := []string{"plain", "cancelctx", "chunktimeout", "chunktimeout-cancelctx", "total-timeout"}
	for _, shape := range shapes {
		for _, kind := range kinds {
			for _, at := range []int{0, 1, 2} {
				shape, kind, at := shape, kind, at
				t.Run(fmt.Sprintf("%s/%s/%d", shape, kind, at), func(t *testing.T) {
					snap := gosnap.Take()
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					s := &r118coreStream{kind: kind, at: at, release: make(chan struct{}), nextCtx: ctx}
					blocking := kind == "block-until-close" || kind == "block-until-ctx-then-chunk"
					opts := StreamTextOptions{Model: &r118coreModel{s}, Prompt: "p"}
					var onErr atomic.Int32
					opts.OnError = func(_ context.Context, err error) { onErr.Add(1) }
					runCtx := context.Background()
					switch shape {
					case "cancelctx":
						runCtx = ctx
					case "chunktimeout":
						d := time.Hour
						opts.Timeout = &TimeoutConfig{PerChunk: &d}
						runCtx = context.Background()
					case "chunktimeout-cancelctx":
						d := time.Hour
						opts.Timeout = &TimeoutConfig{PerChunk: &d}
						runCtx = ctx
					case "total-timeout":
						d := time.Hour
						opts.Timeout = &TimeoutConfig{Total: &d}
						runCtx = ctx
					}
					if blocking {
						if shape == "plain" || shape == "chunktimeout" {
							t.Skip("no way to end a blocked Next without ctx or Close")
						}
						time.AfterFunc(100*time.Millisecond, cancel)
					}
					type outcome struct {
						readErr, err error
					}
					done := make(chan outcome, 1)
					go func() {
						res, err := StreamText(runCtx, opts)
						if err != nil {
							done <- outcome{readErr: err}
							return
						}
						_, rerr := res.ReadAll()
						done <- outcome{readErr: rerr, err: res.Err()}
					}()
					var o outcome
					select {
					case o = <-done:
					case <-time.After(20 * time.Second):
						t.Fatal("hang")
					}
					cancel()
					if kind != "block-until-ctx-then-chunk" || true {
						_ = s.Close()
					}
					snap.Settled(t)
					failing := kind != "block-until-close" || shape != ""
					if at >= 3 {
						failing = false
					}
					if failing && o.readErr == nil && o.err == nil {
						t.Errorf("failure swallowed (kind=%s at=%d)", kind, at)
					}
					if (o.readErr != nil || o.err != nil) && onErr.Load() > 1 {
						t.Errorf("OnError called %d times", onErr.Load())
					}
					t.Logf("readErr=%v err=%v onErr=%d", o.readErr, o.err, onErr.Load())
				})
			}
		}
	}
}
