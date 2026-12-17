package quiverai

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/quiverai/src/quiverai-image-model.test.ts :: QuiverAIImageModel > capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
func TestTSPortImageModelCapabilities(t *testing.T) {
	boolp := func(b bool) *bool { return &b }
	rows := []struct {
		modelID string
		file    *bool
		mask    *bool
	}{
		{"arrow-1", boolp(true), boolp(false)},
		{"arrow-1.1", boolp(true), boolp(false)},
		{"arrow-1.1-max", boolp(true), boolp(false)},
		{"arrow-2", boolp(true), boolp(false)},
		{"arrow-2-telos", boolp(true), boolp(false)},
		{"arrow-2-custom", nil, nil},
		{"custom-image-model", nil, nil},
	}
	eq := func(a, b *bool) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	for _, r := range rows {
		t.Run(r.modelID, func(t *testing.T) {
			m := NewImageModel(New(Config{APIKey: "k", BaseURL: "https://api.example.com"}), r.modelID)
			if got := m.SupportsFileInputs(); !eq(got, r.file) {
				t.Errorf("SupportsFileInputs = %v, want %v", got, r.file)
			}
			if got := m.SupportsMaskInputs(); !eq(got, r.mask) {
				t.Errorf("SupportsMaskInputs = %v, want %v", got, r.mask)
			}
		})
	}
}

// qpModel returns a model for modelID and a counter of requests that reach the server.
func qpModel(t *testing.T, modelID string) (*ImageModel, *int32) {
	t.Helper()
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	return NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL}), modelID), &n
}

func qpURL(u string) provider.ImageFile { return provider.ImageFile{Type: "url", URL: u} }

func qpQuiver(m map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"quiverai": m}
}

// qpReject asserts TS's rejects.toBeInstanceOf(InvalidArgumentError) (when
// wantType) or rejects.toThrow(substr) plus server.calls length 0.
func qpReject(t *testing.T, modelID string, opts *provider.ImageGenerateOptions, wantType bool, substr string) {
	t.Helper()
	m, n := qpModel(t, modelID)
	_, err := m.DoGenerate(t.Context(), opts)
	if err == nil {
		t.Fatal("expected an error")
	}
	if wantType {
		var ia *providererrors.InvalidArgumentError
		if !errors.As(err, &ia) {
			t.Fatalf("error = %T %v, want InvalidArgumentError", err, err)
		}
	}
	if substr != "" && !strings.Contains(err.Error(), substr) {
		t.Fatalf("error %q does not contain %q", err.Error(), substr)
	}
	if got := atomic.LoadInt32(n); got != 0 {
		t.Fatalf("requests = %d, want 0", got)
	}
}

