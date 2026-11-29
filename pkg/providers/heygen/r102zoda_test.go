package heygen

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Round 102 zoda: untyped-input sweep against heygenVideoModelOptionsSchema
// (heygen-video-model-options.ts, parseProviderOptions in heygen-video-model.ts).

func TestR102zodaTypedNilPointerIsAbsent(t *testing.T) {
	var ptr *VideoModelOptions
	opts, err := parseVideoModelOptions(map[string]interface{}{"heygen": ptr})
	if err != nil || opts != nil {
		t.Fatalf("typed nil pointer: opts=%v err=%v, want absent options", opts, err)
	}
}

func TestR102zodaUndeclaredKeyCaseIsIgnored(t *testing.T) {
	// z.object does not declare "Mode" / "RESOLUTION": they are unknown keys.
	opts, err := parseVideoModelOptions(map[string]interface{}{"heygen": map[string]interface{}{
		"Mode": "bogus", "RESOLUTION": "bogus", "mode": "text_to_video",
	}})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if opts.Mode != "text_to_video" || opts.Resolution != "" {
		t.Fatalf("opts = %+v", opts)
	}
}

func TestR102zodaAssetVariants(t *testing.T) {
	asset := func(fields map[string]interface{}) map[string]interface{} {
		return map[string]interface{}{"heygen": map[string]interface{}{"image": fields}}
	}
	accept := []struct {
		name   string
		fields map[string]interface{}
	}{
		// zod discriminatedUnion parses only the chosen variant's fields.
		{"url asset ignores data of another variant", map[string]interface{}{"type": "url", "url": "https://x.test/a.png", "data": 123, "assetId": []interface{}{1}}},
		{"asset_id ignores url", map[string]interface{}{"type": "asset_id", "assetId": "a1", "url": 5}},
		{"base64 ignores url", map[string]interface{}{"type": "base64", "mediaType": "image/png", "data": "AA==", "url": false}},
		{"unknown key", map[string]interface{}{"type": "asset_id", "assetId": "a1", "Extra": 1}},
	}
	for _, c := range accept {
		t.Run("accept/"+c.name, func(t *testing.T) {
			if _, err := parseVideoModelOptions(asset(c.fields)); err != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
	reject := []struct {
		name   string
		fields map[string]interface{}
	}{
		{"url not a string", map[string]interface{}{"type": "url", "url": 5}},
		{"url null", map[string]interface{}{"type": "url", "url": nil}},
		{"url missing", map[string]interface{}{"type": "url"}},
		{"url http", map[string]interface{}{"type": "url", "url": "http://x.test/a.png"}},
		{"assetId not a string", map[string]interface{}{"type": "asset_id", "assetId": 5}},
		{"assetId empty", map[string]interface{}{"type": "asset_id", "assetId": ""}},
		{"mediaType missing", map[string]interface{}{"type": "base64", "data": "AA=="}},
		{"data not a string", map[string]interface{}{"type": "base64", "mediaType": "image/png", "data": 1}},
		{"type not a string", map[string]interface{}{"type": 5}},
		{"type null", map[string]interface{}{"type": nil}},
		{"type missing", map[string]interface{}{"url": "https://x.test/a.png"}},
		{"type unknown", map[string]interface{}{"type": "file"}},
		{"type case", map[string]interface{}{"Type": "url", "url": "https://x.test/a.png"}},
	}
	for _, c := range reject {
		t.Run("reject/"+c.name, func(t *testing.T) {
			_, err := parseVideoModelOptions(asset(c.fields))
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) {
				t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
			}
		})
	}
}

func TestR102zodaAssetNullElement(t *testing.T) {
	_, err := parseVideoModelOptions(map[string]interface{}{"heygen": map[string]interface{}{
		"referenceImages": []interface{}{nil},
	}})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) {
		t.Fatalf("err = %v (%T), want InvalidArgumentError", err, err)
	}
}
