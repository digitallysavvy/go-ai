package google

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS google-file-inspection.test.ts 'serializes GenerateContent $name': every
// metadata case x data kind x (user part | tool result) in the generateContent
// request body (the Go port covered only the Interactions twin plus the PDF
// case over HTTP).
// TS: packages/google/src/google-file-inspection.test.ts :: file inspection in tool results: %s > $name > serializes GenerateContent $name
func TestR100provg4GenerateContentFileInspectionSerializes(t *testing.T) {
	type metaCase struct {
		name, mediaType string
		metadata        map[string]interface{}
	}
	m := func(kv ...interface{}) map[string]interface{} {
		out := map[string]interface{}{}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	cases := []metaCase{
		{"PDF pages", "application/pdf", m("mediaResolution", m("level", "MEDIA_RESOLUTION_HIGH"), "documentMetadata", m("startPage", 3, "endPage", 4))},
		{"Word text layers", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", m("documentMetadata", m("startPage", 2, "endPage", 3, "contentLayers", []interface{}{"PAGE_TEXT"}))},
		{"PowerPoint visual layers", "application/vnd.openxmlformats-officedocument.presentationml.presentation", m("documentMetadata", m("startPage", 4, "endPage", 5, "contentLayers", []interface{}{"PAGE_IMAGE"}))},
		{"spreadsheet cells and formulas", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", m("spreadsheetMetadata", m("sheetIndex", 3, "visibleCells", "A1:C5", "contentLayers", []interface{}{"DATA", "FORMULAS"}))},
		{"OpenDocument sheet rendering", "application/vnd.oasis.opendocument.spreadsheet", m("spreadsheetMetadata", m("sheetIndex", 1, "visibleCells", "B5", "contentLayers", []interface{}{"VISUAL"}))},
		{"video frames", "video/mp4", m("videoMetadata", m("startOffset", "10s", "endOffset", "20s", "fps", 2, "contentLayers", []interface{}{"FRAMES"}))},
		{"audio clip starting at zero", "audio/mpeg", m("audioMetadata", m("startOffset", "0s", "endOffset", "30.5s"))},
	}
	type dataCase struct {
		name   string
		data   types.FileData
		inline bool
	}
	dataCases := []dataCase{
		{"bytes", types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}}, true},
		{"base64", types.FileData{Type: types.FileDataTypeData, DataString: "AQID"}, true},
		{"uploaded URL", types.FileData{Type: types.FileDataTypeURL, URL: portprovgInspectionURI}, false},
		{"provider reference", types.FileData{Type: types.FileDataTypeReference, Reference: types.ProviderReference{"google": portprovgInspectionURI}}, false},
	}
	toJSON := func(v interface{}) interface{} {
		b, _ := json.Marshal(v)
		var out interface{}
		_ = json.Unmarshal(b, &out)
		return out
	}
	for _, toolResult := range []bool{false, true} {
		for _, dc := range dataCases {
			for _, c := range cases {
				name := c.name + "/" + dc.name
				if toolResult {
					name = "tool result/" + name
				}
				t.Run(name, func(t *testing.T) {
					var body map[string]interface{}
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						b, _ := io.ReadAll(r.Body)
						_ = json.Unmarshal(b, &body)
						w.Header().Set("Content-Type", "application/json")
						_, _ = w.Write([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`))
					}))
					defer srv.Close()
					model, err := New(Config{APIKey: "k", BaseURL: srv.URL + "/v1beta"}).LanguageModel("gemini-4-hydrogen")
					if err != nil {
						t.Fatal(err)
					}
					opts := map[string]interface{}{"google": c.metadata}
					var msg types.Message
					if toolResult {
						msg = types.Message{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
							ToolCallID: "call-1", ToolName: "view_file",
							Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
								types.FileContentBlock{FileData: dc.data, MediaType: c.mediaType, ProviderOptions: opts},
							}},
						}}}
					} else {
						msg = types.Message{Role: types.RoleUser, Content: []types.ContentPart{
							types.FileContent{FileData: dc.data, MediaType: c.mediaType, ProviderOptions: opts},
						}}
					}
					if _, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{msg}}}); err != nil {
						t.Fatal(err)
					}
					want := map[string]interface{}{}
					if dc.inline {
						want["inlineData"] = map[string]interface{}{"mimeType": c.mediaType, "data": "AQID"}
					} else {
						want["fileData"] = map[string]interface{}{"mimeType": c.mediaType, "fileUri": portprovgInspectionURI}
					}
					for k, v := range c.metadata {
						want[k] = v
					}
					contents, _ := body["contents"].([]interface{})
					if len(contents) == 0 {
						t.Fatalf("body = %v", body)
					}
					parts, _ := contents[0].(map[string]interface{})["parts"].([]interface{})
					if len(parts) == 0 {
						t.Fatalf("contents = %v", contents)
					}
					var wantPart interface{} = want
					if toolResult {
						wantPart = map[string]interface{}{"functionResponse": map[string]interface{}{
							"id": "call-1", "name": "view_file",
							"response": map[string]interface{}{"name": "view_file", "content": "Tool executed successfully."},
							"parts":    []interface{}{want},
						}}
					}
					if !reflect.DeepEqual(parts[0], toJSON(wantPart)) {
						t.Fatalf("part = %v\nwant = %v", parts[0], toJSON(wantPart))
					}
				})
			}
		}
	}
}

func r100provg4Level(r types.ReasoningLevel) *types.ReasoningLevel { return &r }

// TS google-language-model.test.ts it.each over Gemini 4 model ids: the
// -001 revision ids and the Neon max/minimal rows were not in the Go table.
func TestR100provg4Gemini4ThinkingLevelRows(t *testing.T) {
	cases := []struct {
		model     string
		reasoning types.ReasoningLevel
		want      string
	}{
		{"gemini-4-hydrogen-001", types.ReasoningXHigh, "xhigh"},
		{"models/gemini-4-hydrogen-001", types.ReasoningXHigh, "xhigh"},
		{"gemini-4-neon", types.ReasoningMax, "xhigh"},
		{"gemini-4-neon", types.ReasoningMinimal, "low"},
	}
	for _, tc := range cases {
		t.Run(tc.model+"/"+string(tc.reasoning), func(t *testing.T) {
			server, body := portprovgServer(t, portprovgGenerateResponse)
			model := NewLanguageModel(New(Config{APIKey: "k", BaseURL: server.URL}), tc.model)
			if _, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Reasoning: r100provg4Level(tc.reasoning)}); err != nil {
				t.Fatal(err)
			}
			gc, _ := (*body)["generationConfig"].(map[string]interface{})
			tcfg, _ := gc["thinkingConfig"].(map[string]interface{})
			if tcfg["thinkingLevel"] != tc.want {
				t.Fatalf("thinkingLevel = %v, want %s", tcfg["thinkingLevel"], tc.want)
			}
		})
	}
}

// TS google-interactions-language-model.test.ts 'passes the xhigh thinking
// level for %s' (hydrogen, hydrogen-001, neon) asserts model, level and no
// warnings; 'emits thinking_level and thinking_summaries' asserts both keys.
func TestR100provg4InteractionsXHighOptionRows(t *testing.T) {
	for _, id := range []string{"gemini-4-hydrogen", "gemini-4-hydrogen-001", "gemini-4-neon"} {
		t.Run(id, func(t *testing.T) {
			server, body := portprovgServer(t, portprovgInteractionResponse)
			model := NewInteractionsLanguageModel(New(Config{APIKey: "k", BaseURL: server.URL}), id)
			res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
				Prompt:          types.Prompt{Text: "hi"},
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"thinkingLevel": "xhigh"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			gc, _ := (*body)["generation_config"].(map[string]interface{})
			if (*body)["model"] != id || gc["thinking_level"] != "xhigh" || len(res.Warnings) != 0 {
				t.Fatalf("body %v warnings %v", *body, res.Warnings)
			}
		})
	}
	t.Run("thinking_summaries", func(t *testing.T) {
		server, body := portprovgServer(t, portprovgInteractionResponse)
		model := NewInteractionsLanguageModel(New(Config{APIKey: "k", BaseURL: server.URL}), ModelGemini25Flash)
		res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			Reasoning:       r100provg4Level(types.ReasoningXHigh),
			ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"thinkingLevel": "high", "thinkingSummaries": "auto"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		gc, _ := (*body)["generation_config"].(map[string]interface{})
		if gc["thinking_level"] != "high" || gc["thinking_summaries"] != "auto" || len(res.Warnings) != 0 {
			t.Fatalf("body %v warnings %v", *body, res.Warnings)
		}
	})
}

// TS 'emits a warning listing every dropped generation-config field when an
// agent is set': one "other" warning names all seven fields and the request
// has no generation_config.
func TestR100provg4InteractionsAgentWarningListsEveryField(t *testing.T) {
	server, body := portprovgServer(t, portprovgInteractionResponse)
	model, err := New(Config{APIKey: "k", BaseURL: server.URL}).InteractionsAgent(InteractionsAgentDeepResearch)
	if err != nil {
		t.Fatal(err)
	}
	temp, topP, pen := 0.5, 0.9, 0.5
	topK := 10
	res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:           types.Prompt{Text: "hi"},
		Temperature:      &temp,
		TopP:             &topP,
		TopK:             &topK,
		FrequencyPenalty: &pen,
		PresencePenalty:  &pen,
		Reasoning:        r100provg4Level(types.ReasoningHigh),
		ProviderOptions:  map[string]interface{}{"google": map[string]interface{}{"thinkingLevel": "high"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := (*body)["generation_config"]; has {
		t.Fatalf("generation_config sent: %v", *body)
	}
	var found bool
	for _, w := range res.Warnings {
		all := w.Type == "other"
		for _, f := range []string{"temperature", "topP", "topK", "frequencyPenalty", "presencePenalty", "reasoning", "thinkingLevel"} {
			all = all && strings.Contains(w.Message, f)
		}
		found = found || all
	}
	if !found {
		t.Fatalf("warnings = %+v", res.Warnings)
	}
}

// TS 'completes each segment on generationComplete and finishes once server
// VAD ended the speech at the end of the audio' asserts the whole part
// sequence (stream-start, delta+final per segment, finish with no segments,
// language or duration), not only the finals and the text.
func TestR100provg4LiveSegmentPartSequence(t *testing.T) {
	l := portprovgStartLive(t, nil, 0)
	l.pushAudio(5)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"0.280s"}}`)
	l.send(`{"serverContent":{"inputTranscription":{"text":"It was delivered into Earth orbit"}}}`)
	l.send(`{"serverContent":{"generationComplete":true}}`)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"2s"}}`)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_START","audioOffset":"3s"}}`)
	time.Sleep(50 * time.Millisecond)
	l.closeAudio("audioStreamEnd")
	l.send(`{"serverContent":{"inputTranscription":{"text":"on October 18th, 1989."}}}`)
	l.send(`{"serverContent":{"generationComplete":true}}`)
	l.send(`{"voiceActivity":{"type":"ACTIVITY_END","audioOffset":"5s"}}`)
	finish := l.finish()
	l.partsMu.Lock()
	defer l.partsMu.Unlock()
	var seq []string
	for _, p := range l.parts {
		switch p.Type {
		case provider.TranscriptionStreamPartTypeDelta:
			seq = append(seq, p.Type+":"+p.ID+":"+p.Delta)
		case provider.TranscriptionStreamPartTypeFinal:
			seq = append(seq, p.Type+":"+p.ID+":"+p.Text)
		default:
			seq = append(seq, p.Type)
		}
	}
	want := []string{
		"stream-start",
		"transcript-delta:google-segment-0:It was delivered into Earth orbit",
		"transcript-final:google-segment-0:It was delivered into Earth orbit",
		"transcript-delta:google-segment-1:on October 18th, 1989.",
		"transcript-final:google-segment-1:on October 18th, 1989.",
		"finish",
	}
	if !reflect.DeepEqual(seq, want) {
		t.Fatalf("parts = %v", seq)
	}
	if len(l.parts[0].Warnings) != 0 || len(finish.Segments) != 0 || finish.Language != "" || finish.DurationInSeconds != nil {
		t.Fatalf("stream-start %+v finish %+v", l.parts[0], finish)
	}
}

// TS 'keeps credentials in the doStream request' (google-interactions-
// language-model.test.ts): the streamed request body keeps the MCP header too.
func TestR100provg4InteractionsStreamKeepsMCPCredentials(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		writeSSE(w, `{"event_type":"interaction.completed","interaction":{"id":"v1","status":"completed","usage":{"total_tokens":1}}}`)
	}))
	defer server.Close()
	model := NewInteractionsLanguageModel(New(Config{APIKey: "k", BaseURL: server.URL}), ModelGemini25Flash)
	s, err := model.DoStream(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Text: "hi"},
		Tools:  []types.Tool{MCPServerTool(map[string]interface{}{"name": "local-mcp", "url": "https://example.com/mcp", "headers": map[string]string{"Authorization": "Bearer test-secret"}, "allowedTools": []string{"getWeather"}})},
	})
	if err != nil {
		t.Fatal(err)
	}
	drainAll(t, s)
	var got struct {
		Tools []map[string]interface{} `json:"tools"`
	}
	if err := json.Unmarshal(body, &got); err != nil || len(got.Tools) != 1 {
		t.Fatalf("body = %s err = %v", body, err)
	}
	h, _ := got.Tools[0]["headers"].(map[string]interface{})
	if got.Tools[0]["type"] != "mcp_server" || h["Authorization"] != "Bearer test-secret" {
		t.Fatalf("tool = %v", got.Tools[0])
	}
}
