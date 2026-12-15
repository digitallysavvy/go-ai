package ai

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// prompt-download-cancellation.test.ts. TS replaces globalThis.fetch with a
// request that stays pending until its AbortSignal fires; Go has no global
// fetch to replace, so the call's ExperimentalDownload hook is the pending
// download: it blocks until the ctx it was given is done. The hook's ctx
// stands for the signal: the abort cases check it carries the caller's ctx
// value (the TS `toBe(abortController.signal)` identity cannot be expressed:
// Go derives a child ctx) and ends cancelled.

type pdcKey struct{}

type pdcDownload struct {
	started chan struct{}
	once    sync.Once
	mu      sync.Mutex
	ctx     context.Context
}

func newPDCDownload() *pdcDownload { return &pdcDownload{started: make(chan struct{})} }

func (d *pdcDownload) fn(ctx context.Context, _ []DownloadRequest) ([]*DownloadResult, error) {
	d.mu.Lock()
	d.ctx = ctx
	d.mu.Unlock()
	d.once.Do(func() { close(d.started) })
	<-ctx.Done()
	return nil, context.Cause(ctx)
}

func (d *pdcDownload) wait(t *testing.T) context.Context {
	t.Helper()
	select {
	case <-d.started:
	case <-time.After(5 * time.Second):
		t.Fatal("download never started")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ctx
}

func pdcMessages() []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{
		MediaType: "text/plain",
		FileData:  types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/file.txt"},
	}}}}
}

// pdcSettle waits up to one second like TS settleWithin; ok is false when the
// operation is still pending.
func pdcSettle(op func()) bool {
	done := make(chan struct{})
	go func() { op(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(time.Second):
		return false
	}
}

// TS: packages/ai/src/generate-text/prompt-download-cancellation.test.ts :: prompt attachment download cancellation > should cancel generateText downloads when the caller aborts
func TestTSPortCore10_PromptDownloadCancellation_GenerateTextCallerAbort(t *testing.T) {
	d := newPDCDownload()
	var modelCalls atomic.Int32
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		modelCalls.Add(1)
		return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop}, nil
	}}
	ctx, cancel := context.WithCancelCause(context.WithValue(context.Background(), pdcKey{}, "caller"))
	defer cancel(nil)
	var err error
	settled := make(chan bool, 1)
	go func() {
		settled <- pdcSettle(func() {
			_, err = GenerateText(ctx, GenerateTextOptions{Model: model, Messages: pdcMessages(), MaxRetries: intPtr(0), ExperimentalDownload: d.fn})
		})
	}()
	dctx := d.wait(t)
	cancel(errors.New("cancelled"))
	if !<-settled {
		t.Fatal("generate text still pending after the caller aborted")
	}
	if err == nil {
		t.Fatal("expected a rejection")
	}
	if dctx.Value(pdcKey{}) != "caller" || dctx.Err() == nil {
		t.Fatalf("download ctx: caller value %v, err %v", dctx.Value(pdcKey{}), dctx.Err())
	}
	if modelCalls.Load() != 0 {
		t.Fatal("model was called")
	}
}

// TS: packages/ai/src/generate-text/prompt-download-cancellation.test.ts :: prompt attachment download cancellation > should cancel streamText downloads when the caller aborts
func TestTSPortCore10_PromptDownloadCancellation_StreamTextCallerAbort(t *testing.T) {
	d := newPDCDownload()
	var modelCalls atomic.Int32
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		modelCalls.Add(1)
		return nil, errors.New("must not be called")
	}}
	ctx, cancel := context.WithCancelCause(context.WithValue(context.Background(), pdcKey{}, "caller"))
	defer cancel(nil)
	res, err := StreamText(ctx, StreamTextOptions{Model: model, Messages: pdcMessages(), MaxRetries: intPtr(0), ExperimentalDownload: d.fn, OnError: tstoNoop})
	if err != nil {
		t.Fatal(err)
	}
	settled := make(chan bool, 1)
	go func() { settled <- pdcSettle(func() { _, _ = r58FullStreamParts(t, res) }) }()
	dctx := d.wait(t)
	cancel(errors.New("cancelled"))
	if !<-settled {
		t.Fatal("stream still pending after the caller aborted")
	}
	if dctx.Value(pdcKey{}) != "caller" || dctx.Err() == nil {
		t.Fatalf("download ctx: caller value %v, err %v", dctx.Value(pdcKey{}), dctx.Err())
	}
	if modelCalls.Load() != 0 {
		t.Fatal("model was called")
	}
}

// TS: packages/ai/src/generate-text/prompt-download-cancellation.test.ts :: prompt attachment download cancellation > should cancel downloads when the total timeout expires
func TestTSPortCore10_PromptDownloadCancellation_TotalTimeout(t *testing.T) {
	d := newPDCDownload()
	var modelCalls atomic.Int32
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		modelCalls.Add(1)
		return &types.GenerateResult{Text: "x", FinishReason: types.FinishReasonStop}, nil
	}}
	var err error
	settled := make(chan bool, 1)
	go func() {
		settled <- pdcSettle(func() {
			_, err = GenerateText(context.Background(), GenerateTextOptions{Model: model, Messages: pdcMessages(), MaxRetries: intPtr(0),
				Timeout: &TimeoutConfig{Total: tstoMs(100)}, ExperimentalDownload: d.fn})
		})
	}()
	dctx := d.wait(t)
	if !<-settled {
		t.Fatal("generate text still pending after the total timeout")
	}
	if err == nil {
		t.Fatal("expected a rejection")
	}
	if dctx.Err() == nil {
		t.Fatal("download ctx not cancelled")
	}
	if modelCalls.Load() != 0 {
		t.Fatal("model was called")
	}
}
