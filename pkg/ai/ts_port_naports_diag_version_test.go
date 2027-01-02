package ai

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/telemetry/tracing-channel.test.ts :: telemetry tracing channel publisher > includes the SDK version with allowlisted context on every tracing span
func TestTSPortNaportsDiagnosticMessagesCarryVersionAndAllowlistedContext(t *testing.T) {
	snapshot := naportsSubscribe(t)

	weather := types.Tool{Name: "weather", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "sunny", nil
	}}
	usage := &types.Usage{}
	runtimeContext := func() map[string]interface{} {
		return map[string]interface{}{"requestId": "request-1", "accessToken": "secret-token"}
	}
	toolsContext := func() map[string]interface{} {
		return map[string]interface{}{"weather": map[string]interface{}{"tenantId": "tenant-1", "apiKey": "secret-key"}}
	}
	settings := func(withTools bool) *telemetry.Options {
		o := &telemetry.Options{IsEnabled: telemetry.Bool(true), IncludeRuntimeContext: map[string]bool{"requestId": true}}
		if withTools {
			o.IncludeToolsContext = map[string]map[string]bool{"weather": {"tenantId": true}}
		}
		return o
	}
	call := types.ToolCall{ID: "weather-call", ToolName: "weather", Arguments: map[string]interface{}{"city": "Berlin"}}

	// generateText with a tool call
	if _, err := GenerateText(context.Background(), GenerateTextOptions{
		Model: &testutil.MockLanguageModel{ToolSupport: true, DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, Usage: *usage, ToolCalls: []types.ToolCall{call}}, nil
		}},
		Prompt: "What is the weather?", Tools: []types.Tool{weather},
		RuntimeContext: runtimeContext(), ToolsContext: toolsContext(), Telemetry: settings(true),
	}); err != nil {
		t.Fatal(err)
	}

	// streamText with a tool call
	sr, err := StreamText(context.Background(), StreamTextOptions{
		Model: &testutil.MockLanguageModel{ToolSupport: true, DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			c := call
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &c},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, Usage: usage},
			}), nil
		}},
		Prompt: "What is the weather?", Tools: []types.Tool{weather},
		RuntimeContext: runtimeContext(), ToolsContext: toolsContext(), Telemetry: settings(true),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sr.ReadAll(); err != nil {
		t.Fatal(err)
	}

	rt := runtimeContext()
	embedModel := &testutil.MockEmbeddingModel{}
	if _, err := Embed(context.Background(), EmbedOptions{Model: embedModel, Input: "sunny day at the beach", RuntimeContext: rt, Telemetry: settings(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := EmbedMany(context.Background(), EmbedManyOptions{Model: embedModel, Inputs: []string{"sunny day at the beach", "rainy day in the city"}, RuntimeContext: rt, Telemetry: settings(false)}); err != nil {
		t.Fatal(err)
	}
	if _, err := Rerank(context.Background(), RerankOptions{
		Model: &testutil.MockRerankingModel{DoRerankFunc: func(context.Context, *provider.RerankOptions) (*types.RerankResult, error) {
			return &types.RerankResult{Ranking: []types.RerankItem{{Index: 0, RelevanceScore: 0.9}}}, nil
		}},
		Documents: []string{"sunny day at the beach"}, Query: "weather", RuntimeContext: rt, Telemetry: settings(false),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ExperimentalDecide(context.Background(), DecideOptions{
		Model: naportsDecideModel(), State: "Please refund me", Questions: naportsDecideQuestions(),
		RuntimeContext: rt, Telemetry: settings(false),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ExperimentalExtract(context.Background(), ExtractOptions{
		Model: naportsExtractModel(), State: "Invoice INV-2041", Fields: naportsExtractFields(),
		RuntimeContext: rt, Telemetry: settings(false),
	}); err != nil {
		t.Fatal(err)
	}

	all := snapshot()
	have := map[telemetry.DiagnosticEventType]int{}
	for _, m := range all {
		have[m.Type]++
	}
	for _, want := range []telemetry.DiagnosticEventType{
		telemetry.DiagnosticEventOnStart, telemetry.DiagnosticEventOnStepStart, telemetry.DiagnosticEventOnLanguageModelCallStart,
		telemetry.DiagnosticEventOnToolExecutionStart, telemetry.DiagnosticEventOnEmbedStart, telemetry.DiagnosticEventOnRerankStart,
		telemetry.DiagnosticEventOnDecideStart, telemetry.DiagnosticEventOnExtractStart,
	} {
		if have[want] == 0 {
			t.Errorf("no %s message published (have %v)", want, naportsTypes(all))
		}
	}
	if have[telemetry.DiagnosticEventOnStart] < 2 {
		t.Errorf("onStart messages = %d, want generateText and streamText", have[telemetry.DiagnosticEventOnStart])
	}

	// The version is on every message and on the event the message carries.
	for _, m := range all {
		if m.AIVersion != sdkversion.Version {
			t.Errorf("%s message AIVersion = %q, want %q", m.Type, m.AIVersion, sdkversion.Version)
		}
		if f, ok := naportsField(m.Event, "AIVersion"); ok {
			if f.String() != sdkversion.Version {
				t.Errorf("%s event AIVersion = %q, want %q", m.Type, f.String(), sdkversion.Version)
			}
		}
	}

	// Runtime context: only the allowlisted key, on the start event of every
	// operation (Go publishes generateText, streamText, embed, embedMany and
	// rerank starts as onStart with the operation id; decide and extract have
	// their own start events).
	opOf := func(m naportsPublished) string {
		f, ok := naportsField(m.Event, "OperationType")
		if !ok {
			return ""
		}
		return f.String()
	}
	wantOps := map[string]bool{"ai.generateText": false, "ai.streamText": false, "ai.embed": false, "ai.embedMany": false, "ai.rerank": false}
	var starts []naportsPublished
	for _, m := range naportsOfType(all, telemetry.DiagnosticEventOnStart) {
		if _, ok := wantOps[opOf(m)]; ok {
			wantOps[opOf(m)] = true
			starts = append(starts, m)
		}
	}
	for op, seen := range wantOps {
		if !seen {
			t.Errorf("no onStart message for %s", op)
		}
	}
	starts = append(starts, naportsOfType(all, telemetry.DiagnosticEventOnDecideStart, telemetry.DiagnosticEventOnExtractStart)...)
	for _, m := range starts {
		f, ok := naportsField(m.Event, "RuntimeContext")
		if !ok {
			t.Errorf("%s event %T has no RuntimeContext", m.Type, m.Event)
			continue
		}
		if got := f.Interface(); !reflect.DeepEqual(got, map[string]interface{}{"requestId": "request-1"}) {
			t.Errorf("%s (%s) runtime context = %#v, want only requestId", m.Type, opOf(m), got)
		}
	}
	// Tools context on the two text starts, and toolContext on each execution.
	for _, m := range starts {
		if op := opOf(m); op != "ai.generateText" && op != "ai.streamText" {
			continue
		}
		f, ok := naportsField(m.Event, "ToolsContext")
		if !ok {
			t.Fatalf("onStart event %T has no ToolsContext", m.Event)
		}
		if got := f.Interface(); !reflect.DeepEqual(got, map[string]interface{}{"weather": map[string]interface{}{"tenantId": "tenant-1"}}) {
			t.Errorf("%s tools context = %#v, want only weather.tenantId", opOf(m), got)
		}
	}
	var toolContexts []interface{}
	for _, m := range naportsOfType(all, telemetry.DiagnosticEventOnToolExecutionStart) {
		f, _ := naportsField(m.Event, "ToolContext")
		toolContexts = append(toolContexts, f.Interface())
	}
	if want := []interface{}{map[string]interface{}{"tenantId": "tenant-1"}, map[string]interface{}{"tenantId": "tenant-1"}}; !reflect.DeepEqual(toolContexts, want) {
		t.Errorf("tool execution contexts = %#v, want %#v", toolContexts, want)
	}
	// Nothing the allowlists leave out is in any telemetry message. The embed
	// and rerank callback events (ai.Embed*, ai.Rerank* event types) are
	// checked by the tsportred test in ts_port_naports_diag_red_test.go.
	for _, m := range all {
		if strings.HasPrefix(fmt.Sprintf("%T", m.Event), "ai.") {
			continue
		}
		for _, frag := range []string{"secret-token", "secret-key", "accessToken", "apiKey"} {
			if strings.Contains(m.Walked, frag) {
				t.Errorf("%s message holds %q:\n%s", m.Type, frag, m.Walked)
			}
		}
	}
}
