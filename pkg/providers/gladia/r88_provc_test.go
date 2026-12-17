package gladia

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

const r88provcDoneBody = `{"status":"done","result":{"metadata":{"audio_duration":1},"transcription":{"full_transcript":"x","languages":["en"],"utterances":[]}}}`

type r88provcCall struct {
	path    string
	headers http.Header
	body    map[string]interface{}
}

type r88provcGladia struct {
	mu    sync.Mutex
	calls []r88provcCall
	poll  func(n int) (int, string)
	polls int
}

func (g *r88provcGladia) snapshot() []r88provcCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]r88provcCall(nil), g.calls...)
}

func r88provcNewGladia(t *testing.T, poll func(n int) (int, string)) (*r88provcGladia, *httptest.Server) {
	t.Helper()
	g := &r88provcGladia{poll: poll}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		c := r88provcCall{path: r.URL.Path, headers: r.Header.Clone()}
		if r.URL.Path == "/v2/pre-recorded" {
			_ = json.Unmarshal(raw, &c.body)
		}
		g.mu.Lock()
		g.calls = append(g.calls, c)
		g.mu.Unlock()
		switch r.URL.Path {
		case "/v2/upload":
			_, _ = w.Write([]byte(`{"audio_url":"https://api.gladia.io/file/abc"}`))
		case "/v2/pre-recorded":
			_, _ = w.Write([]byte(`{"result_url":"http://` + r.Host + `/v2/job"}`))
		default:
			g.mu.Lock()
			g.polls++
			n := g.polls
			g.mu.Unlock()
			status, body := 200, r88provcDoneBody
			if g.poll != nil {
				status, body = g.poll(n)
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}))
	t.Cleanup(srv.Close)
	return g, srv
}

func r88provcTranscribe(t *testing.T, srv *httptest.Server, modelID string, opts map[string]interface{}) (*types.TranscriptionResult, error) {
	t.Helper()
	m, _ := New(Config{APIKey: "test-api-key", BaseURL: srv.URL + "/v2"}).TranscriptionModel(modelID)
	var po map[string]interface{}
	if opts != nil {
		po = map[string]interface{}{"gladia": opts}
	}
	return m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg", ProviderOptions: po})
}

func r88provcInitBody(t *testing.T, g *r88provcGladia) map[string]interface{} {
	t.Helper()
	for _, c := range g.snapshot() {
		if c.path == "/v2/pre-recorded" {
			return c.body
		}
	}
	t.Fatal("no pre-recorded call")
	return nil
}

