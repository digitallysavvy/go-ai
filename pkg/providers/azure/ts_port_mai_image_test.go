package azure

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

const (
	tsPortMaiGenerationsURL = "https://test-resource.services.ai.azure.com/mai/v1/images/generations"
	tsPortMaiEditsURL       = "https://test-resource.services.ai.azure.com/mai/v1/images/edits"
	tsPortOpenAIImagesURL   = "https://test-resource.openai.azure.com/openai/v1/images/generations?api-version=v1"
	tsPortMaiResponseBody   = `{"created":1791229019,"model":"MAI-Image-2.6-Flash","size":"768x768","usage":{"num_output_tokens":576,"num_input_text_tokens":10,"num_input_image_tokens":0},"data":[{"b64_json":"iVBORw0KGgo="}]}`
	tsPortOpenAIImageBody   = `{"data":[{"b64_json":"aGk="}]}`
)

type tsPortFormPart struct {
	name, filename, contentType string
	data                        []byte
}

type tsPortImageRec struct {
	tsPortRecorder
	parts []tsPortFormPart
}

func tsPortParseParts(contentType string, raw []byte) []tsPortFormPart {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		return nil
	}
	var out []tsPortFormPart
	mr := multipart.NewReader(strings.NewReader(string(raw)), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return out
		}
		data, _ := io.ReadAll(part)
		out = append(out, tsPortFormPart{part.FormName(), part.FileName(), part.Header.Get("Content-Type"), data})
	}
}

func (r *tsPortImageRec) json(t *testing.T) map[string]interface{} {
	t.Helper()
	_, _, body := r.last()
	var out map[string]interface{}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("request body %q is not JSON: %v", body, err)
	}
	return out
}

func (r *tsPortImageRec) field(name string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.parts {
		if p.name == name && p.filename == "" {
			return string(p.data), true
		}
	}
	return "", false
}

func (r *tsPortImageRec) fileParts(name string) []tsPortFormPart {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []tsPortFormPart
	for _, p := range r.parts {
		if p.name == name && p.filename != "" {
			out = append(out, p)
		}
	}
	return out
}

// tsPortImageSetup is the TS setup() of azure-mai-image-model.test.ts.
func tsPortImageSetup(t *testing.T, cfg Config, respond func() *http.Response) (*Provider, *tsPortImageRec) {
	t.Helper()
	rec := &tsPortImageRec{}
	if respond == nil {
		respond = func() *http.Response { return azureJSONResponse(200, tsPortMaiResponseBody, nil) }
	}
	client := &http.Client{Transport: azureRoundTripper(func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		rec.mu.Lock()
		rec.calls++
		rec.url = req.URL.String()
		rec.header = req.Header.Clone()
		rec.body = string(raw)
		rec.parts = tsPortParseParts(req.Header.Get("Content-Type"), raw)
		rec.mu.Unlock()
		return respond(), nil
	})}
	if cfg.ResourceName == "" && cfg.BaseURL == "" {
		cfg.ResourceName = "test-resource"
	}
	if cfg.APIKey == "" && cfg.ADTokenProvider == nil {
		cfg.APIKey = "test-key"
	}
	cfg.HTTPClient = client
	return mustNewProvider(t, cfg), rec
}

func tsPortOpenAIImage() *http.Response { return azureJSONResponse(200, tsPortOpenAIImageBody, nil) }

func tsPortImage(t *testing.T, p *Provider, id string, opts provider.ImageGenerateOptions) (*types.ImageResult, error) {
	t.Helper()
	m, err := p.Image(id)
	if err != nil {
		t.Fatal(err)
	}
	if opts.Prompt == "" {
		opts.Prompt = "A red apple"
	}
	return m.DoGenerate(context.Background(), &opts)
}

func tsPortPNG() []byte { return []byte{137, 80, 78, 71} }

func tsPortHasWarning(ws []types.Warning, want types.Warning) bool {
	for _, w := range ws {
		if w == want {
			return true
		}
	}
	return false
}

