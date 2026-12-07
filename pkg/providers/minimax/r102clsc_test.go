package minimax

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func r102clscVideoBody(t *testing.T, po map[string]interface{}) (string, error) {
	t.Helper()
	opts, err := extractVideoProviderOptions(po)
	if err != nil {
		return "", err
	}
	model := newVideoModel(New(Config{APIKey: "k", VideoBaseURL: "http://127.0.0.1:1"}), ModelH3)
	body, _, _, err := model.buildRequestBody(minimaxDefaultCallOptions(po), opts)
	if err != nil {
		return "", err
	}
	return providerutils.StringifyOrdered(body, minimaxVideoBodyOrder), nil
}

func r102clscImageBody(t *testing.T, po map[string]interface{}) (string, error) {
	t.Helper()
	image := `{"url":"IMAGE_URL","size":"1024x1024"}`
	srv, calls, mu := r91toolsImageServer(t, func() (int, string) {
		return 200, `{"data":[` + image + `],"output_format":"png","request_id":"r"}`
	}, nil)
	_, err := r91toolsImageModel(srv).DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "p", ProviderOptions: po})
	mu.Lock()
	defer mu.Unlock()
	if err != nil || len(*calls) == 0 {
		return "", err
	}
	return (*calls)[0].body, err
}

// Class A: typed nil pointers, nil maps and nil slices are absent.
func TestR102clscNilOptionsAreAbsent(t *testing.T) {
	wantV, err := r102clscVideoBody(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantI, _ := r102clscImageBody(t, nil)
	var nilMap map[string]interface{}
	var nilSlice []string
	for name, v := range map[string]interface{}{
		"typed nil video": (*VideoModelOptions)(nil),
		"typed nil image": (*MiniMaxImageModelOptions)(nil),
		"nil map":         nilMap,
		"untyped nil":     nil,
		"zero video":      &VideoModelOptions{},
		"zero image":      &MiniMaxImageModelOptions{},
		"nil slice field": &VideoModelOptions{ReferenceAudioUrls: nilSlice},
	} {
		po := map[string]interface{}{"minimax": v}
		if got, err := r102clscVideoBody(t, po); err != nil || got != wantV {
			t.Errorf("video %s: %s err %v, want %s", name, got, err, wantV)
		}
		if got, err := r102clscImageBody(t, po); err != nil || got != wantI {
			t.Errorf("image %s: %s err %v, want %s", name, got, err, wantI)
		}
	}
}

// Class B: zod matches keys exactly; "RESOLUTION" and "Ratio" are stripped.
func TestR102clscVideoOptionKeysAreCaseExact(t *testing.T) {
	want, _ := r102clscVideoBody(t, nil)
	got, err := r102clscVideoBody(t, map[string]interface{}{"minimax": map[string]interface{}{"RESOLUTION": "2K", "Ratio": "1:1", "AigcWatermark": true}})
	if err != nil || got != want {
		t.Errorf("body %s err %v, want %s", got, err, want)
	}
	exact, _ := r102clscVideoBody(t, map[string]interface{}{"minimax": map[string]interface{}{"aigcWatermark": true}})
	if exact == want {
		t.Errorf("exact key not applied")
	}
}

// Class C: typed structs and the equivalent maps agree on body and errors.
func TestR102clscTypedMatchesMap(t *testing.T) {
	res, ratio, wm, poll := "2K", "1:1", true, 20000
	typed := &VideoModelOptions{Resolution: &res, Ratio: &ratio, AigcWatermark: &wm, PollIntervalMs: &poll}
	asMap := map[string]interface{}{"resolution": "2K", "ratio": "1:1", "aigcWatermark": true, "pollIntervalMs": 20000}
	a, e1 := r102clscVideoBody(t, map[string]interface{}{"minimax": typed})
	b, e2 := r102clscVideoBody(t, map[string]interface{}{"minimax": asMap})
	if e1 != nil || e2 != nil || a != b {
		t.Errorf("typed %s (%v) map %s (%v)", a, e1, b, e2)
	}
	badRes, zero := "4K", 0
	for name, pair := range map[string][2]interface{}{
		"resolution": {&VideoModelOptions{Resolution: &badRes}, map[string]interface{}{"resolution": "4K"}},
		"poll":       {&VideoModelOptions{PollTimeoutMs: &zero}, map[string]interface{}{"pollTimeoutMs": 0}},
	} {
		_, e1 := r102clscVideoBody(t, map[string]interface{}{"minimax": pair[0]})
		_, e2 := r102clscVideoBody(t, map[string]interface{}{"minimax": pair[1]})
		var i1, i2 *providererrors.InvalidArgumentError
		if !errors.As(e1, &i1) || !errors.As(e2, &i2) || e1.Error() != e2.Error() {
			t.Errorf("%s: typed %v, map %v", name, e1, e2)
		}
	}
	// Image options: typed == map.
	area, format, comp, dpe := "2K", "png", 50, true
	ti, _ := r102clscImageBody(t, map[string]interface{}{"minimax": &MiniMaxImageModelOptions{Area: &area, OutputFormat: &format, OutputCompression: &comp, DisablePromptEnhanced: &dpe}})
	mi, _ := r102clscImageBody(t, map[string]interface{}{"minimax": map[string]interface{}{"area": "2K", "outputFormat": "png", "outputCompression": 50, "disablePromptEnhanced": true}})
	if ti == "" || ti != mi {
		t.Errorf("image typed %s map %s", ti, mi)
	}
	badArea := "9K"
	_, e1 = r102clscImageBody(t, map[string]interface{}{"minimax": &MiniMaxImageModelOptions{Area: &badArea}})
	_, e2 = r102clscImageBody(t, map[string]interface{}{"minimax": map[string]interface{}{"area": "9K"}})
	var i1, i2 *providererrors.InvalidArgumentError
	if !errors.As(e1, &i1) || !errors.As(e2, &i2) || e1.Error() != e2.Error() {
		t.Errorf("image area: typed %v, map %v", e1, e2)
	}
}
