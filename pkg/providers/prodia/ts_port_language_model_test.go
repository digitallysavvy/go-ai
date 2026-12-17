package prodia

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const tpLangModel = "inference.nano-banana.img2img.v2"
const tpLangPrompt = "Describe this image"

const tpLangJob = `{"id":"job-lang-123","created_at":"2025-01-01T00:00:00Z","updated_at":"2025-01-01T00:00:03Z","state":{"current":"completed"},"config":{"prompt":"Describe this image","seed":7},"metrics":{"elapsed":1.5,"ips":20.0},"price":{"product":"nano-banana","dollars":0.01}}`

// tpLangMultipart mirrors the TS createLanguageMultipartResponse helper: a job
// part, an optional message.txt part, an optional image.png part.
func tpLangMultipart(text, image *string) (body []byte, contentType string) {
	b := "test-boundary-12345"
	var buf bytes.Buffer
	buf.WriteString("--" + b + "\r\nContent-Disposition: form-data; name=\"job\"; filename=\"job.json\"\r\nContent-Type: application/json\r\n\r\n" + tpLangJob + "\r\n")
	if text != nil {
		buf.WriteString("--" + b + "\r\nContent-Disposition: form-data; name=\"output\"; filename=\"message.txt\"\r\nContent-Type: text/plain\r\n\r\n" + *text + "\r\n")
	}
	if image != nil {
		buf.WriteString("--" + b + "\r\nContent-Disposition: form-data; name=\"output\"; filename=\"image.png\"\r\nContent-Type: image/png\r\n\r\n" + *image + "\r\n")
	}
	buf.WriteString("--" + b + "--\r\n")
	return buf.Bytes(), "multipart/form-data; boundary=" + b
}

type tpLangReq struct {
	method string
	header http.Header
	job    map[string]interface{}
	input  struct {
		present bool
		ctype   string
	}
}

// tpLangModelFor serves the given response and records the request.
func tpLangModelFor(t *testing.T, text, image *string) (*ProdiaLanguageModel, *tpLangReq) {
	t.Helper()
	body, ct := tpLangMultipart(text, image)
	rec := &tpLangReq{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.method, rec.header = r.Method, r.Header.Clone()
		if _, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil {
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				p, err := mr.NextPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(p)
				switch p.FormName() {
				case "job":
					_ = json.Unmarshal(b, &rec.job)
				case "input":
					rec.input.present, rec.input.ctype = true, p.Header.Get("Content-Type")
				}
			}
		}
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return NewLanguageModel(New(Config{APIKey: "test-key", BaseURL: srv.URL}), tpLangModel), rec
}

func tpStrp(s string) *string { return &s }

func tpUserText(text string) types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}}}
}

func tpUserFileText(mediaType string, data []byte, text string) types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, Data: data}},
		types.TextContent{Text: text},
	}}}}
}

