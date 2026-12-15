//go:build tsportred

package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Red (core-17, MEDIUM, change request to the platform owner): the retry loop
// in pkg/internal/retry (retry.go:100 errors.Is(err, context.Canceled /
// DeadlineExceeded) when the context is done; also :222, :302-326 IsRetryable,
// :384) walks the model error without a bound, so a cyclic error with a
// cancelled context never returns from GenerateText (a joined cycle
// overflows the stack). Fix: use errwalk.IsWithin(err, ..., errwalk.AbortDepth)
// / errwalk.As in retry.go. Move this test into error_walk_paths_test.go when
// fixed.

// The context is cancelled while the model call fails with the error: the retry
// loop then asks whether the error is an abort.
func TestErrorWalkRedRetryLoopCancelledContext(t *testing.T) {
	for _, tc := range errorWalkAllShapes() {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				cancel()
				return nil, err
			}}
			var gotErr error
			abortCauseWatchdog(t, "GenerateText", func() {
				_, gotErr = GenerateText(ctx, GenerateTextOptions{Model: model, Prompt: "hi"})
			})
			if gotErr == nil {
				t.Fatal("GenerateText did not fail")
			}
		})
	}
}
