package googlevertex

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsbPtr[T any](v T) *T { return &v }

func r102clsbNilValues() []interface{} {
	return []interface{}{
		map[string]interface{}(nil),
		map[string]string(nil),
		(*map[string]interface{})(nil),
		(*VertexEmbeddingProviderOptions)(nil),
		(*GoogleVertexVideoModelOptions)(nil),
	}
}

// A typed nil (or nil map) under googleVertex is undefined, so the next key
// (vertex) is used, as TS parseProviderOptions does for null.
func TestR102clsbVertexEmbeddingNilFallsThrough(t *testing.T) {
	for i, v := range r102clsbNilValues() {
		po := map[string]interface{}{"googleVertex": v, "vertex": map[string]interface{}{"taskType": "RETRIEVAL_QUERY", "outputDimensionality": 8}}
		opts := &provider.EmbedModelOptions{ProviderOptions: po}
		if err := validateVertexEmbeddingOptions(opts); err != nil {
			t.Errorf("%d (%T): %v", i, v, err)
		}
		got := vertexEmbeddingOptions(opts)
		if got.TaskType != "RETRIEVAL_QUERY" || got.OutputDimensionality == nil || *got.OutputDimensionality != 8 {
			t.Errorf("%d (%T): the vertex key was not used: %+v", i, v, got)
		}
	}
}

func TestR102clsbVertexEmbeddingNullMembersAreRejected(t *testing.T) {
	for _, key := range []string{"outputDimensionality", "taskType", "title", "autoTruncate"} {
		err := validateVertexEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"vertex": map[string]interface{}{key: nil}}})
		if err == nil {
			t.Errorf("%s: null accepted; every member is .optional()", key)
		}
	}
	if err := validateVertexEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"vertex": map[string]interface{}{}}}); err != nil {
		t.Errorf("empty object rejected: %v", err)
	}
}

func TestR102clsbVertexEmbeddingTypedMatchesMap(t *testing.T) {
	typed := &VertexEmbeddingProviderOptions{TaskType: "BOGUS"}
	asMap := map[string]interface{}{"taskType": "BOGUS"}
	e1 := validateVertexEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"vertex": typed}})
	e2 := validateVertexEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"vertex": asMap}})
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatalf("typed %v, map %v", e1, e2)
	}
	a := vertexEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"vertex": &VertexEmbeddingProviderOptions{TaskType: "CLUSTERING", OutputDimensionality: r102clsbPtr(4), AutoTruncate: r102clsbPtr(false)}}})
	b := vertexEmbeddingOptions(&provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"vertex": map[string]interface{}{"taskType": "CLUSTERING", "outputDimensionality": 4, "autoTruncate": false}}})
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("typed %+v != map %+v", a, b)
	}
}

func TestR102clsbVertexVideoNilFallsThroughAndKeysAreExact(t *testing.T) {
	for i, v := range r102clsbNilValues() {
		po := map[string]interface{}{"googleVertex": v, "vertex": map[string]interface{}{"negativePrompt": "n"}}
		got, _, err := extractVideoProviderOptions(po)
		if err != nil || got == nil || got.NegativePrompt == nil || *got.NegativePrompt != "n" {
			t.Errorf("%d (%T): vertex key not used: %+v, %v", i, v, got, err)
		}
		if interval, _ := (&VideoModel{}).VideoStartStatusPollDefaults(map[string]interface{}{"googleVertex": v, "vertex": map[string]interface{}{"pollIntervalMs": 1234}}); interval != 1234 {
			t.Errorf("%d (%T): poll interval = %d", i, v, interval)
		}
	}
	got, extra, err := extractVideoProviderOptions(map[string]interface{}{"googleVertex": map[string]interface{}{
		"PersonGeneration": "bogus", "GenerateAudio": true, "gcsOutputDirectory": "gs://x", "GcsOutputDirectory": "gs://y",
		"referenceImages": []interface{}{map[string]interface{}{"GcsUri": "g", "gcsUri": "h"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got.PersonGeneration != nil || got.GenerateAudio != nil || got.GcsOutputDirectory == nil || *got.GcsOutputDirectory != "gs://x" {
		t.Errorf("wrongly-cased keys applied: %+v", got)
	}
	if len(got.ReferenceImages) != 1 || got.ReferenceImages[0].GcsURI == nil || *got.ReferenceImages[0].GcsURI != "h" {
		t.Errorf("nested keys must match exactly: %+v", got.ReferenceImages)
	}
	if extra["PersonGeneration"] != "bogus" || extra["GenerateAudio"] != true {
		t.Errorf("extra = %v", extra)
	}
}

func TestR102clsbVertexVideoTypedMatchesMap(t *testing.T) {
	a, xa, ea := extractVideoProviderOptions(map[string]interface{}{"googleVertex": &GoogleVertexVideoModelOptions{PersonGeneration: r102clsbPtr("allow_all"), GenerateAudio: r102clsbPtr(true)}})
	b, xb, eb := extractVideoProviderOptions(map[string]interface{}{"googleVertex": map[string]interface{}{"personGeneration": "allow_all", "generateAudio": true}})
	if ea != nil || eb != nil || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(xa, xb) {
		t.Fatalf("typed %+v %v %v, map %+v %v %v", a, xa, ea, b, xb, eb)
	}
	_, _, e1 := extractVideoProviderOptions(map[string]interface{}{"googleVertex": &GoogleVertexVideoModelOptions{PersonGeneration: r102clsbPtr("bogus")}})
	_, _, e2 := extractVideoProviderOptions(map[string]interface{}{"googleVertex": map[string]interface{}{"personGeneration": "bogus"}})
	if e1 == nil || e2 == nil || e1.Error() != e2.Error() {
		t.Fatalf("typed %v, map %v", e1, e2)
	}
}
