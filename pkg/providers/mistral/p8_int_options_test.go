package mistral

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func p8NumberKinds(n int) map[string]interface{} {
	return map[string]interface{}{
		"int":         n,
		"int64":       int64(n),
		"float64":     float64(n),
		"json.Number": json.Number(strconv.Itoa(n)),
	}
}

func p8JSONBody(t *testing.T, r *http.Request) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		t.Errorf("decode body: %v", err)
	}
	return body
}

// Go integer literals are numeric provider options: embedding
// outputDimension, chat documentImageLimit/documentPageLimit, transcription
// temperature and targetStreamingDelayMs.
func TestP8IntegerProviderOptionsReachTheWire(t *testing.T) {
	for kind, v := range p8NumberKinds(512) {
		t.Run("outputDimension/"+kind, func(t *testing.T) {
			var body map[string]interface{}
			p := newMistralProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				body = p8JSONBody(t, r)
				return mistralJSONResponse(`{"data":[{"embedding":[0.1]}],"usage":{"prompt_tokens":1}}`), nil
			})
			_, _ = NewEmbeddingModel(p, "mistral-embed").DoEmbedMany(context.Background(), []string{"a"}, &provider.EmbedModelOptions{
				ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"outputDimension": v}},
			})
			if body["output_dimension"] != float64(512) {
				t.Fatalf("output_dimension = %#v", body["output_dimension"])
			}
		})
	}
	for kind, v := range p8NumberKinds(3) {
		t.Run("documentLimits/"+kind, func(t *testing.T) {
			var body map[string]interface{}
			p := newMistralProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				body = p8JSONBody(t, r)
				return mistralJSONResponse(`{"id":"x","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`), nil
			})
			_, _ = NewLanguageModel(p, "mistral-large-latest").DoGenerate(context.Background(), &provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"},
				ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{
					"documentImageLimit": v, "documentPageLimit": v,
				}},
			})
			if body["document_image_limit"] != float64(3) || body["document_page_limit"] != float64(3) {
				t.Fatalf("body = %#v", body)
			}
		})
	}
	for kind, v := range p8NumberKinds(1) {
		t.Run("transcription temperature/"+kind, func(t *testing.T) {
			fields := map[string][]string{}
			p := newMistralProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
				mr := multipart.NewReader(r.Body, params["boundary"])
				for {
					part, err := mr.NextPart()
					if err != nil {
						break
					}
					b, _ := io.ReadAll(part)
					fields[part.FormName()] = append(fields[part.FormName()], string(b))
				}
				return mistralJSONResponse(`{"model":"voxtral-mini-latest","text":"hi"}`), nil
			})
			_, err := NewTranscriptionModel(p, "voxtral-mini-latest").DoTranscribe(context.Background(), &provider.TranscriptionOptions{
				Audio: []byte("x"), MimeType: "audio/wav",
				ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"temperature": v}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := fields["temperature"]; len(got) != 1 || got[0] != "1" {
				t.Fatalf("temperature = %v", got)
			}
		})
	}
	for kind, v := range p8NumberKinds(400) {
		t.Run("transcription targetStreamingDelayMs/"+kind, func(t *testing.T) {
			p := newMistralProviderWithTransport(t, func(r *http.Request) (*http.Response, error) {
				_, _ = io.Copy(io.Discard, r.Body)
				return mistralJSONResponse(`{"model":"voxtral-mini-latest","text":"hi"}`), nil
			})
			res, err := NewTranscriptionModel(p, "voxtral-mini-latest").DoTranscribe(context.Background(), &provider.TranscriptionOptions{
				Audio: []byte("x"), MimeType: "audio/wav",
				ProviderOptions: map[string]interface{}{"mistral": map[string]interface{}{"targetStreamingDelayMs": v}},
			})
			if err != nil {
				t.Fatal(err)
			}
			// the REST endpoint reports the realtime-only option as unsupported
			found := false
			for _, w := range res.Warnings {
				found = found || w.Feature == "providerOptions.mistral.targetStreamingDelayMs"
			}
			if !found {
				t.Fatalf("warnings = %#v; targetStreamingDelayMs %v was dropped", res.Warnings, v)
			}
		})
	}
}
