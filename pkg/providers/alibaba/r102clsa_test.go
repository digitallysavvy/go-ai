package alibaba

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsaNilValues(typedNil interface{}, zeroPtr interface{}) map[string]interface{} {
	return map[string]interface{}{
		"typed nil ptr": typedNil,
		"nil map":       map[string]interface{}(nil),
		"nil str map":   map[string]string(nil),
		"zero ptr":      zeroPtr,
	}
}

// Class A: typed nil pointers, nil maps and zero structs are absent options
// for every alibaba option reader.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	for name, v := range r102clsaNilValues((*AlibabaEmbeddingModelOptions)(nil), &AlibabaEmbeddingModelOptions{}) {
		got, err := extractAlibabaEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"alibaba": v}})
		if err != nil || !reflect.DeepEqual(got, AlibabaEmbeddingModelOptions{}) {
			t.Errorf("embedding %s: %+v, %v", name, got, err)
		}
	}
	for name, v := range r102clsaNilValues((*AlibabaVideoModelOptions)(nil), &AlibabaVideoModelOptions{}) {
		po := map[string]interface{}{"alibaba": v}
		if err := validateVideoProviderOptions(po); err != nil {
			t.Errorf("video validate %s: %v", name, err)
		}
		if err := validateChatProviderOptions(po); err != nil {
			t.Errorf("chat validate %s: %v", name, err)
		}
		if got := parseAlibabaVideoModelOptions(po); got != nil && !reflect.DeepEqual(*got, AlibabaVideoModelOptions{}) {
			t.Errorf("video parse %s: %+v", name, got)
		}
	}
}

// Class C: the typed structs and the equivalent maps read and validate alike.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	dim := 1024.0
	typed, err1 := extractAlibabaEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"alibaba": &AlibabaEmbeddingModelOptions{TextType: "query", Dimension: &dim, OutputType: "sparse"}}})
	mapped, err2 := extractAlibabaEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"alibaba": map[string]interface{}{"textType": "query", "dimension": 1024, "outputType": "sparse"}}})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(typed, mapped) || typed.TextType != "query" {
		t.Fatalf("typed %+v (%v), map %+v (%v)", typed, err1, mapped, err2)
	}
	_, typedErr := extractAlibabaEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"alibaba": &AlibabaEmbeddingModelOptions{TextType: "bogus"}}})
	_, mapErr := extractAlibabaEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"alibaba": map[string]interface{}{"textType": "bogus"}}})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("typed %v, map %v", typedErr, mapErr)
	}

	neg, ratio, shot := "no", "16:9", "multi"
	yes, poll := true, 2000
	tv := &AlibabaVideoModelOptions{NegativePrompt: &neg, Ratio: &ratio, ShotType: &shot, Watermark: &yes, PollIntervalMs: &poll,
		ReferenceURLs: []string{"https://x"}, Media: []AlibabaVideoMediaItem{{Type: "first_frame", URL: "https://y"}}}
	mv := map[string]interface{}{"negativePrompt": "no", "ratio": "16:9", "shotType": "multi", "watermark": true, "pollIntervalMs": 2000,
		"referenceUrls": []string{"https://x"}, "media": []map[string]interface{}{{"type": "first_frame", "url": "https://y"}}}
	pt := parseAlibabaVideoModelOptions(map[string]interface{}{"alibaba": tv})
	pm := parseAlibabaVideoModelOptions(map[string]interface{}{"alibaba": mv})
	if pt == nil || !reflect.DeepEqual(pt, pm) || pt.NegativePrompt == nil {
		t.Fatalf("typed %+v\nmap   %+v", pt, pm)
	}
	for _, po := range []map[string]interface{}{{"alibaba": tv}, {"alibaba": mv}} {
		if err := validateVideoProviderOptions(po); err != nil {
			t.Errorf("valid options rejected: %v", err)
		}
	}
	badT := validateVideoProviderOptions(map[string]interface{}{"alibaba": &AlibabaVideoModelOptions{Ratio: &neg}})
	badM := validateVideoProviderOptions(map[string]interface{}{"alibaba": map[string]interface{}{"ratio": "no"}})
	if badT == nil || badM == nil || badT.Error() != badM.Error() {
		t.Fatalf("typed %v, map %v", badT, badM)
	}
}

// Class B: the video body reads exact keys only.
func TestR102clsaVideoKeysAreCaseSensitive(t *testing.T) {
	got := parseAlibabaVideoModelOptions(map[string]interface{}{"alibaba": map[string]interface{}{"NegativePrompt": "x", "Ratio": "16:9", "watermark": true}})
	if got == nil || got.NegativePrompt != nil || got.Ratio != nil || got.Watermark == nil {
		t.Fatalf("parsed %+v", got)
	}
}
