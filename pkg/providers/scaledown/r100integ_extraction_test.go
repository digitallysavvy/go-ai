package scaledown

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS scaledown-extraction-model.ts warns for `referenceDate != null`: a given
// "" is a setting; an unset one is not. `id: value.id ?? undefined` keeps a
// reported "" and the model ID is always defined.
func TestR100integScaledownExtractionGivenEmptyReferenceDateWarns(t *testing.T) {
	resp := extractionResponse(extractionContent())
	resp["id"] = ""
	_, url := newExtractionFake(t, resp, 200)
	m, _ := New(Config{APIKey: "k", BaseURL: url}).ExtractionModel("extract-1")

	opts := extractionOptions()
	opts.ReferenceDate, opts.ReferenceDateSet = "", true
	res, err := m.DoExtract(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if want := []types.Warning{{Type: "unsupported", Feature: "referenceDate"}}; !reflect.DeepEqual(res.Warnings, want) {
		t.Fatalf("warnings = %+v", res.Warnings)
	}
	if !res.Response.HasID() || res.Response.ID != "" || !res.Response.HasModelID() {
		t.Fatalf("response = %+v", res.Response)
	}

	res, err = m.DoExtract(context.Background(), extractionOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("unset reference date warned: %+v", res.Warnings)
	}
}
