package ai

import (
	"context"
	"errors"
	"sync"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type startErrorCapture struct {
	telemetry.NoopTelemetryIntegration
	mu     sync.Mutex
	starts []telemetry.TelemetryStartEvent
	errs   []telemetry.TelemetryErrorEvent
}

func (c *startErrorCapture) OnStart(ctx context.Context, e telemetry.TelemetryStartEvent) context.Context {
	c.mu.Lock()
	c.starts = append(c.starts, e)
	c.mu.Unlock()
	return ctx
}

func (c *startErrorCapture) OnError(_ context.Context, e telemetry.TelemetryErrorEvent) {
	c.mu.Lock()
	c.errs = append(c.errs, e)
	c.mu.Unlock()
}

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > error handling > should emit a correlated start and error when inline audio conversion fails
func TestTranscribeInlineAudioConversionFailureIsInvalidDataContentError(t *testing.T) {
	t.Parallel()
	capture := &startErrorCapture{}
	_, err := Transcribe(context.Background(), TranscribeOptions{
		Model:       &testutil.MockTranscriptionModel{},
		AudioBase64: "not-valid-base64!",
		Telemetry:   &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{capture}},
	})
	var invalid *InvalidDataContentError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %T %v, want *InvalidDataContentError", err, err)
	}
	if invalid.Error() != "Invalid data content. Content string is not a base64-encoded media." || invalid.Content != "not-valid-base64!" || invalid.Cause == nil {
		t.Fatalf("InvalidDataContentError = %+v", invalid)
	}
	// The v0.5.2 type stays reachable for errors.As.
	var argErr *providererrors.InvalidArgumentError
	if !errors.As(err, &argErr) || argErr.Field != "audio" {
		t.Fatalf("errors.As InvalidArgumentError = %v", argErr)
	}
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if len(capture.starts) != 1 || capture.starts[0].OperationType != "ai.transcribe" || capture.starts[0].CallID == "" ||
		capture.starts[0].AudioByteLength != nil || capture.starts[0].AudioMediaType != "" {
		t.Fatalf("starts = %+v", capture.starts)
	}
	if len(capture.errs) != 1 || capture.errs[0].CallID != capture.starts[0].CallID {
		t.Fatalf("errors = %+v, want one error with the start's call id", capture.errs)
	}
	if !errors.As(capture.errs[0].Error, &invalid) {
		t.Fatalf("telemetry error = %T %v, want *InvalidDataContentError", capture.errs[0].Error, capture.errs[0].Error)
	}
}
