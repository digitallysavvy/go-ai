package xai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r112provportStr(s string) *string { return &s }

type r112provportCall struct {
	method, path string
	body         map[string]interface{}
}

// r112provportServer serves the image endpoints with one JSON response and
// the generated image files, and records every request.
type r112provportServer struct {
	*httptest.Server
	mu    sync.Mutex
	calls []r112provportCall
}

// response may contain %BASE%, replaced by the server URL (image URLs).
func r112provportNewServer(t *testing.T, response string) *r112provportServer {
	t.Helper()
	s := &r112provportServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		s.mu.Lock()
		s.calls = append(s.calls, r112provportCall{r.Method, r.URL.Path, body})
		s.mu.Unlock()
		switch r.URL.Path {
		case "/images/generations", "/images/edits":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, strings.ReplaceAll(response, "%BASE%", s.URL))
		case "/images/generated.png":
			_, _ = io.WriteString(w, "first-image")
		case "/images/generated-2.png":
			_, _ = io.WriteString(w, "second-image")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *r112provportServer) sent() []r112provportCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]r112provportCall(nil), s.calls...)
}

func r112provportGenerate(t *testing.T, s *r112provportServer, xaiOptions interface{}, files []provider.ImageFile) (*types.ImageResult, error) {
	t.Helper()
	model := NewImageModel(New(Config{APIKey: "k", BaseURL: s.URL}), ModelGrokImagineImage)
	n := 1
	opts := &provider.ImageGenerateOptions{Prompt: "A cute baby sea otter", N: &n, Files: files}
	if xaiOptions != nil {
		opts.ProviderOptions = map[string]interface{}{"xai": xaiOptions}
	}
	return model.DoGenerate(context.Background(), opts)
}

func r112provportMetaJSON(t *testing.T, res *types.ImageResult) interface{} {
	t.Helper()
	raw, err := json.Marshal(res.ProviderMetadata)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	_ = json.Unmarshal(raw, &out)
	return out
}

const r112provportB64 = `{"data":[{"b64_json":"dGVzdA=="}]}`

// TS cb13b44329 it.each(['url', 'b64_json']) 'should pass %s responseFormat
// provider option' (typed and map option forms).
func TestR112provportResponseFormatSent(t *testing.T) {
	url := "url"
	b64 := "b64_json"
	for _, format := range []string{"url", "b64_json"} {
		for form, options := range map[string]interface{}{
			"map":   map[string]interface{}{"responseFormat": format},
			"typed": &XAIImageProviderOptions{ResponseFormat: map[string]*string{"url": &url, "b64_json": &b64}[format]},
		} {
			t.Run(format+"/"+form, func(t *testing.T) {
				s := r112provportNewServer(t, r112provportB64)
				res, err := r112provportGenerate(t, s, options, nil)
				if err != nil {
					t.Fatal(err)
				}
				want := []r112provportCall{{"POST", "/images/generations", map[string]interface{}{
					"model": "grok-imagine-image", "prompt": "A cute baby sea otter", "n": float64(1), "response_format": format}}}
				if got := s.sent(); !reflect.DeepEqual(got, want) {
					t.Errorf("requests = %+v, want %+v", got, want)
				}
				if string(res.Images[0]) != "test" {
					t.Errorf("image = %q", res.Images[0])
				}
				if got := r112provportMetaJSON(t, res); !reflect.DeepEqual(got, map[string]interface{}{"xai": map[string]interface{}{"images": []interface{}{map[string]interface{}{}}}}) {
					t.Errorf("metadata = %v", got)
				}
			})
		}
	}
}