func r88provcJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TS gladia-transcription-model.test.ts (c8875b71a3): v2 options mapping.
func TestR88provcGladiaV2Options(t *testing.T) {
	t.Run("modern options reach the pre-recorded endpoint", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		_, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{
			"languageConfig":     map[string]interface{}{"languages": []string{"en"}, "codeSwitching": true},
			"piiRedaction":       true,
			"piiRedactionConfig": map[string]interface{}{"entityTypes": []string{"EMAIL_ADDRESS", "NAME"}, "processedTextType": "MARKER"},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := r88provcJSON(r88provcInitBody(t, g))
		want := `{"audio_url":"https://api.gladia.io/file/abc","language_config":{"code_switching":true,"languages":["en"]},"pii_redaction":true,"pii_redaction_config":{"entity_types":["EMAIL_ADDRESS","NAME"],"processed_text_type":"MARKER"}}`
		if got != want {
			t.Fatalf("body = %s", got)
		}
	})

	t.Run("deprecated language options map to language_config", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		res, err := r88provcTranscribe(t, srv, "", map[string]interface{}{"language": "en", "enableCodeSwitching": true})
		if err != nil {
			t.Fatal(err)
		}
		if got := r88provcJSON(r88provcInitBody(t, g)["language_config"]); got != `{"code_switching":true,"languages":["en"]}` {
			t.Fatalf("language_config = %s", got)
		}
		if len(res.Warnings) != 2 || res.Warnings[0].Setting != "language" || res.Warnings[1].Setting != "enableCodeSwitching" {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	t.Run("deprecated customVocabulary array maps to custom_vocabulary_config", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		if _, err := r88provcTranscribe(t, srv, "", map[string]interface{}{"customVocabulary": []string{"Gladia", "AI SDK"}}); err != nil {
			t.Fatal(err)
		}
		body := r88provcInitBody(t, g)
		if body["custom_vocabulary"] != true || r88provcJSON(body["custom_vocabulary_config"]) != `{"vocabulary":["Gladia","AI SDK"]}` {
			t.Fatalf("body = %v", body)
		}
	})

	t.Run("legacy option warnings", func(t *testing.T) {
		for _, tc := range []struct {
			feature string
			opts    map[string]interface{}
		}{
			{"contextPrompt", map[string]interface{}{"contextPrompt": "context"}},
			{"moderation", map[string]interface{}{"moderation": true}},
			{"chapterization", map[string]interface{}{"chapterization": true}},
			{"nameConsistency", map[string]interface{}{"nameConsistency": true}},
			{"structuredDataExtraction", map[string]interface{}{"structuredDataExtraction": true}},
			{"structuredDataExtractionConfig", map[string]interface{}{"structuredDataExtractionConfig": map[string]interface{}{"classes": []string{"test"}}}},
			{"displayMode", map[string]interface{}{"displayMode": false}},
			{"diarizationConfig.enhanced", map[string]interface{}{"diarizationConfig": map[string]interface{}{"enhanced": true}}},
		} {
			g, srv := r88provcNewGladia(t, nil)
			res, err := r88provcTranscribe(t, srv, "default", tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			want := []types.Warning{{Type: "unsupported", Feature: tc.feature, Details: "No longer supported by the Gladia v2 pre-recorded API; ignored."}}
			if !reflect.DeepEqual(res.Warnings, want) {
				t.Fatalf("%s: warnings = %#v", tc.feature, res.Warnings)
			}
			wantBody := `{"audio_url":"https://api.gladia.io/file/abc"}`
			if tc.feature == "diarizationConfig.enhanced" {
				wantBody = `{"audio_url":"https://api.gladia.io/file/abc","diarization_config":{}}`
			}
			if got := r88provcJSON(r88provcInitBody(t, g)); got != wantBody {
				t.Fatalf("%s: body = %s", tc.feature, got)
			}
		}
		for setting, opts := range map[string]map[string]interface{}{
			"language":            {"language": "en"},
			"detectLanguage":      {"detectLanguage": true},
			"enableCodeSwitching": {"enableCodeSwitching": false},
			"codeSwitchingConfig": {"codeSwitchingConfig": map[string]interface{}{"languages": []string{"en"}}},
		} {
			_, srv := r88provcNewGladia(t, nil)
			res, err := r88provcTranscribe(t, srv, "default", opts)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(res.Warnings, []types.Warning{{Type: "deprecated", Setting: setting, Message: "Use languageConfig instead."}}) {
				t.Fatalf("%s: warnings = %#v", setting, res.Warnings)
			}
		}
	})

	t.Run("explicit language configuration overrides legacy fields", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		res, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{"languageConfig": map[string]interface{}{"codeSwitching": false}, "language": "en"})
		if err != nil {
			t.Fatal(err)
		}
		if got := r88provcJSON(r88provcInitBody(t, g)["language_config"]); got != `{"code_switching":false}` {
			t.Fatalf("language_config = %s", got)
		}
		want := types.Warning{Type: "deprecated", Setting: "language", Message: "Ignored because languageConfig is provided; remove this deprecated option."}
		if len(res.Warnings) != 1 || res.Warnings[0] != want {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	t.Run("legacy vocabulary validation", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		res, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{"customVocabulary": []interface{}{
			"Gladia",
			map[string]interface{}{"value": "AI SDK", "intensity": 0.5},
			nil, 42, map[string]interface{}{}, map[string]interface{}{"value": 3},
			map[string]interface{}{"value": "Invalid intensity", "intensity": "high"},
			map[string]interface{}{"value": "Invalid pronunciations", "pronunciations": []interface{}{3}},
			map[string]interface{}{"value": "Invalid language", "language": 42},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if got := r88provcJSON(r88provcInitBody(t, g)["custom_vocabulary_config"]); got != `{"vocabulary":["Gladia",{"intensity":0.5,"value":"AI SDK"}]}` {
			t.Fatalf("vocabulary = %s", got)
		}
		want := []types.Warning{
			{Type: "deprecated", Setting: "customVocabulary", Message: "Use customVocabulary: true with customVocabularyConfig instead of an array."},
			{Type: "other", Message: "Invalid customVocabulary entries were ignored; use strings or objects with a string value and correctly typed optional fields."},
		}
		if !reflect.DeepEqual(res.Warnings, want) {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
		for _, vocab := range []interface{}{[]interface{}{}, []interface{}{nil, map[string]interface{}{"value": "Invalid", "intensity": "high"}}} {
			g, srv := r88provcNewGladia(t, nil)
			if _, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{"customVocabulary": vocab}); err != nil {
				t.Fatal(err)
			}
			body := r88provcInitBody(t, g)
			if _, ok := body["custom_vocabulary"]; ok {
				t.Fatalf("custom_vocabulary sent for %v", vocab)
			}
			if _, ok := body["custom_vocabulary_config"]; ok {
				t.Fatalf("custom_vocabulary_config sent for %v", vocab)
			}
		}
		g, srv = r88provcNewGladia(t, nil)
		res, err = r88provcTranscribe(t, srv, "default", map[string]interface{}{
			"customVocabulary":       []interface{}{"Legacy"},
			"customVocabularyConfig": map[string]interface{}{"vocabulary": []interface{}{"Modern"}, "defaultIntensity": 0.4},
		})
		if err != nil {
			t.Fatal(err)
		}
		body := r88provcInitBody(t, g)
		if r88provcJSON(body["custom_vocabulary_config"]) != `{"default_intensity":0.4,"vocabulary":["Modern"]}` || body["custom_vocabulary"] != true {
			t.Fatalf("body = %v", body)
		}
		if len(res.Warnings) != 2 || res.Warnings[1].Message != "customVocabularyConfig.vocabulary overrides the deprecated customVocabulary array." {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	// TS: packages/gladia/src/gladia-transcription-model.test.ts :: validates PII configuration before uploading audio
	t.Run("PII configuration is validated before uploading audio", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		_, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{"piiRedactionConfig": map[string]interface{}{"processedTextType": "invalid"}})
		if err == nil || !strings.Contains(err.Error(), "invalid gladia provider options") || len(g.snapshot()) != 0 {
			t.Fatalf("err = %v, calls = %d", err, len(g.snapshot()))
		}
		for _, bad := range []map[string]interface{}{{"languageConfig": nil}, {"piiRedaction": nil}, {"translationConfig": map[string]interface{}{"targetLanguages": []interface{}{}, "context": nil}}} {
			if _, err := r88provcTranscribe(t, srv, "default", bad); err == nil {
				t.Fatalf("%v accepted", bad)
			}
		}
	})

	t.Run("PII configuration without enabling redaction warns", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		res, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{"piiRedactionConfig": map[string]interface{}{"processedTextType": "MASK"}})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(res.Warnings, []types.Warning{{Type: "other", Message: "piiRedactionConfig has no effect unless piiRedaction is true."}}) {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
		if got := r88provcJSON(r88provcInitBody(t, g)["pii_redaction_config"]); got != `{"processed_text_type":"MASK"}` {
			t.Fatalf("pii_redaction_config = %s", got)
		}
	})

	t.Run("current translation and audio-to-LLM options", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		_, err := r88provcTranscribe(t, srv, "default", map[string]interface{}{
			"translation": true,
			"translationConfig": map[string]interface{}{
				"targetLanguages": []string{"fr"}, "model": "batch", "lipsync": false,
				"contextAdaptation": true, "context": "Science", "informal": false,
			},
			"audioToLlm":       true,
			"audioToLlmConfig": map[string]interface{}{"prompts": []string{"Summarize"}, "model": "openai/gpt-5.4-nano"},
		})
		if err != nil {
			t.Fatal(err)
		}
		body := r88provcInitBody(t, g)
		if got := r88provcJSON(body["translation_config"]); got != `{"context":"Science","context_adaptation":true,"informal":false,"lipsync":false,"model":"batch","target_languages":["fr"]}` {
			t.Fatalf("translation_config = %s", got)
		}
		if got := r88provcJSON(body["audio_to_llm_config"]); got != `{"model":"openai/gpt-5.4-nano","prompts":["Summarize"]}` {
			t.Fatalf("audio_to_llm_config = %s", got)
		}
	})

	t.Run("typed options are read like a map", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		ctx := "Science"
		m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/v2"}).TranscriptionModel("")
		_, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg",
			ProviderOptions: map[string]interface{}{"gladia": TranscriptionModelOptions{
				LanguageConfig:    &LanguageConfig{Languages: []string{"de"}},
				TranslationConfig: &TranslationConfig{TargetLanguages: []string{"fr"}, Context: &ctx},
			}}})
		if err != nil {
			t.Fatal(err)
		}
		body := r88provcInitBody(t, g)
		if r88provcJSON(body["language_config"]) != `{"languages":["de"]}` || r88provcJSON(body["translation_config"]) != `{"context":"Science","target_languages":["fr"]}` {
			t.Fatalf("body = %v", body)
		}
	})
}

