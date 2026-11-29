package prodia

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS parseMultipart: no output image part throws "Prodia multipart response
// missing output image"; a legacy imageUrl in the job part is not an image.
func TestR102clscNoLegacyImageURLFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "multipart/form-data; boundary=b")
		_, _ = w.Write([]byte("--b\r\nContent-Disposition: form-data; name=\"job\"\r\nContent-Type: application/json\r\n\r\n{\"id\":\"j\",\"imageUrl\":\"https://example.com/x.png\"}\r\n--b--\r\n"))
	}))
	defer srv.Close()
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).ImageModel("inference.flux-fast.schnell.txt2img.v2")
	res, err := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "p"})
	if err == nil || !strings.Contains(err.Error(), "Prodia multipart response missing output image") {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

var r102clscBoundary = regexp.MustCompile(`--[0-9a-f]{40,}`)

type r102clscOpts struct {
	Steps *int `json:"steps,omitempty"`
}

// r102clscRun calls the image, video and language entry points against a
// server that answers 500 and returns the error text and request body of each.
func r102clscRun(t *testing.T, value interface{}, set bool) map[string]string {
	t.Helper()
	var mu sync.Mutex
	var last string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = string(b)
		mu.Unlock()
		w.WriteHeader(500)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	var po map[string]interface{}
	if set {
		po = map[string]interface{}{"prodia": value}
	}
	out := map[string]string{}
	record := func(name string, err error) {
		mu.Lock()
		defer mu.Unlock()
		out[name] = r102clscBoundary.ReplaceAllString(fmt.Sprintf("%T %v | %s", err, err, last), "--B")
		last = ""
	}
	ctx := context.Background()
	im, _ := p.ImageModel("inference.flux-fast.schnell.txt2img.v2")
	_, err := im.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: po})
	record("image", err)
	vm, _ := p.VideoModel("inference.wan2-2.lightning.txt2vid.v0")
	_, err = vm.DoGenerate(ctx, &provider.VideoModelV3CallOptions{Prompt: "p", ProviderOptions: po})
	record("video", err)
	lm, _ := p.LanguageModel("")
	_, err = lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "p"}, ProviderOptions: po})
	record("language", err)
	return out
}

// Class A: typed nil pointers, nil maps and nil slices are absent.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	want := r102clscRun(t, nil, false)
	var nilMap map[string]interface{}
	for name, v := range map[string]interface{}{
		"typed nil ptr":      (*r102clscOpts)(nil),
		"typed nil image":    (*ProdiaImageProviderOptions)(nil),
		"typed nil video":    (*ProdiaVideoProviderOptions)(nil),
		"typed nil language": (*ProdiaLanguageProviderOptions)(nil),
		"nil map":            nilMap,
		"nil slice":          []interface{}(nil),
		"untyped nil":        nil,
		"zero image":         &ProdiaImageProviderOptions{},
		"zero video":         &ProdiaVideoProviderOptions{},
		"zero language":      &ProdiaLanguageProviderOptions{},
	} {
		got := r102clscRun(t, v, true)
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s / %s:\n got  %s\n want %s", name, k, got[k], w)
			}
		}
	}
}

// Class B: zod strips "Steps" / "STYLEPRESET" / "AspectRatio" / "Resolution".
func TestR102clscOptionKeysAreCaseExact(t *testing.T) {
	absent := r102clscRun(t, nil, false)
	folded := r102clscRun(t, map[string]interface{}{"Steps": 3, "WIDTH": 512, "StylePreset": "anime", "AspectRatio": "1:1", "Resolution": "720p", "Progressive": true}, true)
	for k, w := range absent {
		if folded[k] != w {
			t.Errorf("%s: case-folded key applied:\n got  %s\n want %s", k, folded[k], w)
		}
	}
	exact := r102clscRun(t, map[string]interface{}{"steps": 3, "resolution": "720p"}, true)
	if exact["image"] == absent["image"] || exact["video"] == absent["video"] {
		t.Errorf("exact keys not applied: %v", exact)
	}
}

// Class C: typed structs equal their maps, in body and validation errors.
func TestR102clscTypedMatchesMap(t *testing.T) {
	steps, width, preset, prog := 3, 512, "anime", true
	typed := r102clscRun(t, &ProdiaImageProviderOptions{Steps: &steps, Width: &width, StylePreset: &preset, Progressive: &prog, Loras: []string{"a"}}, true)
	asMap := r102clscRun(t, map[string]interface{}{"steps": 3, "width": 512, "stylePreset": "anime", "progressive": true, "loras": []interface{}{"a"}}, true)
	if typed["image"] != asMap["image"] {
		t.Errorf("image typed %s\nmap %s", typed["image"], asMap["image"])
	}
	typedV := r102clscRun(t, &ProdiaVideoProviderOptions{Resolution: "720p"}, true)
	mapV := r102clscRun(t, map[string]interface{}{"resolution": "720p"}, true)
	if typedV["video"] != mapV["video"] {
		t.Errorf("video typed %s\nmap %s", typedV["video"], mapV["video"])
	}
	// Invalid values are rejected the same way (the typed form used to skip
	// validation).
	zero, bad := 0, "nope"
	for name, pair := range map[string][3]interface{}{
		"steps":       {&ProdiaImageProviderOptions{Steps: &zero}, map[string]interface{}{"steps": 0}, "image"},
		"stylePreset": {&ProdiaImageProviderOptions{StylePreset: &bad}, map[string]interface{}{"stylePreset": "nope"}, "image"},
		"loras":       {&ProdiaImageProviderOptions{Loras: []string{"a", "b", "c", "d"}}, map[string]interface{}{"loras": []interface{}{"a", "b", "c", "d"}}, "image"},
		"aspectRatio": {&ProdiaLanguageProviderOptions{AspectRatio: "7:3"}, map[string]interface{}{"aspectRatio": "7:3"}, "language"},
	} {
		a := r102clscRun(t, pair[0], true)[pair[2].(string)]
		b := r102clscRun(t, pair[1], true)[pair[2].(string)]
		if a != b || !strings.Contains(a, "InvalidArgumentError") {
			t.Errorf("%s: typed %s\nmap %s", name, a, b)
		}
	}
}
