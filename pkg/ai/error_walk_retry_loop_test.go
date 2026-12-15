package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// The retry loop in pkg/internal/retry reads the model error through the
// bounded errwalk (it used unbounded errors.Is / errors.As: a cyclic error with
// a context cancelled during the call never returned from GenerateText).

// The context is cancelled while the model call fails with the error: the retry
// loop then asks whether the error is an abort.
func TestErrorWalkRetryLoopCancelledContext(t *testing.T) {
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
