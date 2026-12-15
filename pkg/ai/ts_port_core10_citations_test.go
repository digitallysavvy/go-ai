package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// citations.test.ts, with the TS fixtures (two citations: a URL source with
// offsets 0..6 and a document source with provider metadata and cited text).

func tsCitations() []types.Citation {
	zero, six := 0, 6
	return []types.Citation{
		{Source: types.SourceContent{SourceType: "url", ID: "cited", URL: "https://example.com/cited", Title: "Cited reference"}, StartIndex: &zero, EndIndex: &six},
		{Source: types.SourceContent{SourceType: "document", ID: "document", MediaType: "application/pdf", Title: "Report", Filename: "report.pdf",
			ProviderMetadata: json.RawMessage(`{"anthropic":{"start_page_number":1,"end_page_number":2}}`)}, CitedText: "Supporting passage"},
	}
}

// tsJSONEqual compares two values by their JSON meaning: provider metadata is
// raw JSON, so key order is not significant (TS compares parsed objects).
func tsJSONEqual(a, b interface{}) bool {
	norm := func(v interface{}) interface{} {
		raw, _ := json.Marshal(v)
		var out interface{}
		_ = json.Unmarshal(raw, &out)
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

func tsRetrievedSource() types.SourceContent {
	return types.SourceContent{SourceType: "url", ID: "retrieved", URL: "https://example.com/retrieved"}
}

func tsCitationTextPart(t *testing.T, content []types.ContentPart) types.TextContent {
	t.Helper()
	for _, p := range content {
		switch tc := p.(type) {
		case types.TextContent:
			return tc
		case *types.TextContent:
			return *tc
		}
	}
	t.Fatalf("no text part in %#v", content)
	return types.TextContent{}
}

func tsUITextPart(t *testing.T, msg UIMessage) TextUIPart {
	t.Helper()
	for _, p := range msg.Parts {
		switch tp := p.(type) {
		case TextUIPart:
			return tp
		case *TextUIPart:
			return *tp
		}
	}
	t.Fatalf("no text part in %#v", msg.Parts)
	return TextUIPart{}
}

func tsCitationStreamModel(chunks []provider.StreamChunk) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream(chunks), nil
	}}
}

// tsLastUIMessage reads the UI message stream of a result into snapshots and
// returns the last one (TS readUIMessageStream + .at(-1)).
func tsLastUIMessage(t *testing.T, res *StreamTextResult) UIMessage {
	t.Helper()
	ch, errs := res.ToUIMessageStream(context.Background())
	msgs, readErrs := ReadUIMessages(context.Background(), ReadUIMessagesOptions{Stream: ch})
	var last UIMessage
	n := 0
	for m := range msgs {
		last = m
		n++
	}
	if err := <-readErrs; err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no UI messages")
	}
	return last
}

// TS: packages/ai/src/generate-text/citations.test.ts :: citations > preserves citations when simulating streaming for text %j
func TestTSPortCore10_Citations_SimulatedStreamingPreservesCitations(t *testing.T) {
	for _, text := range []string{"Answer", ""} {
		t.Run("text="+text, func(t *testing.T) {
			base := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
				return &types.GenerateResult{FinishReason: types.FinishReasonStop,
					Content: []types.ContentPart{types.TextContent{Text: text, Citations: tsCitations()}}}, nil
			}}
			model := WrapLanguageModel(base, []*LanguageModelMiddleware{SimulateStreamingMiddleware()}, nil, nil)
			res, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "Question"})
			if err != nil {
				t.Fatal(err)
			}
			if err := res.ConsumeStream(); err != nil {
				t.Fatal(err)
			}
			got := tsCitationTextPart(t, res.Content())
			if got.Text != text || !tsJSONEqual(got.Citations, tsCitations()) {
				t.Fatalf("text part = %#v", got)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/citations.test.ts :: citations > preserves citations on generated text independently of retrieved sources
func TestTSPortCore10_Citations_GeneratedTextIndependentOfRetrievedSources(t *testing.T) {
	model := &testutil.MockLanguageModel{DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
		return &types.GenerateResult{FinishReason: types.FinishReasonStop,
			Content: []types.ContentPart{tsRetrievedSource(), types.TextContent{Text: "Answer", Citations: tsCitations()}}}, nil
	}}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "Question"})
	if err != nil {
		t.Fatal(err)
	}
	got := tsCitationTextPart(t, res.Content)
	if got.Text != "Answer" || !tsJSONEqual(got.Citations, tsCitations()) {
		t.Fatalf("text part = %#v", got)
	}
	if !reflect.DeepEqual(res.Sources, []types.SourceContent{tsRetrievedSource()}) {
		t.Fatalf("sources = %#v", res.Sources)
	}
}

