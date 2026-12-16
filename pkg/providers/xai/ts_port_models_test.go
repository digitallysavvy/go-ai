package xai

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of the model accessor, capability and validation cases of
// xai-image-model.test.ts, xai-speech-model.test.ts and
// xai-video-model.test.ts.

func tsXAINoHTTPProvider(t *testing.T, sent *int) *Provider {
	t.Helper()
	client := &http.Client{Transport: tsRoundTripFunc(func(*http.Request) (*http.Response, error) {
		*sent++
		return nil, errors.New("no HTTP expected")
	})}
	return New(Config{APIKey: "test-api-key", BaseURL: "https://api.example.com", HTTPClient: client})
}

// TS: packages/xai/src/xai-image-model.test.ts :: XaiImageModel > constructor > should expose correct provider and model information
func TestTSPortXAIImageConstructorExposesProviderAndModel(t *testing.T) {
	m := NewImageModel(New(Config{APIKey: "test-api-key"}), "grok-imagine-image")
	if m.Provider() != "xai.image" {
		t.Errorf("Provider() = %q", m.Provider())
	}
	if m.ModelID() != "grok-imagine-image" {
		t.Errorf("ModelID() = %q", m.ModelID())
	}
	if m.SpecificationVersion() != "v4" {
		t.Errorf("SpecificationVersion() = %q", m.SpecificationVersion())
	}
	if m.MaxImagesPerCall() != 3 {
		t.Errorf("MaxImagesPerCall() = %d", m.MaxImagesPerCall())
	}
	if f := m.SupportsFileInputs(); f == nil || !*f {
		t.Errorf("SupportsFileInputs() = %v, want true", f)
	}
	if k := m.SupportsMaskInputs(); k == nil || *k {
		t.Errorf("SupportsMaskInputs() = %v, want false", k)
	}
}

// TS: packages/xai/src/xai-image-model.test.ts :: XaiImageModel > capabilities > advertises file=$supportsFileInputs and mask=$supportsMaskInputs for $modelId
func TestTSPortXAIImageCapabilities(t *testing.T) {
	trueV, falseV := true, false
	for _, c := range []struct {
		id         string
		file, mask *bool // nil is TS undefined
	}{
		{"grok-imagine-image", &trueV, &falseV},
		{"grok-imagine-image-2.0", &trueV, &falseV},
		{"custom-image-model", nil, nil},
	} {
		t.Run(c.id, func(t *testing.T) {
			m := NewImageModel(New(Config{APIKey: "k", BaseURL: "https://api.example.com"}), c.id)
			same := func(got, want *bool) bool {
				if got == nil || want == nil {
					return got == want
				}
				return *got == *want
			}
			if got := m.SupportsFileInputs(); !same(got, c.file) {
				t.Errorf("SupportsFileInputs() = %v, want %v", got, c.file)
			}
			if got := m.SupportsMaskInputs(); !same(got, c.mask) {
				t.Errorf("SupportsMaskInputs() = %v, want %v", got, c.mask)
			}
		})
	}
}

// TS: packages/xai/src/xai-image-model.test.ts :: XaiImageModel > doGenerate > storageOptions > should reject storageOptions with %s before HTTP
func TestTSPortXAIImageRejectsInvalidStorageOptions(t *testing.T) {
	for _, c := range []struct {
		name    string
		options map[string]interface{}
	}{
		{"a missing filename", map[string]interface{}{}},
		{"an empty filename", map[string]interface{}{"filename": ""}},
		{"expiresAfter under one hour", map[string]interface{}{"filename": "otter.jpg", "expiresAfter": 3599}},
		{"expiresAfter over 30 days", map[string]interface{}{"filename": "otter.jpg", "expiresAfter": 2592001}},
		{"publicUrl.expiresAfter under one hour", map[string]interface{}{"filename": "otter.jpg", "publicUrl": map[string]interface{}{"expiresAfter": 3599}}},
		{"a publicUrl that is not a boolean or object", map[string]interface{}{"filename": "otter.jpg", "publicUrl": "yes"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			sent := 0
			m := NewImageModel(tsXAINoHTTPProvider(t, &sent), "grok-imagine-image")
			n := 1
			_, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
				Prompt: "A cute baby sea otter", N: &n,
				ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{"storageOptions": c.options}},
			})
			if err == nil || !strings.Contains(err.Error(), "invalid xai provider options") {
				t.Fatalf("err = %v, want it to contain 'invalid xai provider options'", err)
			}
			if sent != 0 {
				t.Fatalf("requests = %d, want 0", sent)
			}
		})
	}
}