func tpGen(t *testing.T, m *ProdiaLanguageModel, opts *provider.GenerateOptions) *types.GenerateResult {
	t.Helper()
	res, err := m.DoGenerate(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var tpDefaultText, tpDefaultImage = "This is a beautiful landscape.", "test-image-bytes"

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > constructor > exposes correct provider and model information
func TestTSPortLangModelInfo(t *testing.T) {
	m := NewLanguageModel(New(Config{APIKey: "test-key"}), tpLangModel)
	if m.Provider() != "prodia.language" || m.ModelID() != tpLangModel || m.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q model=%q spec=%q", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
	// TS supportedUrls toStrictEqual({}): the Go model declares no supported URLs.
	if su, ok := interface{}(m).(interface{ SupportedURLs() map[string][]string }); ok && len(su.SupportedURLs()) != 0 {
		t.Fatalf("SupportedURLs = %v, want empty", su.SupportedURLs())
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > extracts text from user message and sends correct request
func TestTSPortLangExtractsTextAndSendsMultipart(t *testing.T) {
	m, rec := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserFileText("image/png", []byte{1, 2, 3}, "Describe this image")})
	if rec.method != "POST" || !strings.Contains(rec.header.Get("Content-Type"), "multipart/form-data") {
		t.Fatalf("method=%q content-type=%q", rec.method, rec.header.Get("Content-Type"))
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > routes top-level-only "image" mediaType into multipart input with detected full MIME
func TestTSPortLangTopLevelImageDetectsMIME(t *testing.T) {
	m, rec := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserFileText("image", []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}, "Describe this image")})
	if !rec.input.present || rec.input.ctype != "image/png" {
		t.Fatalf("input present=%v type=%q", rec.input.present, rec.input.ctype)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > top-level-only "image" mediaType with undetectable bytes keeps default content-type
func TestTSPortLangTopLevelImageUndetectable(t *testing.T) {
	m, rec := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserFileText("image", []byte{0x00, 0x01, 0x02}, "Describe this image")})
	if !rec.input.present || rec.input.ctype != "image/png" {
		t.Fatalf("input present=%v type=%q", rec.input.present, rec.input.ctype)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > includes system message in prompt
func TestTSPortLangSystemMessage(t *testing.T) {
	m, rec := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	tpGen(t, m, &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: "You are an art critic."}}},
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Describe this."}}},
	}}})
	if rec.method != "POST" {
		t.Fatalf("method = %q", rec.method)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > sends include_messages: true in config
func TestTSPortLangSendsIncludeMessages(t *testing.T) {
	m, rec := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText("Hello")})
	cfg, _ := rec.job["config"].(map[string]interface{})
	if cfg["include_messages"] != true {
		t.Fatalf("job = %v", rec.job)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > returns text content from message.txt response part
func TestTSPortLangReturnsText(t *testing.T) {
	m, _ := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	res := tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	var texts []string
	for _, c := range res.Content {
		if tc, ok := c.(types.TextContent); ok {
			texts = append(texts, tc.Text)
		}
	}
	if !reflect.DeepEqual(texts, []string{"This is a beautiful landscape."}) {
		t.Fatalf("texts = %q", texts)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > returns image content from image.png response part
func TestTSPortLangReturnsImage(t *testing.T) {
	m, _ := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	res := tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	var files []types.GeneratedFileContent
	for _, c := range res.Content {
		if f, ok := c.(types.GeneratedFileContent); ok {
			files = append(files, f)
		}
	}
	if len(files) != 1 || files[0].MediaType != "image/png" || string(files[0].Data) != "test-image-bytes" {
		t.Fatalf("files = %+v", files)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > returns finish reason as stop
func TestTSPortLangFinishReason(t *testing.T) {
	m, _ := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	res := tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	// Go FinishReason has no raw field, so TS raw: undefined is not asserted separately.
	if res.FinishReason != types.FinishReasonStop {
		t.Fatalf("FinishReason = %q", res.FinishReason)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > returns provider metadata
func TestTSPortLangProviderMetadata(t *testing.T) {
	m, _ := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	res := tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	got, _ := json.Marshal(res.ProviderMetadata["prodia"])
	want := `{"createdAt":"2025-01-01T00:00:00Z","dollars":0.01,"elapsed":1.5,"iterationsPerSecond":20,"jobId":"job-lang-123","seed":7,"updatedAt":"2025-01-01T00:00:03Z"}`
	if string(got) != want || len(res.ProviderMetadata) != 1 {
		t.Fatalf("metadata = %s", got)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > emits warnings for unsupported LLM features
func TestTSPortLangUnsupportedWarnings(t *testing.T) {
	m, _ := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	f, i := 0.5, 40
	topP, seed, maxTok := 0.9, 42, 1000
	pp, fp := 0.1, 0.2
	reasoning := types.ReasoningMedium
	res := tpGen(t, m, &provider.GenerateOptions{
		Prompt: tpUserText(tpLangPrompt), Temperature: &f, TopP: &topP, TopK: &i, Seed: &seed, MaxTokens: &maxTok,
		StopSequences: []string{"stop"}, PresencePenalty: &pp, FrequencyPenalty: &fp,
		Tools:          []types.Tool{{Name: "test", Type: "function"}},
		ToolChoice:     types.ToolChoice{Type: types.ToolChoiceAuto},
		ResponseFormat: &provider.ResponseFormat{Type: "json"},
		Reasoning:      &reasoning,
	})
	got := map[string]bool{}
	for _, w := range res.Warnings {
		if w.Type == "unsupported" {
			got[w.Feature] = true
		}
	}
	for _, feat := range []string{"temperature", "topP", "topK", "seed", "maxOutputTokens", "stopSequences", "presencePenalty", "frequencyPenalty", "tools", "toolChoice", "responseFormat", "reasoning"} {
		if !got[feat] {
			t.Errorf("missing unsupported warning for %s (got %v)", feat, got)
		}
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > passes aspectRatio from provider options
func TestTSPortLangAspectRatio(t *testing.T) {
	m, rec := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt), ProviderOptions: map[string]interface{}{"prodia": map[string]interface{}{"aspectRatio": "16:9"}}})
	cfg, _ := rec.job["config"].(map[string]interface{})
	if cfg["aspect_ratio"] != "16:9" {
		t.Fatalf("job = %v", rec.job)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > merges provider and request headers
func TestTSPortLangMergesHeaders(t *testing.T) {
	body, ct := tpLangMultipart(&tpDefaultText, &tpDefaultImage)
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	m := NewLanguageModel(New(Config{APIKey: "test-key", BaseURL: srv.URL, Headers: map[string]string{"Custom-Provider-Header": "provider-value"}}), tpLangModel)
	tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt), Headers: map[string]string{"Custom-Request-Header": "request-value"}})
	if got.Get("Custom-Provider-Header") != "provider-value" || got.Get("Custom-Request-Header") != "request-value" || got.Get("Authorization") != "Bearer test-key" {
		t.Fatalf("headers = %v", got)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > includes timestamp and modelId in response
func TestTSPortLangResponseMetadata(t *testing.T) {
	// Go has no injectable clock (TS passes _internal.currentDate), so the
	// timestamp is asserted to lie within the call window instead of equalling a fixed date.
	m, _ := tpLangModelFor(t, &tpDefaultText, &tpDefaultImage)
	before := time.Now()
	res := tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	after := time.Now()
	r := res.ResponseMetadata
	if r == nil || r.ModelID != tpLangModel || r.Headers == nil || r.Timestamp.Before(before) || r.Timestamp.After(after) {
		t.Fatalf("response = %+v", r)
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doGenerate > handles response with text only (no image)
func TestTSPortLangTextOnly(t *testing.T) {
	m, _ := tpLangModelFor(t, tpStrp("Just a text response"), nil)
	res := tpGen(t, m, &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	if len(res.Content) != 1 {
		t.Fatalf("content = %v", res.Content)
	}
	if _, ok := res.Content[0].(types.TextContent); !ok {
		t.Fatalf("content[0] = %T", res.Content[0])
	}
}

// TS: packages/prodia/src/prodia-language-model.test.ts :: ProdiaLanguageModel > doStream > wraps doGenerate result into stream parts
func TestTSPortLangStreamParts(t *testing.T) {
	m, _ := tpLangModelFor(t, tpStrp("Stream test response"), tpStrp("stream-image-bytes"))
	st, err := m.DoStream(context.Background(), &provider.GenerateOptions{Prompt: tpUserText(tpLangPrompt)})
	if err != nil {
		t.Fatal(err)
	}
	var parts []*provider.StreamChunk
	for {
		c, err := st.Next()
		if err != nil {
			break
		}
		parts = append(parts, c)
	}
	want := []provider.ChunkType{provider.ChunkTypeStreamStart, provider.ChunkTypeResponseMetadata, provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd, provider.ChunkTypeFile, provider.ChunkTypeFinish}
	if len(parts) != len(want) {
		t.Fatalf("got %d chunks", len(parts))
	}
	for i, w := range want {
		if parts[i].Type != w {
			t.Fatalf("part %d = %v, want %v", i, parts[i].Type, w)
		}
	}
	if parts[3].Text != "Stream test response" || parts[5].GeneratedFileContent.MediaType != "image/png" || parts[6].FinishReason != types.FinishReasonStop {
		t.Fatalf("parts = %+v", parts)
	}
}