// 'should pass responseFormat provider option for editing'.
func TestR112provportResponseFormatSentForEditing(t *testing.T) {
	s := r112provportNewServer(t, r112provportB64)
	_, err := r112provportGenerate(t, s, map[string]interface{}{"responseFormat": "url"},
		[]provider.ImageFile{{Type: "url", URL: "https://example.com/input.png"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []r112provportCall{{"POST", "/images/edits", map[string]interface{}{
		"model": "grok-imagine-image", "prompt": "A cute baby sea otter", "n": float64(1), "response_format": "url",
		"image": map[string]interface{}{"url": "https://example.com/input.png", "type": "image_url"}}}}
	if got := s.sent(); !reflect.DeepEqual(got, want) {
		t.Errorf("requests = %+v, want %+v", got, want)
	}
}

// 'should download url responses and include each url in providerMetadata'
// and 'should download url responses when responseFormat is not set'.
func TestR112provportUrlResponsesDownloadedWithMetadata(t *testing.T) {
	s := r112provportNewServer(t, `{"data":[{"url":"%BASE%/images/generated.png","revised_prompt":"A revised prompt"},{"url":"%BASE%/images/generated-2.png"}],"usage":{"cost_in_usd_ticks":400000000}}`)
	res, err := r112provportGenerate(t, s, map[string]interface{}{"responseFormat": "url"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var seq []string
	for _, c := range s.sent() {
		seq = append(seq, c.method+" "+c.path)
	}
	if !reflect.DeepEqual(seq, []string{"POST /images/generations", "GET /images/generated.png", "GET /images/generated-2.png"}) {
		t.Errorf("requests = %v", seq)
	}
	if len(res.Images) != 2 || string(res.Images[0]) != "first-image" || string(res.Images[1]) != "second-image" {
		t.Errorf("images = %q", res.Images)
	}
	want := map[string]interface{}{"xai": map[string]interface{}{
		"images": []interface{}{
			map[string]interface{}{"revisedPrompt": "A revised prompt", "url": s.URL + "/images/generated.png"},
			map[string]interface{}{"url": s.URL + "/images/generated-2.png"},
		},
		"costInUsdTicks": float64(400000000),
	}}
	if got := r112provportMetaJSON(t, res); !reflect.DeepEqual(got, want) {
		t.Errorf("metadata = %v, want %v", got, want)
	}

	// No responseFormat: b64_json is requested, a URL response is still downloaded.
	s = r112provportNewServer(t, `{"data":[{"url":"%BASE%/images/generated.png"}]}`)
	res, err = r112provportGenerate(t, s, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body := s.sent()[0].body; body["response_format"] != "b64_json" {
		t.Errorf("response_format = %v", body["response_format"])
	}
	want = map[string]interface{}{"xai": map[string]interface{}{"images": []interface{}{map[string]interface{}{"url": s.URL + "/images/generated.png"}}}}
	if string(res.Images[0]) != "first-image" || !reflect.DeepEqual(r112provportMetaJSON(t, res), want) {
		t.Errorf("image = %q, metadata = %v", res.Images[0], r112provportMetaJSON(t, res))
	}
}

const r112provportFileOutput = `{"file_id":"file_123","filename":"otter.jpg","expires_at":1800003600,"public_url":"https://files-cdn.example.com/token/file_123.jpg","public_url_expires_at":1800003600}`

// it.each(['b64_json', 'url']) 'should send storage_options and return
// fileOutput with %s' (typed and map option forms).
func TestR112provportStorageOptionsSentAndFileOutputReturned(t *testing.T) {
	exp := 3600
	for _, format := range []string{"b64_json", "url"} {
		for form, storage := range map[string]interface{}{
			"map":   map[string]interface{}{"filename": "otter.jpg", "expiresAfter": 3600, "publicUrl": true},
			"typed": &XAIImageStorageOptions{Filename: "otter.jpg", ExpiresAfter: &exp, PublicURL: true},
		} {
			t.Run(format+"/"+form, func(t *testing.T) {
				item := `{"b64_json":"dGVzdA==","file_output":` + r112provportFileOutput + `}`
				if format == "url" {
					item = `{"url":"%BASE%/images/generated.png","file_output":` + r112provportFileOutput + `}`
				}
				s := r112provportNewServer(t, `{"data":[`+item+`]}`)
				res, err := r112provportGenerate(t, s, map[string]interface{}{"responseFormat": format, "storageOptions": storage}, nil)
				if err != nil {
					t.Fatal(err)
				}
				wantBody := map[string]interface{}{
					"model": "grok-imagine-image", "prompt": "A cute baby sea otter", "n": float64(1), "response_format": format,
					"storage_options": map[string]interface{}{"filename": "otter.jpg", "expires_after": float64(3600), "public_url": true},
				}
				if got := s.sent()[0].body; !reflect.DeepEqual(got, wantBody) {
					t.Errorf("body = %v, want %v", got, wantBody)
				}
				wantImage := "test"
				wantItem := map[string]interface{}{"fileOutput": map[string]interface{}{
					"fileId": "file_123", "filename": "otter.jpg", "expiresAt": float64(1800003600),
					"publicUrl": "https://files-cdn.example.com/token/file_123.jpg", "publicUrlExpiresAt": float64(1800003600)}}
				if format == "url" {
					wantImage = "first-image"
					wantItem["url"] = s.URL + "/images/generated.png"
				}
				if string(res.Images[0]) != wantImage {
					t.Errorf("image = %q, want %q", res.Images[0], wantImage)
				}
				if got := r112provportMetaJSON(t, res); !reflect.DeepEqual(got, map[string]interface{}{"xai": map[string]interface{}{"images": []interface{}{wantItem}}}) {
					t.Errorf("metadata = %v", got)
				}
			})
		}
	}
}

// 'should send storage_options for editing and return one fileOutput per image'.
func TestR112provportStorageOptionsForEditing(t *testing.T) {
	s := r112provportNewServer(t, `{"data":[{"b64_json":"dGVzdA==","file_output":{"file_id":"file_1","filename":"dog.png"}},`+
		`{"b64_json":"dGVzdA==","file_output":{"file_id":"file_2","filename":"dog.png","public_url_error":"Failed to create public URL: quota"}}]}`)
	model := NewImageModel(New(Config{APIKey: "k", BaseURL: s.URL}), ModelGrokImagineImage)
	n := 2
	res, err := model.DoGenerate(context.Background(), &provider.ImageGenerateOptions{
		Prompt: "Turn the cat into a dog", N: &n, Files: []provider.ImageFile{{Type: "url", URL: "https://example.com/input.png"}},
		ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{
			"storageOptions": map[string]interface{}{"filename": "dog.png", "publicUrl": map[string]interface{}{"expiresAfter": 86400}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := r112provportCall{"POST", "/images/edits", map[string]interface{}{
		"model": "grok-imagine-image", "prompt": "Turn the cat into a dog", "n": float64(2), "response_format": "b64_json",
		"storage_options": map[string]interface{}{"filename": "dog.png", "public_url": map[string]interface{}{"expires_after": float64(86400)}},
		"image":           map[string]interface{}{"url": "https://example.com/input.png", "type": "image_url"}}}
	if got := s.sent()[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("request = %+v, want %+v", got, want)
	}
	wantMeta := map[string]interface{}{"xai": map[string]interface{}{"images": []interface{}{
		map[string]interface{}{"fileOutput": map[string]interface{}{"fileId": "file_1", "filename": "dog.png"}},
		map[string]interface{}{"fileOutput": map[string]interface{}{"fileId": "file_2", "filename": "dog.png", "publicUrlError": "Failed to create public URL: quota"}},
	}}}
	if got := r112provportMetaJSON(t, res); !reflect.DeepEqual(got, wantMeta) {
		t.Errorf("metadata = %v", got)
	}
}

// it.each([[false, false], [{}, {}], [{expiresAfter: 3600}, {expires_after: 3600}]])
// 'should send publicUrl %j as public_url %j' (Q10: {} is sent as {}), in the
// map form, the typed struct form and the typed pointer form.
func TestR112provportPublicURLForms(t *testing.T) {
	exp := 3600
	for _, tc := range []struct {
		name   string
		forms  []interface{}
		public interface{}
	}{
		{"false", []interface{}{false}, false},
		{"empty object", []interface{}{map[string]interface{}{}, XAIImagePublicURLOptions{}, &XAIImagePublicURLOptions{}}, map[string]interface{}{}},
		{"expiresAfter 3600", []interface{}{map[string]interface{}{"expiresAfter": 3600}, XAIImagePublicURLOptions{ExpiresAfter: &exp}, &XAIImagePublicURLOptions{ExpiresAfter: &exp}},
			map[string]interface{}{"expires_after": float64(3600)}},
	} {
		for i, form := range tc.forms {
			t.Run(tc.name+"/"+reflect.TypeOf(form).String(), func(t *testing.T) {
				_ = i
				s := r112provportNewServer(t, r112provportB64)
				if _, err := r112provportGenerate(t, s, map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "otter.jpg", "publicUrl": form}}, nil); err != nil {
					t.Fatal(err)
				}
				want := map[string]interface{}{"filename": "otter.jpg", "public_url": tc.public}
				if got := s.sent()[0].body["storage_options"]; !reflect.DeepEqual(got, want) {
					t.Errorf("storage_options = %#v, want %#v", got, want)
				}
			})
		}
	}
}

// The typed struct as a whole, with a nested typed storage option: the same
// request as the map form.
func TestR112provportTypedAndMapOptionFormsAgree(t *testing.T) {
	exp, pub := 7200, 86400
	typed := &XAIImageProviderOptions{ResponseFormat: r112provportStr("b64_json"),
		StorageOptions: &XAIImageStorageOptions{Filename: "f.png", ExpiresAfter: &exp, PublicURL: XAIImagePublicURLOptions{ExpiresAfter: &pub}}}
	mapped := map[string]interface{}{"responseFormat": "b64_json", "storageOptions": map[string]interface{}{
		"filename": "f.png", "expiresAfter": 7200, "publicUrl": map[string]interface{}{"expiresAfter": 86400}}}
	var bodies []map[string]interface{}
	for _, options := range []interface{}{typed, mapped} {
		s := r112provportNewServer(t, r112provportB64)
		if _, err := r112provportGenerate(t, s, options, nil); err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, s.sent()[0].body)
	}
	if !reflect.DeepEqual(bodies[0], bodies[1]) {
		t.Errorf("typed %v != map %v", bodies[0], bodies[1])
	}
	if want := map[string]interface{}{"filename": "f.png", "expires_after": float64(7200), "public_url": map[string]interface{}{"expires_after": float64(86400)}}; !reflect.DeepEqual(bodies[0]["storage_options"], want) {
		t.Errorf("storage_options = %v", bodies[0]["storage_options"])
	}
}

// 'should return storageError when xAI could not store the image'.
func TestR112provportStorageErrorReturned(t *testing.T) {
	s := r112provportNewServer(t, `{"data":[{"b64_json":"dGVzdA==","storage_error":"Failed to store file"}]}`)
	res, err := r112provportGenerate(t, s, map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "otter.jpg"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Images[0]) != "test" {
		t.Errorf("image = %q", res.Images[0])
	}
	want := map[string]interface{}{"xai": map[string]interface{}{"images": []interface{}{map[string]interface{}{"storageError": "Failed to store file"}}}}
	if got := r112provportMetaJSON(t, res); !reflect.DeepEqual(got, want) {
		t.Errorf("metadata = %v", got)
	}
}

// it.each 'should reject storageOptions with %s before HTTP' (the six TS rows)
// and the further rows the zod schema implies: null members, wrong types,
// the upper bounds, a non-integer, a bad responseFormat. Every row is an
// invalid-provider-options error and zero requests, in the map and the typed
// forms.
func TestR112provportInvalidStorageOptionsRejectedBeforeHTTP(t *testing.T) {
	over, under := 2_592_001, 3599
	cases := []struct {
		name    string
		options interface{}
	}{
		{"a missing filename", map[string]interface{}{"storageOptions": map[string]interface{}{}}},
		{"an empty filename", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": ""}}},
		{"expiresAfter under one hour", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "expiresAfter": 3599}}},
		{"expiresAfter over 30 days", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "expiresAfter": 2_592_001}}},
		{"publicUrl.expiresAfter under one hour", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": map[string]interface{}{"expiresAfter": 3599}}}},
		{"a publicUrl that is not a boolean or object", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": "yes"}}},
		{"publicUrl.expiresAfter over 30 days", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": map[string]interface{}{"expiresAfter": 2_592_001}}}},
		{"a fractional expiresAfter", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "expiresAfter": 3600.5}}},
		{"a fractional publicUrl.expiresAfter", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": map[string]interface{}{"expiresAfter": 3600.5}}}},
		{"a string expiresAfter", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "expiresAfter": "3600"}}},
		{"a null expiresAfter", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "expiresAfter": nil}}},
		{"a null publicUrl", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": nil}}},
		{"a null publicUrl.expiresAfter", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": map[string]interface{}{"expiresAfter": nil}}}},
		{"a null filename", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": nil}}},
		{"a numeric filename", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": 1}}},
		{"a null storageOptions", map[string]interface{}{"storageOptions": nil}},
		{"a string storageOptions", map[string]interface{}{"storageOptions": "otter.jpg"}},
		{"an array storageOptions", map[string]interface{}{"storageOptions": []interface{}{}}},
		{"a numeric publicUrl", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": 1}}},
		{"an array publicUrl", map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "publicUrl": []interface{}{}}}},
		{"an unknown responseFormat", map[string]interface{}{"responseFormat": "png"}},
		{"a null responseFormat", map[string]interface{}{"responseFormat": nil}},
		{"a numeric responseFormat", map[string]interface{}{"responseFormat": 1}},
		{"typed expiresAfter under one hour", &XAIImageProviderOptions{StorageOptions: &XAIImageStorageOptions{Filename: "a", ExpiresAfter: &under}}},
		{"typed publicUrl.expiresAfter over 30 days", &XAIImageProviderOptions{StorageOptions: &XAIImageStorageOptions{Filename: "a", PublicURL: XAIImagePublicURLOptions{ExpiresAfter: &over}}}},
		{"typed missing filename", &XAIImageProviderOptions{StorageOptions: &XAIImageStorageOptions{}}},
		{"typed publicUrl string", &XAIImageProviderOptions{StorageOptions: &XAIImageStorageOptions{Filename: "a", PublicURL: "yes"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := r112provportNewServer(t, r112provportB64)
			_, err := r112provportGenerate(t, s, tc.options, nil)
			if err == nil || !strings.Contains(err.Error(), "invalid xai provider options") {
				t.Errorf("error = %v, want invalid xai provider options", err)
			}
			if n := len(s.sent()); n != 0 {
				t.Errorf("%d requests sent", n)
			}
			// The batch path validates the same options before any request.
			b := NewBatch(New(Config{APIKey: "k", BaseURL: s.URL}))
			_, _, _, berr := b.prepareBatchRequest(provider.BatchV4Request{Type: provider.BatchRequestTypeImage, Image: &provider.ImageBatchV4Request{
				ID: "i", ModelID: "grok-imagine-image", Options: provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: map[string]interface{}{"xai": tc.options}}}})
			if berr == nil {
				t.Errorf("batch accepted invalid options")
			}
		})
	}
}

// Boundary values are accepted: 3600 and 2592000 on both fields, and an
// integer written as 3600.0 (JS reads it as 3600).
func TestR112provportExpiresAfterBoundsAccepted(t *testing.T) {
	for _, v := range []interface{}{3600, 2_592_000, 3600.0} {
		s := r112provportNewServer(t, r112provportB64)
		options := map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "a", "expiresAfter": v, "publicUrl": map[string]interface{}{"expiresAfter": v}}}
		if _, err := r112provportGenerate(t, s, options, nil); err != nil {
			t.Errorf("%v: %v", v, err)
		}
	}
}

func r112provportBatchImage(t *testing.T, options map[string]interface{}) (string, map[string]interface{}, []types.Warning) {
	t.Helper()
	b := NewBatch(New(Config{APIKey: "k"}))
	endpoint, body, warnings, err := b.prepareBatchRequest(provider.BatchV4Request{Type: provider.BatchRequestTypeImage, Image: &provider.ImageBatchV4Request{
		ID: "image-1", ModelID: "grok-imagine-image", Options: provider.ImageGenerateOptions{Prompt: "A red panda", ProviderOptions: map[string]interface{}{"xai": options}}}})
	if err != nil {
		t.Fatal(err)
	}
	return endpoint, body, warnings
}

// xai-batch.test.ts 'keeps b64_json and warns when an image request sets
// responseFormat url' (and b64_json: no warning).
func TestR112provportBatchResponseFormatUrlWarned(t *testing.T) {
	_, body, warnings := r112provportBatchImage(t, map[string]interface{}{"responseFormat": "url"})
	if body["response_format"] != "b64_json" {
		t.Errorf("response_format = %v", body["response_format"])
	}
	want := []types.Warning{{Type: "unsupported", Feature: "providerOptions.xai.responseFormat", Details: "Batch image requests always use `b64_json`."}}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings = %+v", warnings)
	}
	_, body, warnings = r112provportBatchImage(t, map[string]interface{}{"responseFormat": "b64_json"})
	if body["response_format"] != "b64_json" || len(warnings) != 0 {
		t.Errorf("b64_json: %v %+v", body["response_format"], warnings)
	}
}

// 'warns about and does not send storageOptions for image requests'.
func TestR112provportBatchStorageOptionsWarnedNotSent(t *testing.T) {
	_, body, warnings := r112provportBatchImage(t, map[string]interface{}{"storageOptions": map[string]interface{}{"filename": "panda.jpg", "publicUrl": true}})
	if _, ok := body["storage_options"]; ok {
		t.Errorf("storage_options sent: %v", body)
	}
	if body["response_format"] != "b64_json" {
		t.Errorf("response_format = %v", body["response_format"])
	}
	want := []types.Warning{{Type: "unsupported", Feature: "providerOptions.xai.storageOptions"}}
	if !reflect.DeepEqual(warnings, want) {
		t.Errorf("warnings = %+v", warnings)
	}
	// Both options, with the other unsupported-setting warnings first (size,
	// seed, mask), then responseFormat, then storageOptions.
	_, _, warnings = r112provportBatchImage(t, map[string]interface{}{"responseFormat": "url", "storageOptions": map[string]interface{}{"filename": "p"}})
	if len(warnings) != 2 || warnings[0].Feature != "providerOptions.xai.responseFormat" || warnings[1].Feature != "providerOptions.xai.storageOptions" {
		t.Errorf("warnings = %+v", warnings)
	}
}
