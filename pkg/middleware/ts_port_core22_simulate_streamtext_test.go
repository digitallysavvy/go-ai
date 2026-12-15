//go:build tsportred

package middleware_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/middleware/simulate-streaming-middleware.test.ts :: simulateStreamingMiddleware > should simulate streaming with text response
func TestTSPortCore22SimulateStreamingTextStreamText(t *testing.T) {
	// TS uses fake timers (system time 2025-01-01), so the snapshot's response timestamp is
	// 2025-01-01T00:00:00Z and all timings are 0. The Go mock supplies the same timestamp through the
	// generate result's response metadata (TS gets it from the mock model); timings are real in Go, so
	// only the presence of the performance object is checked. TS ids come from mockId (msg/id
	// prefixes); the text block id "0" is the middleware's own.
	ts := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	model := middleware.WrapLanguageModel(&testutil.MockLanguageModel{
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{
				Content:          []types.ContentPart{types.TextContent{Text: "This is a test response"}},
				FinishReason:     types.FinishReasonStop,
				RawFinishReason:  "stop",
				Usage:            *core22TestUsage(3),
				ResponseMetadata: &types.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: ts},
			}, nil
		},
	}, []*middleware.LanguageModelMiddleware{middleware.SimulateStreamingMiddleware()}, nil, nil)
	got, _ := core22Parts(t, model, "Test prompt")
	usage := "in=5(noCache=5,cacheRead=0,cacheWrite=0) out=10(text=10,reasoning=3) total=15"
	want := []string{
		"start:",
		"start-step warnings=0",
		"text-start:0",
		"text-delta:0:This is a test response",
		"text-end:0",
		fmt.Sprintf("finish-step stop/stop resp=id-0/mock-model-id/%d %s performance=true", ts.Unix(), usage),
		"finish stop/stop stoppedBy=model " + usage,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parts\n got  %q\n want %q", got, want)
	}
}