func qpIntp(n int) *int { return &n }

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > throws when the QuiverAI API key is missing
func TestTSPortProviderMissingKey(t *testing.T) {
	t.Setenv("QUIVERAI_API_KEY", "")
	m := NewImageModel(New(Config{}), "arrow-1")
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "Draw a square icon."})
	var le *providererrors.LoadAPIKeyError
	if !errors.As(err, &le) {
		t.Fatalf("error = %T %v, want LoadAPIKeyError", err, err)
	}
	want := "QuiverAI API key is missing. Pass it using the 'apiKey' parameter or the QUIVERAI_API_KEY environment variable."
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not contain %q", err.Error(), want)
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects animation requests with $name
func TestTSPortAnimateRejectsRequests(t *testing.T) {
	src := qpURL("https://example.com/source.svg")
	rows := []struct {
		name    string
		modelID string
		files   []provider.ImageFile
		n       int
	}{
		{"no source SVG", "arrow-2", nil, 1},
		{"multiple source SVGs", "arrow-2", []provider.ImageFile{qpURL("https://example.com/source-1.svg"), qpURL("https://example.com/source-2.svg")}, 1},
		{"batched outputs", "arrow-2", []provider.ImageFile{src}, 2},
		{"unsupported model", "arrow-1.1", []provider.ImageFile{src}, 1},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, r.modelID, &provider.ImageGenerateOptions{
				Files: r.files, N: qpIntp(r.n), ProviderOptions: qpQuiver(map[string]interface{}{"operation": "animate"}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects $name for animation
func TestTSPortAnimateRejectsInputs(t *testing.T) {
	rows := []struct {
		name  string
		files []provider.ImageFile
	}{
		{"non-SVG binary input", []provider.ImageFile{{Type: "file", MediaType: "image/png", Data: []byte{1, 2, 3}}}},
		{"non-HTTP URL input", []provider.ImageFile{qpURL("file:///source.svg")}},
		{"malformed URL input", []provider.ImageFile{qpURL("https://")}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Files: r.files, ProviderOptions: qpQuiver(map[string]interface{}{"operation": "animate"}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects animation source SVGs above the base64 size limit
func TestTSPortAnimateRejectsOversizedSource(t *testing.T) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg"><!--` + strings.Repeat("a", 800000) + `--></svg>`
	qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
		Files:           []provider.ImageFile{{Type: "file", MediaType: "image/svg+xml", Data: []byte(svg)}},
		ProviderOptions: qpQuiver(map[string]interface{}{"operation": "animate"}),
	}, false, "accepts at most 1066668 base64 characters")
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects animation masks and operation-specific provider options
func TestTSPortAnimateRejectsMaskAndOptions(t *testing.T) {
	src := qpURL("https://example.com/source.svg")
	t.Run("mask", func(t *testing.T) {
		qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
			Files: []provider.ImageFile{src}, Mask: &src,
			ProviderOptions: qpQuiver(map[string]interface{}{"operation": "animate"}),
		}, false, "does not support masks")
	})
	t.Run("autoCrop", func(t *testing.T) {
		qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
			Files:           []provider.ImageFile{src},
			ProviderOptions: qpQuiver(map[string]interface{}{"operation": "animate", "autoCrop": true}),
		}, false, "does not support providerOptions.quiverai.autoCrop")
	})
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects empty animation instructions
func TestTSPortAnimateRejectsEmptyInstruction(t *testing.T) {
	qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
		Prompt: "   ", Files: []provider.ImageFile{qpURL("https://example.com/source.svg")},
		ProviderOptions: qpQuiver(map[string]interface{}{"operation": "animate"}),
	}, false, "requires a non-empty prompt")
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects invalid animation options: %j
func TestTSPortAnimateRejectsInvalidOptions(t *testing.T) {
	rows := map[string]map[string]interface{}{
		"temperature 2.1":       {"temperature": 2.1},
		"maxOutputTokens 65537": {"maxOutputTokens": 65537},
	}
	for name, extra := range rows {
		t.Run(name, func(t *testing.T) {
			po := map[string]interface{}{"operation": "animate"}
			for k, v := range extra {
				po[k] = v
			}
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Files: []provider.ImageFile{qpURL("https://example.com/source.svg")}, ProviderOptions: qpQuiver(po),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects $name SVG edit sources
func TestTSPortEditRejectsSources(t *testing.T) {
	rows := []struct {
		name  string
		files []provider.ImageFile
	}{
		{"missing", nil},
		{"empty", []provider.ImageFile{}},
		{"multiple", []provider.ImageFile{qpURL("https://example.com/source-1.svg"), qpURL("https://example.com/source-2.svg")}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Prompt: "Make the icon blue.", Files: r.files, ProviderOptions: qpQuiver(map[string]interface{}{"operation": "edit"}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects oversized binary SVG source data before editing
func TestTSPortEditRejectsOversizedSource(t *testing.T) {
	svg := "<svg>" + strings.Repeat(" ", 200000) + "</svg>"
	qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
		Prompt:          "Make the icon blue.",
		Files:           []provider.ImageFile{{Type: "file", MediaType: "image/svg+xml", Data: []byte(svg)}},
		ProviderOptions: qpQuiver(map[string]interface{}{"operation": "edit"}),
	}, true, "")
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects a $name SVG edit instruction
func TestTSPortEditRejectsInstruction(t *testing.T) {
	rows := []struct{ name, prompt string }{
		{"missing", ""},
		{"blank", "   "},
		{"over 4000 characters", strings.Repeat("a", 4001)},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Prompt: r.prompt, Files: []provider.ImageFile{qpURL("https://example.com/source.svg")},
				ProviderOptions: qpQuiver(map[string]interface{}{"operation": "edit"}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects $name before SVG editing
func TestTSPortEditRejectsSourceBeforeEditing(t *testing.T) {
	// Go carries file data as raw bytes, so the TS string-typed
	// 'not base64!' source row cannot be expressed; the bytes row below is
	// the nearest input and is rejected as a non-SVG document instead of as
	// invalid base64.
	rows := []struct {
		name string
		file provider.ImageFile
	}{
		{"non-HTTP source URL", qpURL("ftp://example.com/source.svg")},
		{"raster source data", provider.ImageFile{Type: "file", MediaType: "image/png", Data: []byte{0x89, 0x50, 0x4e, 0x47}}},
		{"incomplete SVG source data", provider.ImageFile{Type: "file", MediaType: "image/svg+xml", Data: []byte("<svg>")}},
		{"structurally malformed SVG source data", provider.ImageFile{Type: "file", MediaType: "image/svg+xml", Data: []byte("<svg><g></svg>")}},
		{"invalid base64 source data (bytes input)", provider.ImageFile{Type: "file", MediaType: "image/svg+xml", Data: []byte("not base64!")}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Prompt: "Make the icon blue.", Files: []provider.ImageFile{r.file},
				ProviderOptions: qpQuiver(map[string]interface{}{"operation": "edit"}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects $name before SVG editing #2
func TestTSPortEditRejectsReferencesBeforeEditing(t *testing.T) {
	five := make([]interface{}, 5)
	for i := range five {
		five[i] = map[string]interface{}{"url": "https://example.com/reference.png"}
	}
	rows := []struct {
		name string
		refs []interface{}
	}{
		{"more than four reference images", five},
		{"a non-HTTP reference URL", []interface{}{map[string]interface{}{"url": "file:///tmp/reference.png"}}},
		{"invalid base64 reference data", []interface{}{map[string]interface{}{"base64": "not base64!"}}},
		{"unsupported reference data", []interface{}{map[string]interface{}{"base64": base64.StdEncoding.EncodeToString([]byte{1, 2, 3})}}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Prompt: "Make the icon blue.", Files: []provider.ImageFile{qpURL("https://example.com/source.svg")},
				ProviderOptions: qpQuiver(map[string]interface{}{"operation": "edit", "referenceImages": r.refs}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects invalid SVG edit settings: %j
func TestTSPortEditRejectsInvalidSettings(t *testing.T) {
	rows := []map[string]interface{}{
		{"maxReviewSteps": -1}, {"maxReviewSteps": 6}, {"maxReviewSteps": 1.5},
		{"maxOutputTokens": 65537},
		{"orchestratorMaxOutputTokens": 0}, {"orchestratorMaxOutputTokens": 65537},
		{"shallowMaxOutputTokens": 0}, {"shallowMaxOutputTokens": 65537},
		{"temperature": -0.1}, {"temperature": 2.1},
	}
	for _, r := range rows {
		b, _ := json.Marshal(r)
		t.Run(string(b), func(t *testing.T) {
			po := map[string]interface{}{"operation": "edit"}
			for k, v := range r {
				po[k] = v
			}
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Prompt: "Make the icon blue.", Files: []provider.ImageFile{qpURL("https://example.com/source.svg")},
				ProviderOptions: qpQuiver(po),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects SVG editing with $name
func TestTSPortEditRejectsRequests(t *testing.T) {
	mask := qpURL("https://example.com/mask.svg")
	rows := []struct {
		name    string
		modelID string
		n       int
		mask    *provider.ImageFile
	}{
		{"an unsupported model", "arrow-1", 1, nil},
		{"multiple outputs", "arrow-2", 2, nil},
		{"a mask", "arrow-2", 1, &mask},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			qpReject(t, r.modelID, &provider.ImageGenerateOptions{
				Prompt: "Make the icon blue.", N: qpIntp(r.n), Mask: r.mask,
				Files:           []provider.ImageFile{qpURL("https://example.com/source.svg")},
				ProviderOptions: qpQuiver(map[string]interface{}{"operation": "edit"}),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects generation and vectorization options for SVG editing: %j
func TestTSPortEditRejectsGenerateOptions(t *testing.T) {
	rows := []map[string]interface{}{
		{"instructions": "Use a flat style."},
		{"attributes": map[string]interface{}{"viewBox": map[string]interface{}{"minX": 0, "minY": 0, "width": 10, "height": 10}}},
		{"topP": 0.9}, {"presencePenalty": 0.2}, {"autoCrop": true}, {"targetSize": 1024},
	}
	for _, r := range rows {
		b, _ := json.Marshal(r)
		t.Run(string(b), func(t *testing.T) {
			po := map[string]interface{}{"operation": "edit"}
			for k, v := range r {
				po[k] = v
			}
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
				Prompt: "Make the icon blue.", Files: []provider.ImageFile{qpURL("https://example.com/source.svg")},
				ProviderOptions: qpQuiver(po),
			}, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects edit-only options for %s
func TestTSPortRejectsEditOnlyOptions(t *testing.T) {
	for _, op := range []string{"generate", "vectorize", "animate"} {
		t.Run(op, func(t *testing.T) {
			opts := &provider.ImageGenerateOptions{
				Prompt:          "Draw a square icon.",
				ProviderOptions: qpQuiver(map[string]interface{}{"operation": op, "maxReviewSteps": 1}),
			}
			if op != "generate" {
				opts.Files = []provider.ImageFile{qpURL("https://example.com/source.svg")}
			}
			qpReject(t, "arrow-2", opts, true, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects more than 16 reference images for arrow-1.1-max
func TestTSPortGenerateRejectsSeventeenReferences(t *testing.T) {
	files := make([]provider.ImageFile, 17)
	for i := range files {
		files[i] = qpURL("https://example.com/reference-" + strconv.Itoa(i+1) + ".png")
	}
	m, _ := qpModel(t, "arrow-1.1-max")
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "Draw a square icon.", Files: files})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("error = %T %v, want InvalidArgumentError", err, err)
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects output budgets above the limit for %s
func TestTSPortRejectsOutputBudgetAboveLimit(t *testing.T) {
	for _, id := range []string{"arrow-2", "arrow-2-telos"} {
		t.Run(id, func(t *testing.T) {
			qpReject(t, id, &provider.ImageGenerateOptions{
				Prompt: "Draw a square icon.", ProviderOptions: qpQuiver(map[string]interface{}{"maxOutputTokens": 65537}),
			}, false, "supports at most 65536 output tokens")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > retains the four-reference limit for %s
func TestTSPortRetainsFourReferenceLimit(t *testing.T) {
	for _, id := range []string{"arrow-1", "arrow-1.0", "arrow-1.1"} {
		t.Run(id, func(t *testing.T) {
			files := make([]provider.ImageFile, 5)
			for i := range files {
				files[i] = qpURL("https://example.com/reference.png")
			}
			qpReject(t, id, &provider.ImageGenerateOptions{Prompt: "Draw a square icon.", Files: files}, false, "supports up to 4 reference images")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects invalid Arrow 2 options: %j
func TestTSPortRejectsInvalidArrow2Options(t *testing.T) {
	vb := func(w, h int) map[string]interface{} {
		return map[string]interface{}{"viewBox": map[string]interface{}{"minX": 0, "minY": 0, "width": w, "height": h}}
	}
	rows := map[string]map[string]interface{}{
		"reasoningEffort none": {"reasoningEffort": "none"},
		"viewBox width 0":      {"attributes": vb(0, 100)},
		"viewBox height -1":    {"attributes": vb(100, -1)},
	}
	for name, po := range rows {
		t.Run(name, func(t *testing.T) {
			qpReject(t, "arrow-2", &provider.ImageGenerateOptions{Prompt: "Draw a square icon.", ProviderOptions: qpQuiver(po)}, false, "")
		})
	}
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > rejects vectorization batching instead of silently returning fewer outputs
func TestTSPortVectorizeRejectsBatching(t *testing.T) {
	qpReject(t, "arrow-2", &provider.ImageGenerateOptions{
		Prompt: "Draw a square icon.", N: qpIntp(2), Files: []provider.ImageFile{qpURL("https://example.com/logo.png")},
		ProviderOptions: qpQuiver(map[string]interface{}{"operation": "vectorize"}),
	}, false, "Set maxImagesPerCall to 1")
}

// TS: packages/quiverai/src/quiverai-provider.test.ts :: createQuiverAI > fails fast when vectorize is requested without an input image
func TestTSPortVectorizeRequiresImage(t *testing.T) {
	m, _ := qpModel(t, "arrow-1")
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{
		ProviderOptions: qpQuiver(map[string]interface{}{"operation": "vectorize"}),
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("error = %T %v, want InvalidArgumentError", err, err)
	}
}

func qpErrServer(t *testing.T, status int, body string) *ImageModel {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return NewImageModel(New(Config{APIKey: "k", BaseURL: srv.URL}), "arrow-1")
}

// TS: packages/quiverai/src/quiverai-image-model.test.ts :: quiveraiFailedResponseHandler > maps QuiverAI error envelopes into API call errors
func TestTSPortFailedResponseEnvelope(t *testing.T) {
	m := qpErrServer(t, 429, `{"status":429,"code":"rate_limit","message":"Slow down.","request_id":"req_1"}`)
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "x"})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %T %v, want ProviderError", err, err)
	}
	if !strings.Contains(pe.Message, "Slow down.") || pe.StatusCode != 429 || !pe.IsRetryable() {
		t.Fatalf("message=%q status=%d retryable=%v", pe.Message, pe.StatusCode, pe.IsRetryable())
	}
	d, ok := pe.Data.(quiverAPIError)
	if !ok || d.Code != "rate_limit" || d.RequestID != "req_1" {
		t.Fatalf("Data = %#v", pe.Data)
	}
}

// TS: packages/quiverai/src/quiverai-image-model.test.ts :: quiveraiFailedResponseHandler > marks client errors as non-retryable
func TestTSPortFailedResponseClientErrorNotRetryable(t *testing.T) {
	m := qpErrServer(t, 400, `{"status":400,"code":"bad_request","message":"Prompt is invalid.","request_id":"req_2"}`)
	_, err := m.DoGenerate(t.Context(), &provider.ImageGenerateOptions{Prompt: "x"})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %T %v, want ProviderError", err, err)
	}
	if pe.IsRetryable() || pe.StatusCode != 400 || !strings.Contains(pe.Message, "Prompt is invalid.") {
		t.Fatalf("message=%q status=%d retryable=%v", pe.Message, pe.StatusCode, pe.IsRetryable())
	}
}
