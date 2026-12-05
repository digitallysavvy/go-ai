package scaledown

import (
	"context"
	"testing"
)

// TS scaledown-extraction-model.ts `modelId: value.model ?? this.modelId` and
// `id: value.id ?? undefined`: a response that reports "" for model or id keeps
// it (the response info marks both as reported); null or absent falls back to
// the model's ID and no id.
func TestR101genaScaledownExtractionResponseEmptyModelAndID(t *testing.T) {
	for _, tc := range []struct {
		name       string
		model, id  interface{}
		wantModel  string
		wantHasID  bool
		wantID     string
		dropFields bool
	}{
		{"empty strings", "", "", "", true, "", false},
		{"null", nil, nil, "extract-1", false, "", false},
		{"absent", nil, nil, "extract-1", false, "", true},
		{"values", "m", "i", "m", true, "i", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := extractionResponse(extractionContent())
			if tc.dropFields {
				delete(resp, "model")
				delete(resp, "id")
			} else {
				resp["model"], resp["id"] = tc.model, tc.id
			}
			m, _ := newExtractionModel(t, resp)
			res, err := m.DoExtract(context.Background(), extractionOptions())
			if err != nil {
				t.Fatal(err)
			}
			r := res.Response
			if !r.HasModelID() || r.ModelID != tc.wantModel || r.HasID() != tc.wantHasID || r.ID != tc.wantID {
				t.Fatalf("response = %+v", r)
			}
		})
	}
}
