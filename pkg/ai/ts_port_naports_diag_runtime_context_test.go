package ai

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Same TS case as TestTSPortNaportsDiagnosticMessagesCarryVersionAndAllowlistedContext
// (includes the SDK version with allowlisted context on every tracing span),
// for the messages of embed, embedMany and rerank: every message a subscriber
// receives holds only the allowlisted runtime context keys.
func TestTSPortNaportsDiagnosticMessagesRuntimeContextAllowlist(t *testing.T) {
	snapshot := naportsSubscribe(t)
	rt := map[string]interface{}{"requestId": "request-1", "accessToken": "secret-token"}
	settings := &telemetry.Options{IsEnabled: telemetry.Bool(true), IncludeRuntimeContext: map[string]bool{"requestId": true}}
	embedModel := &testutil.MockEmbeddingModel{}
	if _, err := Embed(context.Background(), EmbedOptions{Model: embedModel, Input: "sunny day at the beach", RuntimeContext: rt, Telemetry: settings}); err != nil {
		t.Fatal(err)
	}
	if _, err := EmbedMany(context.Background(), EmbedManyOptions{Model: embedModel, Inputs: []string{"a", "b"}, RuntimeContext: rt, Telemetry: settings}); err != nil {
		t.Fatal(err)
	}
	if _, err := Rerank(context.Background(), RerankOptions{
		Model: &testutil.MockRerankingModel{DoRerankFunc: func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
			return &types.RerankResult{Ranking: []types.RerankItem{{Index: 0, RelevanceScore: 0.9}}}, nil
		}},
		Documents: []string{"sunny day at the beach"}, Query: "weather", RuntimeContext: rt, Telemetry: settings,
	}); err != nil {
		t.Fatal(err)
	}
	msgs := snapshot()
	if len(msgs) == 0 {
		t.Fatal("no diagnostic message published")
	}
	for _, m := range msgs {
		if strings.Contains(m.Walked, "secret-token") || strings.Contains(m.Walked, "accessToken") {
			t.Errorf("%s message (%T) holds the non-allowlisted runtime context key", m.Type, m.Event)
		}
		if f, ok := naportsField(m.Event, "RuntimeContext"); ok {
			if got, _ := f.Interface().(map[string]interface{}); len(got) > 0 && !reflect.DeepEqual(got, map[string]interface{}{"requestId": "request-1"}) {
				t.Errorf("%s message (%T) runtime context = %#v, want only requestId", m.Type, m.Event, got)
			}
		}
	}
}