const tsPortBackgroundDetails = "The MAI image API supports 'transparent' and 'opaque' backgrounds."

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > routes %s with api=%s to %s
func TestTSPortAzureMaiImageRoutes(t *testing.T) {
	for _, tc := range []struct {
		id, api string
		mai     bool
	}{
		{"MAI-Image-2.6", "", true}, {"mai-image-2.6-flash", "", true}, {"MAI-Image-2.5-Pro", "", true},
		{"MAI-Image-2.7", "", true}, {"mai-image-2.7-flash", "", true}, {"gpt-image-1", "", false},
		{"mai-image-custom", "", false}, {"MAI-Image-2.6", "openai", false}, {"my-mai-deployment", "mai", true},
	} {
		t.Run(tc.id+"/"+tc.api, func(t *testing.T) {
			p, rec := tsPortImageSetup(t, Config{}, func() *http.Response {
				if tc.mai {
					return azureJSONResponse(200, tsPortMaiResponseBody, nil)
				}
				return tsPortOpenAIImage()
			})
			opts := provider.ImageGenerateOptions{}
			if tc.api != "" {
				opts.ProviderOptions = tsPortAzureOpts(map[string]interface{}{"api": tc.api})
			}
			if _, err := tsPortImage(t, p, tc.id, opts); err != nil {
				t.Fatal(err)
			}
			want := tsPortOpenAIImagesURL
			if tc.mai {
				want = tsPortMaiGenerationsURL
			}
			if url, _, _ := rec.last(); url != want {
				t.Fatalf("url = %q, want %q", url, want)
			}
		})
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > advertises MAI capabilities by model ID
func TestTSPortAzureMaiImageCapabilities(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, nil)
	mai, _ := p.ImageModel("MAI-Image-2.6")
	if n := mai.(interface{ MaxImagesPerCall() int }).MaxImagesPerCall(); n != 1 {
		t.Errorf("MaxImagesPerCall = %d", n)
	}
	if f := provider.ImageModelSupportsFileInputs(mai); f == nil || !*f {
		t.Errorf("supportsFileInputs = %v, want true", f)
	}
	if m := provider.ImageModelSupportsMaskInputs(mai); m == nil || *m {
		t.Errorf("supportsMaskInputs = %v, want false", m)
	}
	other, _ := p.ImageModel("my-dalle-deployment")
	if f := provider.ImageModelSupportsFileInputs(other); f != nil {
		t.Errorf("non-MAI supportsFileInputs = %v, want unknown", *f)
	}
	if m := provider.ImageModelSupportsMaskInputs(other); m != nil {
		t.Errorf("non-MAI supportsMaskInputs = %v, want unknown", *m)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > warns about MAI-only options on the OpenAI API
func TestTSPortAzureMaiImageWarnsMaiOnlyOptionsOnOpenAI(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, tsPortOpenAIImage)
	res, err := tsPortImage(t, p, "gpt-image-1", provider.ImageGenerateOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"webGrounding": true})})
	if err != nil {
		t.Fatal(err)
	}
	if !tsPortHasWarning(res.Warnings, tsPortUnsupported("providerOptions.azure.webGrounding", "This option requires the MAI image API.")) {
		t.Fatalf("warnings = %#v", res.Warnings)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > accepts OpenAI options under the azure key on the OpenAI API
func TestTSPortAzureMaiImageAcceptsOpenAIOptionsUnderAzureKey(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, tsPortOpenAIImage)
	if _, err := tsPortImage(t, p, "gpt-image-1", provider.ImageGenerateOptions{ProviderOptions: map[string]interface{}{
		"openai": map[string]interface{}{"quality": "low", "background": "opaque"},
		"azure":  map[string]interface{}{"quality": "high"},
	}}); err != nil {
		t.Fatal(err)
	}
	body := rec.json(t)
	if body["quality"] != "high" || body["background"] != "opaque" {
		t.Fatalf("body = %v", body)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > accepts OpenAI image edit options under the azure key %s
func TestTSPortAzureMaiImageAcceptsOpenAIEditOptionsUnderAzureKey(t *testing.T) {
	for name, openai := range map[string]map[string]interface{}{
		"alone":                     nil,
		"overriding openai options": {"inputFidelity": "low", "markup": "data:image/png;base64,AQID", "background": "opaque"},
	} {
		t.Run(name, func(t *testing.T) {
			p, rec := tsPortImageSetup(t, Config{}, tsPortOpenAIImage)
			po := map[string]interface{}{"azure": map[string]interface{}{"inputFidelity": "high", "markup": "data:image/png;base64,iVBORw=="}}
			if openai != nil {
				po["openai"] = openai
			}
			res, err := tsPortImage(t, p, "gpt-image-2.6-flare", provider.ImageGenerateOptions{
				Files:           []provider.ImageFile{{Type: "file", Data: []byte{137, 80, 78, 71}, MediaType: "image/png"}},
				ProviderOptions: po,
			})
			if err != nil {
				t.Fatal(err)
			}
			if url, _, _ := rec.last(); url != "https://test-resource.openai.azure.com/openai/v1/images/edits?api-version=v1" {
				t.Fatalf("url = %q", url)
			}
			if v, _ := rec.field("input_fidelity"); v != "high" {
				t.Errorf("input_fidelity = %q", v)
			}
			bg, has := rec.field("background")
			if openai != nil && (!has || bg != "opaque") || openai == nil && has {
				t.Errorf("background = %q (present %v), want opaque only when the openai options set it", bg, has)
			}
			markup := rec.fileParts("markup")
			if len(markup) != 1 || markup[0].contentType != "image/png" || !reflect.DeepEqual(markup[0].data, tsPortPNG()) {
				t.Errorf("markup = %+v", markup)
			}
			tsPortWarningsEqual(t, res.Warnings, nil)
		})
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > sends %s (api=%s) background %s to the OpenAI API without warnings
func TestTSPortAzureMaiImageSendsBackgroundToOpenAI(t *testing.T) {
	for _, tc := range [][3]string{{"gpt-image-1", "", "auto"}, {"gpt-image-1", "", "transparent"}, {"MAI-Image-2.7", "openai", "auto"}, {"MAI-Image-2.7", "openai", "opaque"}} {
		t.Run(strings.Join(tc[:], "/"), func(t *testing.T) {
			p, rec := tsPortImageSetup(t, Config{}, tsPortOpenAIImage)
			azure := map[string]interface{}{"background": tc[2]}
			if tc[1] != "" {
				azure["api"] = tc[1]
			}
			res, err := tsPortImage(t, p, tc[0], provider.ImageGenerateOptions{ProviderOptions: tsPortAzureOpts(azure)})
			if err != nil {
				t.Fatal(err)
			}
			if url, _, _ := rec.last(); url != tsPortOpenAIImagesURL {
				t.Fatalf("url = %q", url)
			}
			if rec.json(t)["background"] != tc[2] {
				t.Fatalf("body = %v", rec.json(t))
			}
			tsPortWarningsEqual(t, res.Warnings, nil)
		})
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > sends background to OpenAI image edits without warnings
func TestTSPortAzureMaiImageSendsBackgroundToOpenAIEdits(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, tsPortOpenAIImage)
	res, err := tsPortImage(t, p, "gpt-image-1", provider.ImageGenerateOptions{
		Files:           []provider.ImageFile{{Type: "file", Data: tsPortPNG(), MediaType: "image/png"}},
		ProviderOptions: tsPortAzureOpts(map[string]interface{}{"background": "auto"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := rec.field("background"); !ok || v != "auto" {
		t.Fatalf("background = %q (present %v)", v, ok)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > advertises background only for MAI-Image-2.7 models
//
// The Go catalog row has webGrounding and background; autoAspectRatio follows
// webGrounding by construction (see azureModelRow), so the TS autoAspectRatio
// cell is asserted through webGrounding.
func TestTSPortAzureMaiImageAdvertisesBackgroundOnlyFor27(t *testing.T) {
	for _, id := range []string{"mai-image-2.7", "mai-image-2.7-flash"} {
		row, ok := getAzureModelEntry(id)
		if !ok || !row.webGrounding || !row.background {
			t.Errorf("%s = %+v (found %v), want webGrounding and background", id, row, ok)
		}
	}
	for _, id := range []string{"mai-image-2.5", "mai-image-2.6", "mai-image-2.6-flash"} {
		row, ok := getAzureModelEntry(id)
		if !ok || row.background {
			t.Errorf("%s = %+v (found %v), want background false", id, row, ok)
		}
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > accepts unrelated azure provider options for %s
func TestTSPortAzureMaiImageAcceptsUnrelatedOptions(t *testing.T) {
	for _, id := range []string{"MAI-Image-2.6", "gpt-image-1"} {
		t.Run(id, func(t *testing.T) {
			p, _ := tsPortImageSetup(t, Config{}, func() *http.Response {
				if strings.HasPrefix(id, "MAI") {
					return azureJSONResponse(200, tsPortMaiResponseBody, nil)
				}
				return tsPortOpenAIImage()
			})
			res, err := tsPortImage(t, p, id, provider.ImageGenerateOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"someFutureOption": "value"})})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Images) != 1 {
				t.Fatalf("images = %d", len(res.Images))
			}
		})
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: API routing > round-trips through workflow serialization
func TestTSPortAzureMaiImageWorkflowRoundTrip(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, nil)
	m, err := p.ImageModel("MAI-Image-2.6")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := deserializeImageModel(m.(provider.SerializableModel).Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if restored.ModelID() != "MAI-Image-2.6" {
		t.Errorf("ModelID = %q", restored.ModelID())
	}
	if n := restored.(interface{ MaxImagesPerCall() int }).MaxImagesPerCall(); n != 1 {
		t.Errorf("MaxImagesPerCall = %d", n)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > sends width, height, and MAI options
func TestTSPortAzureMaiImageSendsWidthHeightAndOptions(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	if _, err := tsPortImage(t, p, "MAI-Image-2.6-Flash", provider.ImageGenerateOptions{
		Size: "1536x1024", ProviderOptions: tsPortAzureOpts(map[string]interface{}{"autoAspectRatio": true, "webGrounding": false}),
	}); err != nil {
		t.Fatal(err)
	}
	url, h, _ := rec.last()
	if url != tsPortMaiGenerationsURL || h.Get("Api-Key") != "test-key" || !strings.Contains(h.Get("User-Agent"), "ai-sdk-azure/") {
		t.Errorf("url %q api-key %q user-agent %q (TS pins version 0.0.0-test, Go reports its own)", url, h.Get("Api-Key"), h.Get("User-Agent"))
	}
	want := map[string]interface{}{"model": "MAI-Image-2.6-Flash", "prompt": "A red apple", "width": 1536.0, "height": 1024.0, "auto_aspect_ratio": true, "web_grounding": false}
	if got := rec.json(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %v, want %v", got, want)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > drops background auto for %s (api=%s) with a warning
func TestTSPortAzureMaiImageDropsBackgroundAuto(t *testing.T) {
	for _, tc := range [][2]string{{"MAI-Image-2.7-Flash", ""}, {"my-mai-deployment", "mai"}} {
		t.Run(tc[0], func(t *testing.T) {
			p, rec := tsPortImageSetup(t, Config{}, nil)
			azure := map[string]interface{}{"background": "auto"}
			if tc[1] != "" {
				azure["api"] = tc[1]
			}
			res, err := tsPortImage(t, p, tc[0], provider.ImageGenerateOptions{ProviderOptions: tsPortAzureOpts(azure)})
			if err != nil {
				t.Fatal(err)
			}
			if url, _, _ := rec.last(); url != tsPortMaiGenerationsURL {
				t.Fatalf("url = %q", url)
			}
			if _, has := rec.json(t)["background"]; has {
				t.Fatalf("body = %v, want no background", rec.json(t))
			}
			tsPortWarningsEqual(t, res.Warnings, []types.Warning{tsPortUnsupported("providerOptions.azure.background", tsPortBackgroundDetails)})
		})
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > rejects invalid background values
func TestTSPortAzureMaiImageRejectsInvalidBackground(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	_, err := tsPortImage(t, p, "MAI-Image-2.7", provider.ImageGenerateOptions{ProviderOptions: tsPortAzureOpts(map[string]interface{}{"background": "translucent"})})
	if err == nil {
		t.Fatal("expected an error")
	}
	if rec.count() != 0 {
		t.Fatalf("%d requests were sent", rec.count())
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > omits dimensions when neither size nor aspect ratio is set
func TestTSPortAzureMaiImageOmitsDimensions(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	if _, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{}); err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"model": "MAI-Image-2.6", "prompt": "A red apple"}; !reflect.DeepEqual(rec.json(t), want) {
		t.Fatalf("body = %v, want %v", rec.json(t), want)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > maps aspect ratio to dimensions
func TestTSPortAzureMaiImageMapsAspectRatio(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	if _, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{AspectRatio: "16:9"}); err != nil {
		t.Fatal(err)
	}
	if b := rec.json(t); b["width"] != 1360.0 || b["height"] != 768.0 {
		t.Fatalf("body = %v", b)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > prefers size over aspect ratio
func TestTSPortAzureMaiImagePrefersSizeOverAspectRatio(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	res, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{Size: "1024x1024", AspectRatio: "16:9"})
	if err != nil {
		t.Fatal(err)
	}
	if b := rec.json(t); b["width"] != 1024.0 || b["height"] != 1024.0 {
		t.Fatalf("body = %v", b)
	}
	if !tsPortHasWarning(res.Warnings, tsPortUnsupported("aspectRatio", "aspectRatio is ignored when size is set.")) {
		t.Fatalf("warnings = %#v", res.Warnings)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > warns about unsupported call options
func TestTSPortAzureMaiImageWarnsUnsupportedCallOptions(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, nil)
	seed := 42
	res, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{Seed: &seed})
	if err != nil {
		t.Fatal(err)
	}
	tsPortWarningsEqual(t, res.Warnings, []types.Warning{{Type: "unsupported", Feature: "seed"}})
}

func tsPortImageBytes(res *types.ImageResult) [][]byte {
	if len(res.Images) > 0 {
		return res.Images
	}
	return [][]byte{res.Image}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > sends one request per image when called with n > 1
func TestTSPortAzureMaiImageOneRequestPerImage(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	n := 2
	res, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{N: &n})
	if err != nil {
		t.Fatal(err)
	}
	if rec.count() != 2 {
		t.Fatalf("%d requests, want 2", rec.count())
	}
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgo=")
	if got := tsPortImageBytes(res); !reflect.DeepEqual(got, [][]byte{png, png}) {
		t.Fatalf("images = %v", got)
	}
	if res.Usage.InputTokens != 20 || res.Usage.OutputTokens != 1152 || res.Usage.TotalTokens != 1172 {
		t.Fatalf("usage = %+v", res.Usage)
	}
	raw, _ := json.Marshal(res.ProviderMetadata)
	var meta struct {
		Azure struct {
			Images []interface{} `json:"images"`
		} `json:"azure"`
	}
	_ = json.Unmarshal(raw, &meta)
	if len(meta.Azure.Images) != 2 {
		t.Fatalf("providerMetadata = %s", raw)
	}
	tsPortWarningsEqual(t, res.Warnings, nil)
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > returns images, usage, and provider metadata
func TestTSPortAzureMaiImageReturnsImagesUsageMetadata(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, nil)
	res, err := tsPortImage(t, p, "MAI-Image-2.6-Flash", provider.ImageGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	png, _ := base64.StdEncoding.DecodeString("iVBORw0KGgo=")
	if got := tsPortImageBytes(res); !reflect.DeepEqual(got, [][]byte{png}) {
		t.Errorf("images = %v", got)
	}
	if res.Usage.InputTokens != 10 || res.Usage.OutputTokens != 576 || res.Usage.TotalTokens != 586 {
		t.Errorf("usage = %+v", res.Usage)
	}
	raw, _ := json.Marshal(res.ProviderMetadata)
	var got interface{}
	_ = json.Unmarshal(raw, &got)
	var want interface{}
	_ = json.Unmarshal([]byte(`{"azure":{"images":[{"created":1791229019,"size":"768x768","textTokens":10,"imageTokens":0}]}}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("providerMetadata = %s", raw)
	}
	if res.Response == nil || res.Response.ModelID != "MAI-Image-2.6-Flash" {
		t.Errorf("response = %#v", res.Response)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > tolerates responses without usage
func TestTSPortAzureMaiImageToleratesMissingUsage(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, func() *http.Response { return azureJSONResponse(200, `{"data":[{"b64_json":"aGk="}]}`, nil) })
	res, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage.InputTokens != 0 || res.Usage.OutputTokens != 0 || res.Usage.TotalTokens != 0 {
		t.Errorf("usage = %+v, want unset", res.Usage)
	}
	raw, _ := json.Marshal(res.ProviderMetadata)
	if string(raw) != `{"azure":{"images":[{}]}}` {
		t.Errorf("providerMetadata = %s", raw)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > surfaces API error messages
func TestTSPortAzureMaiImageSurfacesAPIErrorMessage(t *testing.T) {
	const message = "Model does not support request parameter value supplied: 'width' must be at least 768 pixels."
	p, _ := tsPortImageSetup(t, Config{}, func() *http.Response {
		b, _ := json.Marshal(map[string]interface{}{"error": map[string]interface{}{"code": "unsupported_request_value", "message": message}})
		return azureJSONResponse(400, string(b), nil)
	})
	_, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{Size: "512x512"})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) || perr.StatusCode != 400 || perr.Message != message {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > keeps the status and raw body for %s error body
func TestTSPortAzureMaiImageKeepsStatusAndRawErrorBody(t *testing.T) {
	for _, tc := range []struct {
		name, body, contentType string
		status                  int
	}{
		{"an HTML", "<html><body>Bad Gateway</body></html>", "text/html", 502},
		{"an empty", "", "text/plain", 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := tsPortImageSetup(t, Config{}, func() *http.Response {
				return azureJSONResponse(tc.status, tc.body, map[string]string{"Content-Type": tc.contentType})
			})
			_, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{})
			var perr *providererrors.ProviderError
			if !errors.As(err, &perr) || perr.StatusCode != tc.status || perr.ResponseBody != tc.body {
				t.Fatalf("err = %v (status/body: %+v)", err, perr)
			}
		})
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: generations > uses maiBaseURL when set
func TestTSPortAzureMaiImageUsesMaiBaseURL(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{MaiBaseURL: "https://proxy.example.com/mai/v1/"}, nil)
	if _, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != "https://proxy.example.com/mai/v1/images/generations" {
		t.Fatalf("url = %q", url)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: edits > sends reference images as repeated multipart fields
func TestTSPortAzureMaiImageEditsSendReferenceImages(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	res, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{
		Prompt: "Combine both apples", Size: "1024x1024",
		Files: []provider.ImageFile{
			{Type: "file", Data: []byte{1, 2, 3}, MediaType: "image/png"},
			{Type: "file", Data: []byte{1, 2, 3}, MediaType: "image/jpeg"}, // TS passes the base64 string AQID
		},
		Mask:            &provider.ImageFile{Type: "file", Data: []byte{4}, MediaType: "image/png"},
		ProviderOptions: tsPortAzureOpts(map[string]interface{}{"webGrounding": true}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortMaiEditsURL {
		t.Fatalf("url = %q", url)
	}
	for k, want := range map[string]string{"model": "MAI-Image-2.6", "prompt": "Combine both apples", "width": "1024", "height": "1024", "web_grounding": "true"} {
		if v, ok := rec.field(k); !ok || v != want {
			t.Errorf("field %s = %q (present %v), want %q", k, v, ok, want)
		}
	}
	if len(rec.fileParts("mask")) != 0 {
		t.Errorf("a mask part was sent")
	}
	images := rec.fileParts("image")
	var got [][2]string
	for _, im := range images {
		got = append(got, [2]string{im.filename, im.contentType})
	}
	if want := [][2]string{{"image-1.png", "image/png"}, {"image-2.jpg", "image/jpeg"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("image parts = %v, want %v", got, want)
	}
	if !tsPortHasWarning(res.Warnings, tsPortUnsupported("mask", "MAI image edits do not support masks.")) {
		t.Errorf("warnings = %#v", res.Warnings)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: edits > sends background as a form field
func TestTSPortAzureMaiImageEditsSendBackground(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	if _, err := tsPortImage(t, p, "MAI-Image-2.7-Flash", provider.ImageGenerateOptions{
		Files:           []provider.ImageFile{{Type: "file", Data: []byte{1}, MediaType: "image/png"}},
		ProviderOptions: tsPortAzureOpts(map[string]interface{}{"background": "transparent"}),
	}); err != nil {
		t.Fatal(err)
	}
	if url, _, _ := rec.last(); url != tsPortMaiEditsURL {
		t.Fatalf("url = %q", url)
	}
	if v, _ := rec.field("background"); v != "transparent" {
		t.Fatalf("background = %q", v)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: edits > drops background auto from edits with a warning
func TestTSPortAzureMaiImageEditsDropBackgroundAuto(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	res, err := tsPortImage(t, p, "MAI-Image-2.7", provider.ImageGenerateOptions{
		Files:           []provider.ImageFile{{Type: "file", Data: []byte{1}, MediaType: "image/png"}},
		ProviderOptions: tsPortAzureOpts(map[string]interface{}{"background": "auto"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := rec.field("background"); has {
		t.Errorf("background form field sent")
	}
	if !tsPortHasWarning(res.Warnings, tsPortUnsupported("providerOptions.azure.background", tsPortBackgroundDetails)) {
		t.Errorf("warnings = %#v", res.Warnings)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: edits > sums text and image input tokens for edits
func TestTSPortAzureMaiImageEditsSumInputTokens(t *testing.T) {
	p, _ := tsPortImageSetup(t, Config{}, func() *http.Response {
		return azureJSONResponse(200, `{"created":1791229019,"model":"MAI-Image-2.6-Flash","size":"1024x1024","usage":{"num_output_tokens":1024,"num_input_text_tokens":252,"num_input_image_tokens":1600},"data":[{"b64_json":"iVBORw0KGgo="}]}`, nil)
	})
	res, err := tsPortImage(t, p, "MAI-Image-2.6-Flash", provider.ImageGenerateOptions{Files: []provider.ImageFile{
		{Type: "file", Data: []byte{1}, MediaType: "image/png"}, {Type: "file", Data: []byte{2}, MediaType: "image/png"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage.InputTokens != 1852 || res.Usage.OutputTokens != 1024 || res.Usage.TotalTokens != 2876 {
		t.Errorf("usage = %+v", res.Usage)
	}
	raw, _ := json.Marshal(res.ProviderMetadata)
	var got, want interface{}
	_ = json.Unmarshal(raw, &got)
	_ = json.Unmarshal([]byte(`{"azure":{"images":[{"created":1791229019,"size":"1024x1024","textTokens":252,"imageTokens":1600}]}}`), &want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("providerMetadata = %s", raw)
	}
}

// TS: packages/azure/src/azure-mai-image-model.test.ts :: dimensionsForAspectRatio > maps %s
func TestTSPortAzureMaiDimensionsForAspectRatio(t *testing.T) {
	for _, tc := range []struct {
		ratio string
		w, h  float64
		ok    bool
	}{
		{"1:1", 1024, 1024, true}, {"16:9", 1360, 768, true}, {"9:16", 768, 1360, true},
		{"4:3", 1168, 880, true}, {"21:9", 1792, 768, true}, {"0:1", 0, 0, false}, {"wide", 0, 0, false},
	} {
		t.Run(tc.ratio, func(t *testing.T) {
			w, h, ok := azureMaiDimensionsForAspectRatio(tc.ratio)
			if ok != tc.ok || (ok && (w != tc.w || h != tc.h)) {
				t.Fatalf("dimensions(%q) = %v, %v, %v; want %v, %v, %v", tc.ratio, w, h, ok, tc.w, tc.h, tc.ok)
			}
		})
	}
}

// Go idiom: the SDK's validated, DNS-pinned downloader fetches URL reference
// images and cannot be pointed at a fake transport, so the https URL of TS is
// a data: URL (same downloader, same media type handling). That the abort
// signal reaches the download is asserted by the aborted-download test below.
// TS: packages/azure/src/azure-mai-image-model.test.ts :: edits > downloads URL reference images with the abort signal
func TestTSPortAzureMaiImageDownloadsURLReferenceImages(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	_, err := tsPortImage(t, p, "MAI-Image-2.6", provider.ImageGenerateOptions{
		Files: []provider.ImageFile{{Type: "url", URL: "data:image/png;base64,AQ=="}},
	})
	if err != nil {
		t.Fatal(err)
	}
	images := rec.fileParts("image")
	if len(images) != 1 || images[0].contentType != "image/png" || string(images[0].data) != "\x01" {
		t.Fatalf("image parts = %+v", images)
	}
}

// Go idiom: the context is cancelled before the call (the TS test aborts while
// the download is pending); the download fails with the cancellation and no
// MAI request is made.
// TS: packages/azure/src/azure-mai-image-model.test.ts :: edits > stops before the MAI request when a download is aborted
func TestTSPortAzureMaiImageStopsBeforeRequestWhenDownloadAborted(t *testing.T) {
	p, rec := tsPortImageSetup(t, Config{}, nil)
	m, err := p.Image("MAI-Image-2.6")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("aborted"))
	_, err = m.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "A red apple",
		Files: []provider.ImageFile{{Type: "url", URL: "https://example.com/apple.png"}}})
	if err == nil || !strings.Contains(err.Error(), "aborted") && !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the abort", err)
	}
	if rec.calls != 0 {
		t.Fatalf("MAI requests = %d, want 0", rec.calls)
	}
}