// TS c8875b71a3 model selection: "" / "default" omitted, every other ID sent
// as is (round 102: the round 88 v0.5.2 exception for non-solaria IDs is
// gone). Response.ModelID reports the ID.
func TestR88provcGladiaModelID(t *testing.T) {
	for _, tc := range []struct {
		id, wantModel, wantResponse string
		warn                        bool
	}{
		{"", "", "default", false},
		{"default", "", "default", false},
		{"solaria-1", "solaria-1", "solaria-1", false},
		{ModelSolaria3, "solaria-3", "solaria-3", false},
		{"whisper-v3", "whisper-v3", "whisper-v3", false},
	} {
		g, srv := r88provcNewGladia(t, nil)
		opts := map[string]interface{}{"languageConfig": map[string]interface{}{"languages": []string{"fr"}}}
		res, err := r88provcTranscribe(t, srv, tc.id, opts)
		if err != nil {
			t.Fatal(err)
		}
		body := r88provcInitBody(t, g)
		model, has := body["model"]
		if (tc.wantModel == "" && has) || (tc.wantModel != "" && model != tc.wantModel) {
			t.Fatalf("%q: model = %v", tc.id, body["model"])
		}
		if res.Response.ModelID != tc.wantResponse {
			t.Fatalf("%q: response model = %q", tc.id, res.Response.ModelID)
		}
		if tc.warn != (len(res.Warnings) == 1 && res.Warnings[0].Type == "unsupported" && res.Warnings[0].Feature == "modelId") || (!tc.warn && len(res.Warnings) != 0) {
			t.Fatalf("%q: warnings = %#v", tc.id, res.Warnings)
		}
		for _, c := range g.snapshot() {
			if c.headers.Get("x-gladia-key") != "test-api-key" || c.headers.Get("x-gladia-version") != version.SDKUserAgent() {
				t.Fatalf("%q %s headers = %v", tc.id, c.path, c.headers)
			}
		}
	}

	t.Run("solaria-3 warnings", func(t *testing.T) {
		_, srv := r88provcNewGladia(t, nil)
		res, err := r88provcTranscribe(t, srv, "solaria-3", map[string]interface{}{"languageConfig": map[string]interface{}{"languages": []string{"fr", "en"}, "codeSwitching": true}})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Warnings) != 2 || !strings.Contains(res.Warnings[0].Message, "single language") || !strings.Contains(res.Warnings[1].Message, "code switching") {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
		g, srv := r88provcNewGladia(t, nil)
		res, err = r88provcTranscribe(t, srv, "solaria-3", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := r88provcJSON(r88provcInitBody(t, g)); got != `{"audio_url":"https://api.gladia.io/file/abc","model":"solaria-3"}` {
			t.Fatalf("body = %s", got)
		}
		want := []types.Warning{{Type: "other", Message: `The "solaria-3" model supports a single language only. Pass exactly one language in languageConfig.languages; Gladia may reject the request.`}}
		if !reflect.DeepEqual(res.Warnings, want) {
			t.Fatalf("warnings = %#v", res.Warnings)
		}
	})

	t.Run("workflow round trip keeps the model ID", func(t *testing.T) {
		for _, id := range []string{"default", "solaria-3"} {
			m, _ := New(Config{APIKey: "k"}).TranscriptionModel(id)
			restored, err := provider.DeserializeTranscriptionModel(m.(*TranscriptionModel).Serialize())
			if err != nil || restored.ModelID() != id {
				t.Fatalf("%s: %v %v", id, restored, err)
			}
		}
	})

	t.Run("a caller x-gladia-version header wins", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/v2", Headers: map[string]string{"X-Gladia-Version": "custom"}}).TranscriptionModel("")
		if _, err := m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg"}); err != nil {
			t.Fatal(err)
		}
		for _, c := range g.snapshot() {
			if v := c.headers.Values("X-Gladia-Version"); len(v) != 1 || v[0] != "custom" {
				t.Fatalf("%s: x-gladia-version = %v", c.path, v)
			}
		}
	})
}

