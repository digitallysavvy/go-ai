package perplexity

import (
	"reflect"
	"testing"

	"errors"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func imageState(mediaType, data string) provider.DecisionStatePart {
	return provider.DecisionFilePart(types.FileContent{MediaType: mediaType, FileData: types.FileData{Type: types.FileDataTypeData, DataString: data}})
}

var pngImage = map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "data:image/png;base64,iVBORw=="}}

// Ported from convert-to-perplexity-decision-state.test.ts.
func TestConvertDecisionState_Native(t *testing.T) {
	cases := []struct {
		name  string
		state []provider.DecisionStatePart
		want  interface{}
	}{
		{"text", []provider.DecisionStatePart{provider.DecisionTextPart("Review")}, "Review"},
		{"object", []provider.DecisionStatePart{provider.DecisionJSONPart(map[string]interface{}{"ticket": "Review"})}, map[string]interface{}{"ticket": "Review"}},
		{"array", []provider.DecisionStatePart{provider.DecisionJSONPart([]interface{}{"Review", nil, 1.0})}, []interface{}{"Review", nil, 1.0}},
		{"null", []provider.DecisionStatePart{provider.DecisionJSONPart(nil)}, []interface{}{nil}},
		{"false", []provider.DecisionStatePart{provider.DecisionJSONPart(false)}, []interface{}{false}},
		{"number", []provider.DecisionStatePart{provider.DecisionJSONPart(1.0)}, []interface{}{1.0}},
		{"empty", []provider.DecisionStatePart{}, []interface{}{}},
	}
	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: preserves native state without stringifying JSON: $expected
	t.Run("native state", func(t *testing.T) {
		for _, c := range cases {
			got, err := convertToPerplexityDecisionState(c.state)
			if err != nil || !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s: got %#v err %v, want %#v", c.name, got, err, c.want)
			}
		}
	})

	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: preserves order across text, JSON and image parts
	t.Run("order", func(t *testing.T) {
		want := []interface{}{"Inspect", map[string]interface{}{"product": "Vase"}, pngImage, "Look for cracks"}
		for _, data := range []types.FileData{
			{Type: types.FileDataTypeData, DataString: "iVBORw=="},
			{Type: types.FileDataTypeData, Data: []byte{0x89, 0x50, 0x4e, 0x47}},
		} {
			file := provider.DecisionFilePart(types.FileContent{MediaType: "image/png", FileData: data})
			got, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{provider.DecisionTextPart("Inspect"), provider.DecisionJSONPart(map[string]interface{}{"product": "Vase"}), file, provider.DecisionTextPart("Look for cracks")})
			if err != nil {
				t.Fatal(err)
			}
			list := got.([]interface{})
			if len(list) != 4 || list[0] != want[0] || !reflect.DeepEqual(list[1], want[1]) || list[3] != want[3] {
				t.Fatalf("got %#v", got)
			}
			if data.Data == nil && !reflect.DeepEqual(list[2], pngImage) {
				t.Fatalf("string data image = %#v", list[2])
			}
			if data.Data != nil && !reflect.DeepEqual(list[2], map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "data:image/png;base64,iVBORw=="}}) {
				t.Fatalf("byte data image = %#v", list[2])
			}
		}
	})

	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: supports %s and image-only state
	t.Run("image-only state", func(t *testing.T) {
		for _, mt := range []string{"image/png", "image/jpeg", "image/webp"} {
			got, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{imageState(mt, "AQID")})
			want := map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "data:" + mt + ";base64,AQID"}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got %#v err %v", mt, got, err)
			}
		}
	})

	t.Run("detects image media types", func(t *testing.T) {
		got, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{imageState("image/*", "iVBORw==")})
		if err != nil || !reflect.DeepEqual(got, pngImage) {
			t.Errorf("got %#v err %v", got, err)
		}
	})

	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: preserves images nested inside JSON at any depth
	t.Run("nested images", func(t *testing.T) {
		value := map[string]interface{}{
			"caption": "Inspect",
			"product": map[string]interface{}{"photos": []interface{}{pngImage, map[string]interface{}{"detail": pngImage}}},
		}
		got, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{provider.DecisionJSONPart(value)})
		if err != nil || !reflect.DeepEqual(got, value) {
			t.Errorf("got %#v err %v", got, err)
		}
	})
}

func TestConvertDecisionState_Limits(t *testing.T) {
	photos := make([]interface{}, 7)
	for i := range photos {
		photos[i] = pngImage
	}
	state := []provider.DecisionStatePart{provider.DecisionJSONPart(map[string]interface{}{"photos": photos}), imageState("image/png", "iVBORw==")}
	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: image limits > counts native nested images together with SDK file parts
	t.Run("counts native nested images with file parts", func(t *testing.T) {
		if got, err := convertToPerplexityDecisionState(state); err != nil || len(got.([]interface{})) != 2 {
			t.Fatalf("8 images: %v %v", got, err)
		}
		var invalid *providererrors.InvalidArgumentError
		if _, err := convertToPerplexityDecisionState(append(state, provider.DecisionJSONPart(pngImage))); !errors.As(err, &invalid) {
			t.Fatalf("9 images: %v", err)
		}
	})
	var unsupported *providererrors.UnsupportedFunctionalityError
	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: image limits > rejects unsupported native image URL %s
	t.Run("unsupported native image URL", func(t *testing.T) {
		for _, url := range []string{"https://example.com/image.png", "http://example.com/image.png", "data:image/gif;base64,AQID", "data:image/png,unencoded"} {
			part := provider.DecisionJSONPart(map[string]interface{}{"photo": map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": url}}})
			if _, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{part}); !errors.As(err, &unsupported) {
				t.Errorf("%s: %v", url, err)
			}
		}
	})
	// TS: packages/perplexity/src/convert-to-perplexity-decision-state.test.ts :: image limits > rejects unsupported or unrecognized file type %s
	t.Run("unsupported file type", func(t *testing.T) {
		for _, mt := range []string{"image/gif", "application/pdf", "audio/wav", "image/*"} {
			if _, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{imageState(mt, "AQID")}); !errors.As(err, &unsupported) {
				t.Errorf("%s: %v", mt, err)
			}
		}
	})
	t.Run("URL parts", func(t *testing.T) {
		urlPart := provider.DecisionFilePart(types.FileContent{MediaType: "image/png", FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/i.png"}})
		if _, err := convertToPerplexityDecisionState([]provider.DecisionStatePart{urlPart}); !errors.As(err, &unsupported) {
			t.Errorf("url: %v", err)
		}
	})
}
