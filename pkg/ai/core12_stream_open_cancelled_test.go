package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS retryWithExponentialBackoff calls the model once even when the signal is
// already aborted: a stream or an abort error comes back as is, the first
// non-retryable error is rethrown unwrapped, and a retryable one waits in
// delay(), which rejects with the abort error.
func TestCore12StreamOpenOnCancelledContextMakesOneAttempt(t *testing.T) {
	notRetryable := providererrors.NewProviderError("mock", 400, "", "bad request", nil)
	retryable := providererrors.NewProviderError("mock", 503, "", "unavailable", nil)
	yes := true
	retryable.Retryable = &yes
	if !isGatewayCallRetryable(retryable) || isGatewayCallRetryable(notRetryable) {
		t.Fatal("test errors are not classified as intended")
	}
	stream := testutil.NewMockTextStream(nil)
	for _, tc := range []struct {
		name       string
		stream     provider.TextStream
		err        error
		wantStream bool
		wantErr    error
	}{
		{"stream", stream, nil, true, nil},
		{"abort error", nil, context.Canceled, false, context.Canceled},
		{"not retryable", nil, notRetryable, false, notRetryable},
		{"retryable", nil, retryable, false, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			calls := 0
			call := func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				calls++
				return tc.stream, tc.err
			}
			got, err := doStreamWithGatewayRetryEachRaw(ctx, &testutil.MockLanguageModel{}, &provider.GenerateOptions{}, nil, nil, call)
			if calls != 1 {
				t.Errorf("model calls = %d, want 1", calls)
			}
			if (got != nil) != tc.wantStream {
				t.Errorf("stream = %v, want stream %v", got, tc.wantStream)
			}
			if tc.wantErr == nil && err != nil || tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.name == "retryable" && errors.Is(err, retryable) {
				t.Errorf("err = %v, want the abort error, not the retryable model error", err)
			}
		})
	}
}