// TS gladia-transcription-options-resolution.test.ts.
func TestR88provcGladiaResolveLanguageConfig(t *testing.T) {
	type out struct {
		languages     []interface{}
		codeSwitching interface{}
		ok            bool
	}
	check := func(t *testing.T, in map[string]interface{}, want out) {
		t.Helper()
		languages, codeSwitching, ok := resolveGladiaLanguageConfig(in)
		if !reflect.DeepEqual(out{languages, codeSwitching, ok}, want) {
			t.Fatalf("%v: got %v %v %v, want %+v", in, languages, codeSwitching, ok, want)
		}
	}
	en := []interface{}{"en"}
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveLanguageConfig > returns undefined when no language options are provided
	t.Run("none", func(t *testing.T) { check(t, map[string]interface{}{}, out{}) })
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveLanguageConfig > uses languageConfig when provided
	t.Run("languageConfig", func(t *testing.T) {
		check(t, map[string]interface{}{"languageConfig": map[string]interface{}{"languages": en, "codeSwitching": true}}, out{en, true, true})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveLanguageConfig > maps deprecated language to languageConfig.languages
	t.Run("deprecated language", func(t *testing.T) { check(t, map[string]interface{}{"language": "en"}, out{en, nil, true}) })
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveLanguageConfig > maps deprecated code switching options
	t.Run("deprecated code switching", func(t *testing.T) {
		check(t, map[string]interface{}{"enableCodeSwitching": true, "codeSwitchingConfig": map[string]interface{}{"languages": []interface{}{"en", "fr"}}}, out{[]interface{}{"en", "fr"}, true, true})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveLanguageConfig > maps detectLanguage to an empty languages array
	t.Run("detectLanguage", func(t *testing.T) {
		check(t, map[string]interface{}{"detectLanguage": true}, out{[]interface{}{}, nil, true})
		// Go only: detectLanguage false resolves to nothing.
		check(t, map[string]interface{}{"detectLanguage": false}, out{})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveLanguageConfig > prefers languageConfig over deprecated options
	t.Run("languageConfig wins", func(t *testing.T) {
		check(t, map[string]interface{}{"language": "en", "languageConfig": map[string]interface{}{"languages": []interface{}{"de"}}}, out{[]interface{}{"de"}, nil, true})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: legacy language precedence > treats an explicit config as the complete override
	t.Run("explicit config overrides", func(t *testing.T) {
		check(t, map[string]interface{}{"languageConfig": map[string]interface{}{"codeSwitching": false}, "language": "en", "enableCodeSwitching": true, "codeSwitchingConfig": map[string]interface{}{"languages": []interface{}{"fr"}}}, out{nil, false, true})
		check(t, map[string]interface{}{"languageConfig": map[string]interface{}{}, "language": "en"}, out{nil, nil, true})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: legacy language precedence > does not enable code switching from an empty legacy config
	t.Run("empty legacy config", func(t *testing.T) {
		check(t, map[string]interface{}{"codeSwitchingConfig": map[string]interface{}{}}, out{})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: legacy language precedence > uses code-switching candidates when enabled
	t.Run("candidates when enabled", func(t *testing.T) {
		check(t, map[string]interface{}{"language": "en", "enableCodeSwitching": true, "codeSwitchingConfig": map[string]interface{}{"languages": []interface{}{"en", "fr"}}}, out{[]interface{}{"en", "fr"}, true, true})
	})
	// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: legacy language precedence > ignores candidates when code switching is disabled
	t.Run("candidates ignored when disabled", func(t *testing.T) {
		check(t, map[string]interface{}{"enableCodeSwitching": false, "codeSwitchingConfig": map[string]interface{}{"languages": []interface{}{"fr"}}}, out{nil, false, true})
	})
}

// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveCustomVocabulary > maps a vocabulary array to customVocabularyConfig vocabulary
func TestR88provcGladiaResolveCustomVocabularyArray(t *testing.T) {
	var warnings []types.Warning
	cv, vocab, have := resolveGladiaCustomVocabulary(map[string]interface{}{"customVocabulary": []interface{}{"Gladia", "AI SDK"}}, &warnings)
	if cv == nil || !*cv || !have || !reflect.DeepEqual(vocab, []interface{}{"Gladia", "AI SDK"}) || len(warnings) != 1 {
		t.Fatalf("array: %v %v %v %v", cv, vocab, have, warnings)
	}
}

// TS: packages/gladia/src/gladia-transcription-options-resolution.test.ts :: resolveCustomVocabulary > passes through boolean customVocabulary values
func TestR88provcGladiaResolveCustomVocabularyBool(t *testing.T) {
	var warnings []types.Warning
	cv, vocab, have := resolveGladiaCustomVocabulary(map[string]interface{}{"customVocabulary": true}, &warnings)
	if cv == nil || !*cv || have || vocab != nil || len(warnings) != 0 {
		t.Fatalf("bool: %v %v %v %v", cv, vocab, have, warnings)
	}
}

// TS gladia-transcription-model.test.ts (3ab5e75d79): configurable polling.
func TestR88provcGladiaPolling(t *testing.T) {
	processing := func(sleep time.Duration) func(int) (int, string) {
		return func(int) (int, string) {
			time.Sleep(sleep)
			return 200, `{"status":"processing"}`
		}
	}
	transcribe := func(cfg Config, opts map[string]interface{}) (*types.TranscriptionResult, error) {
		m, _ := New(cfg).TranscriptionModel("")
		var po map[string]interface{}
		if opts != nil {
			po = map[string]interface{}{"gladia": opts}
		}
		return m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg", ProviderOptions: po})
	}
	wantTimeout := func(t *testing.T, err error, ms string) {
		t.Helper()
		var pe *providererrors.ProviderError
		if !errors.As(err, &pe) || pe.ErrorCode != "TranscriptionJobPollingTimedOut" || pe.Message != "Transcription job polling timed out after "+ms+" ms" {
			t.Fatalf("err = %#v", err)
		}
		if m, _ := pe.Data.(map[string]interface{}); m["status"] != "processing" {
			t.Fatalf("cause = %#v", pe.Data)
		}
	}

	t.Run("polls queued and processing jobs until done", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, func(n int) (int, string) {
			switch n {
			case 1:
				return 200, `{"status":"queued"}`
			case 2:
				return 200, `{"status":"processing"}`
			}
			return 200, r88provcDoneBody
		})
		res, err := transcribe(Config{APIKey: "k", BaseURL: srv.URL + "/v2", PollInterval: 10 * time.Millisecond}, nil)
		if err != nil || res.Text != "x" || g.polls != 3 {
			t.Fatalf("err = %v, polls = %d", err, g.polls)
		}
	})

	t.Run("polling settings are not sent", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, nil)
		if _, err := transcribe(Config{APIKey: "k", BaseURL: srv.URL + "/v2"}, map[string]interface{}{"pollIntervalMs": 1, "pollTimeoutMs": 1000}); err != nil {
			t.Fatal(err)
		}
		body := r88provcInitBody(t, g)
		if _, ok := body["pollIntervalMs"]; ok {
			t.Fatal("pollIntervalMs sent")
		}
		if _, ok := body["pollTimeoutMs"]; ok {
			t.Fatal("pollTimeoutMs sent")
		}
	})

	t.Run("times out after the configured PollTimeout", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, processing(60*time.Millisecond))
		_, err := transcribe(Config{APIKey: "k", BaseURL: srv.URL + "/v2", PollTimeout: 100 * time.Millisecond, PollInterval: time.Millisecond}, nil)
		wantTimeout(t, err, "100")
		if g.polls != 2 {
			t.Fatalf("polls = %d", g.polls)
		}
	})

	t.Run("per-call settings win over provider settings", func(t *testing.T) {
		g, srv := r88provcNewGladia(t, processing(60*time.Millisecond))
		_, err := transcribe(Config{APIKey: "k", BaseURL: srv.URL + "/v2", PollInterval: 10 * time.Minute, PollTimeout: 10 * time.Minute},
			map[string]interface{}{"pollIntervalMs": 1, "pollTimeoutMs": 100})
		wantTimeout(t, err, "100")
		if g.polls != 2 {
			t.Fatalf("polls = %d", g.polls)
		}
	})

	// TS: packages/gladia/src/gladia-transcription-model.test.ts :: polling > throws InvalidArgumentError for invalid per-call polling settings
	t.Run("invalid per-call settings fail before the upload", func(t *testing.T) {
		for _, v := range []interface{}{0, -1, 1.5, "10"} {
			g, srv := r88provcNewGladia(t, nil)
			_, err := transcribe(Config{APIKey: "k", BaseURL: srv.URL + "/v2"}, map[string]interface{}{"pollTimeoutMs": v})
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || len(g.snapshot()) != 0 {
				t.Fatalf("%v: err = %v, calls = %d", v, err, len(g.snapshot()))
			}
		}
	})

	checkInvalid := func(t *testing.T, cfg Config, want string) {
		t.Helper()
		g, srv := r88provcNewGladia(t, nil)
		cfg.APIKey, cfg.BaseURL = "k", srv.URL+"/v2"
		_, err := transcribe(cfg, nil)
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) || len(g.snapshot()) != 0 {
			t.Fatalf("%+v: err = %v", cfg, err)
		}
		if ia.Field != want || ia.Error() != want+" must be a positive integer number of milliseconds" {
			t.Fatalf("%+v: %q %q", cfg, ia.Field, ia.Error())
		}
	}
	// TS: packages/gladia/src/gladia-transcription-model.test.ts :: polling settings validation > rejects pollIntervalMs = %s
	t.Run("invalid provider pollIntervalMs fails before any request", func(t *testing.T) {
		for _, cfg := range []Config{{PollInterval: -time.Millisecond}, {PollInterval: 1500 * time.Microsecond}} {
			checkInvalid(t, cfg, "pollIntervalMs")
		}
	})

	// TS: packages/gladia/src/gladia-transcription-model.test.ts :: polling settings validation > rejects pollTimeoutMs = %s
	t.Run("invalid provider pollTimeoutMs fails before any request", func(t *testing.T) {
		for _, cfg := range []Config{{PollTimeout: -1}, {PollTimeout: time.Nanosecond}} {
			checkInvalid(t, cfg, "pollTimeoutMs")
		}
	})

	t.Run("defaults are 10 minutes and 1 second", func(t *testing.T) {
		if got := gladiaPollSetting(nil, "pollTimeoutMs", 0, defaultPollTimeout); got != 10*time.Minute {
			t.Fatal(got)
		}
		if got := gladiaPollSetting(nil, "pollIntervalMs", 0, defaultPollInterval); got != time.Second {
			t.Fatal(got)
		}
		if got := gladiaPollSetting(map[string]interface{}{"pollTimeoutMs": 1e18}, "pollTimeoutMs", 0, defaultPollTimeout); got <= 0 {
			t.Fatalf("huge per-call timeout overflowed: %v", got)
		}
	})

	t.Run("cancels the wait between polls", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		g, srv := r88provcNewGladia(t, func(int) (int, string) {
			cancel()
			return 200, `{"status":"processing"}`
		})
		m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/v2"}).TranscriptionModel("")
		_, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg",
			ProviderOptions: map[string]interface{}{"gladia": map[string]interface{}{"pollIntervalMs": 600000}}})
		if !errors.Is(err, context.Canceled) || g.polls != 1 {
			t.Fatalf("err = %v, polls = %d", err, g.polls)
		}
	})

	t.Run("polling settings survive workflow serialization", func(t *testing.T) {
		t.Setenv("GLADIA_API_KEY", "k")
		g, srv := r88provcNewGladia(t, processing(15*time.Millisecond))
		m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/v2", PollInterval: time.Millisecond, PollTimeout: 20 * time.Millisecond}).TranscriptionModel("")
		restored, err := provider.DeserializeTranscriptionModel(m.(*TranscriptionModel).Serialize())
		if err != nil {
			t.Fatal(err)
		}
		_, err = restored.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg"})
		wantTimeout(t, err, "20")
		_ = g
	})
}

// TS gladia-transcription-model.test.ts (9207c2b1e0): provider metadata
// keeps every add-on, and the job-failed message names the error code.
func TestR88provcGladiaProviderMetadataAddOns(t *testing.T) {
	result := `{"status":"done","error_code":null,"unknown_top":1,"result":{"metadata":{"audio_duration":36.74,"billing_time":36.74},` +
		`"transcription":{"full_transcript":"x","languages":["en"],"utterances":[{"start":0.14,"end":5.3,"text":"x","channel":0,"words":[]}],` +
		`"subtitles":[{"format":"srt","subtitles":"1"}],"sentences":[{"sentence":"s"}]},` +
		`"translation":{"success":true,"results":[{"languages":["fr"]}]},"summarization":{"results":"A summary."},` +
		`"named_entity_recognition":{"error":{"status_code":500,"message":"Upstream failure"},"results":[{"entity_type":"ORIGIN"}]},` +
		`"sentences":{"results":["a","b"]},` +
		`"audio_to_llm":{"results":[{"prompt":"p","response":null,"success":false,"is_empty":true,"exec_time":0.2,"error":{"status_code":400}}]}}}`
	_, srv := r88provcNewGladia(t, func(int) (int, string) { return 200, result })
	res, err := r88provcTranscribe(t, srv, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]interface{}
	_ = json.Unmarshal([]byte(result), &want)
	delete(want, "unknown_top")
	if !reflect.DeepEqual(res.ProviderMetadata["gladia"], want) {
		t.Fatalf("metadata = %s", r88provcJSON(res.ProviderMetadata["gladia"]))
	}

	for body, msg := range map[string]string{
		`{"status":"error","error_code":400,"result":null}`: "Transcription job failed with error code 400",
		`{"status":"error","error_code":null}`:              "Transcription job failed",
		`{"status":"error"}`:                                "Transcription job failed",
	} {
		_, srv := r88provcNewGladia(t, func(int) (int, string) { return 200, body })
		_, err := r88provcTranscribe(t, srv, "", nil)
		var pe *providererrors.ProviderError
		if !errors.As(err, &pe) || pe.Message != msg {
			t.Fatalf("%s: err = %v", body, err)
		}
	}
}