// TS: packages/xai/src/xai-speech-model.test.ts :: XaiSpeechModel > should expose correct provider and model information
func TestTSPortXAISpeechExposesProviderAndModel(t *testing.T) {
	// TS builds the model with no model id: modelId is ''. The Go provider
	// accessor builds the same model.
	m, err := New(Config{APIKey: "test-api-key"}).SpeechModel("")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != "xai.speech" || m.ModelID() != "" || m.SpecificationVersion() != "v4" {
		t.Fatalf("provider=%q modelId=%q spec=%q, want xai.speech, empty, v4", m.Provider(), m.ModelID(), m.SpecificationVersion())
	}
}

func tsXAIVideoStartErr(t *testing.T, modelID string, xaiOpts map[string]interface{}) (int, error) {
	t.Helper()
	sent := 0
	m := NewVideoModel(tsXAINoHTTPProvider(t, &sent), modelID)
	_, err := m.DoStart(context.Background(), &provider.VideoModelV3StartOptions{VideoModelV3CallOptions: provider.VideoModelV3CallOptions{
		Prompt: "A chicken flying into the sunset", ProviderOptions: map[string]interface{}{"xai": xaiOpts},
	}})
	return sent, err
}

// TS: packages/xai/src/xai-video-model.test.ts :: XaiVideoModel > doStart > should reject more than 3 preset reference voices
func TestTSPortXAIVideoRejectsMoreThanThreeVoices(t *testing.T) {
	_, err := tsXAIVideoStartErr(t, "grok-imagine-video-1.5", map[string]interface{}{
		"mode": "reference-to-video", "referenceImageUrls": []interface{}{"https://example.com/ref1.jpg"},
		"referenceVoiceIds": []interface{}{"ara", "eve", "leo", "rex"},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
	}
}

// TS: packages/xai/src/xai-video-model.test.ts :: XaiVideoModel > doStart > should reject empty-string preset reference voice ids
func TestTSPortXAIVideoRejectsEmptyVoiceIDs(t *testing.T) {
	_, err := tsXAIVideoStartErr(t, "grok-imagine-video-1.5", map[string]interface{}{
		"mode": "reference-to-video", "referenceImageUrls": []interface{}{"https://example.com/ref1.jpg"},
		"referenceVoiceIds": []interface{}{""},
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
	}
}

// TS: packages/xai/src/xai-video-model.test.ts :: XaiVideoModel > upload delivery > omits signed URLs from validation error causes
func TestTSPortXAIVideoOmitsSignedURLsFromValidationErrors(t *testing.T) {
	sent, err := tsXAIVideoStartErr(t, "grok-imagine-video", map[string]interface{}{
		"output":     map[string]interface{}{"uploadUrl": "https://storage.example.com/video.mp4?signature=secret"},
		"resolution": "invalid",
	})
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
	}
	if ia.Cause != nil {
		t.Errorf("Cause = %v, want nil", ia.Cause)
	}
	if strings.Contains(err.Error(), "signature=secret") {
		t.Errorf("error text %q contains the signed URL", err.Error())
	}
	if sent != 0 {
		t.Errorf("requests = %d, want 0", sent)
	}
}

// TS: packages/xai/src/xai-video-model.test.ts :: XaiVideoModel > doStatus > should preserve the $requestId request ID as a URL path segment
func TestTSPortXAIVideoStatusPreservesDotRequestIDs(t *testing.T) {
	for _, c := range []struct{ requestID, encoded string }{{".", "%252E"}, {"..", "%252E%252E"}} {
		t.Run(c.requestID, func(t *testing.T) {
			var got string
			client := &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				got = r.URL.String()
				return nil, errors.New("stop")
			})}
			m := NewVideoModel(New(Config{APIKey: "k", BaseURL: "https://api.example.com", HTTPClient: client}), "grok-imagine-video")
			_, _ = m.DoStatus(context.Background(), &provider.VideoModelV3StatusOptions{Operation: []byte(`{"requestId":"` + c.requestID + `"}`)})
			if want := "https://api.example.com/videos/" + c.encoded; got != want {
				t.Fatalf("status URL = %q, want %q", got, want)
			}
		})
	}
}