// TS: packages/ai/src/generate-text/citations.test.ts :: citations > preserves text-end citations in core results and validated UI messages
func TestTSPortCore10_Citations_TextEndInCoreResultsAndValidatedUIMessages(t *testing.T) {
	src := tsRetrievedSource()
	res, err := StreamText(context.Background(), StreamTextOptions{Prompt: "Question", Model: tsCitationStreamModel([]provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		{Type: provider.ChunkTypeSource, SourceContent: &src},
		{Type: provider.ChunkTypeTextStart, ID: "text"},
		{Type: provider.ChunkTypeText, ID: "text", Text: "Answer"},
		{Type: provider.ChunkTypeTextEnd, ID: "text", Citations: tsCitations()},
		{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
	})})
	if err != nil {
		t.Fatal(err)
	}
	final := tsLastUIMessage(t, res)
	if tp := tsUITextPart(t, final); tp.Text != "Answer" || !tsJSONEqual(tp.Citations, tsCitations()) {
		t.Fatalf("UI text part = %#v", tp)
	}
	if tp := tsCitationTextPart(t, res.Content()); tp.Text != "Answer" || !tsJSONEqual(tp.Citations, tsCitations()) {
		t.Fatalf("content text part = %#v", tp)
	}
	if !reflect.DeepEqual(res.Sources(), []types.SourceContent{src}) {
		t.Fatalf("sources = %#v", res.Sources())
	}
	validated, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: []UIMessage{final}})
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, _ := json.Marshal([]UIMessage{final})
	gotJSON, _ := json.Marshal(validated)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("validated = %s\nwant      %s", gotJSON, wantJSON)
	}
	// Output citations are presentation data: a follow-up sends the text,
	// without injecting normalized references into the prompt.
	model, err := ConvertToModelMessages(context.Background(), []UIMessage{final})
	if err != nil {
		t.Fatal(err)
	}
	if len(model) != 1 || model[0].Role != types.RoleAssistant || len(model[0].Content) != 1 {
		t.Fatalf("model messages = %#v", model)
	}
	if tc, ok := model[0].Content[0].(types.TextContent); !ok || tc.Text != "Answer" {
		t.Fatalf("model content = %#v", model[0].Content)
	}
}

// TS: packages/ai/src/generate-text/citations.test.ts :: citations > rejects malformed citations in persisted UI messages
func TestTSPortCore10_Citations_RejectsMalformedPersistedCitations(t *testing.T) {
	messages := []interface{}{map[string]interface{}{
		"id": "message", "role": "assistant",
		"parts": []interface{}{map[string]interface{}{
			"type": "text", "text": "Answer",
			"citations": []interface{}{map[string]interface{}{
				"source": map[string]interface{}{"type": "source", "sourceType": "url", "id": "citation"},
			}},
		}},
	}}
	if _, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: messages}); err == nil {
		t.Fatal("expected a validation error for a url citation without a url")
	}
}

// TS: packages/ai/src/generate-text/citations.test.ts :: citations > preserves repeated citations, Unicode offsets, and URL %s through streaming and persistence
func TestTSPortCore10_Citations_RepeatedCitationsUnicodeOffsetsAndURLs(t *testing.T) {
	for _, url := range []string{
		"https://example.com/report.pdf?version=2026-10-01#page=12",
		"https://example.com/article?oldid=42#:~:text=caf%C3%A9",
	} {
		t.Run(url, func(t *testing.T) {
			text := "🧪 café — 東京 café"
			// Offsets are the provider's code point offsets; the SDK keeps
			// them as supplied.
			two, six, twelve, sixteen := 2, 6, 12, 16
			src := types.SourceContent{SourceType: "url", ID: url, URL: url}
			textCitations := []types.Citation{
				{Source: src, StartIndex: &two, EndIndex: &six, CitedText: "café"},
				{Source: src, StartIndex: &twelve, EndIndex: &sixteen, CitedText: "café"},
			}
			res, err := StreamText(context.Background(), StreamTextOptions{Prompt: "Question", Model: tsCitationStreamModel([]provider.StreamChunk{
				{Type: provider.ChunkTypeStreamStart},
				{Type: provider.ChunkTypeTextStart, ID: "text"},
				{Type: provider.ChunkTypeText, ID: "text", Text: "🧪 café — "},
				{Type: provider.ChunkTypeText, ID: "text", Text: "東京 café"},
				{Type: provider.ChunkTypeTextEnd, ID: "text", Citations: textCitations},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
			})})
			if err != nil {
				t.Fatal(err)
			}
			final := tsLastUIMessage(t, res)
			if tp := tsCitationTextPart(t, res.Content()); tp.Text != text || !tsJSONEqual(tp.Citations, textCitations) {
				t.Fatalf("content text part = %#v", tp)
			}
			raw, err := json.Marshal([]UIMessage{final})
			if err != nil {
				t.Fatal(err)
			}
			persisted, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: json.RawMessage(raw)})
			if err != nil {
				t.Fatal(err)
			}
			if tp := tsUITextPart(t, persisted[0]); tp.Text != text || !tsJSONEqual(tp.Citations, textCitations) {
				t.Fatalf("persisted text part = %#v", tp)
			}
		})
	}
}
