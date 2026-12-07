package voyage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r102clsdPO(v interface{}) map[string]interface{} { return map[string]interface{}{"voyage": v} }

type r102clsdRerankOptions struct {
	ReturnDocuments *bool `json:"returnDocuments,omitempty"`
}

func r102clsdNilForms() map[string]interface{} {
	return map[string]interface{}{
		"typed nil":      (*r102clsdRerankOptions)(nil),
		"nil map":        map[string]interface{}(nil),
		"nil string map": map[string]string(nil),
		"nil interface":  nil,
	}
}

// r102clsdRerank sends one rerank call and returns the JSON request body.
func r102clsdRerank(t *testing.T, po map[string]interface{}) (map[string]interface{}, error) {
	t.Helper()
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"index":0,"relevance_score":0.5}],"usage":{"total_tokens":1}}`)
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL})
	_, err := NewRerankingModel(p, ModelRerank2).DoRerank(t.Context(), &provider.RerankOptions{Query: "q", Documents: []string{"a"}, ProviderOptions: po})
	return body, err
}

// Class A.
func TestR102clsdVoyageNilOptionsAreAbsent(t *testing.T) {
	base, err := r102clsdRerank(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range r102clsdNilForms() {
		po := r102clsdPO(v)
		if err := validateEmbeddingProviderOptions(po); err != nil {
			t.Errorf("%s: embedding validate %v", name, err)
		}
		if got := voyageProviderOptions(&provider.EmbedModelOptions{ProviderOptions: po}); len(got) != 0 {
			t.Errorf("%s: embedding options %v", name, got)
		}
		got, err := r102clsdRerank(t, po)
		if err != nil || !reflect.DeepEqual(got, base) {
			t.Errorf("%s: rerank body %v, %v", name, got, err)
		}
	}
}

// Class B.
func TestR102clsdVoyageOptionKeysAreCaseSensitive(t *testing.T) {
	got, err := r102clsdRerank(t, r102clsdPO(map[string]interface{}{"ReturnDocuments": true, "TRUNCATION": false}))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["return_documents"]; ok {
		t.Errorf("return_documents from a mis-cased key: %v", got)
	}
	if _, ok := got["truncation"]; ok {
		t.Errorf("truncation from a mis-cased key: %v", got)
	}
	if got := voyageProviderOptions(&provider.EmbedModelOptions{ProviderOptions: r102clsdPO(map[string]interface{}{"InputType": "query"})}); got["inputType"] != nil {
		t.Errorf("embedding options: %v", got)
	}
}

// Class C: a typed struct and the equivalent map give the same body and the
// same validation error.
func TestR102clsdVoyageTypedStructMatchesMap(t *testing.T) {
	yes := true
	a, errA := r102clsdRerank(t, r102clsdPO(&r102clsdRerankOptions{ReturnDocuments: &yes}))
	b, errB := r102clsdRerank(t, r102clsdPO(map[string]interface{}{"returnDocuments": true}))
	if errA != nil || errB != nil || !reflect.DeepEqual(a, b) || a["return_documents"] != true {
		t.Errorf("typed %v (%v) vs map %v (%v)", a, errA, b, errB)
	}
	_, errA = r102clsdRerank(t, r102clsdPO(struct {
		ReturnDocuments string `json:"returnDocuments"`
	}{"x"}))
	_, errB = r102clsdRerank(t, r102clsdPO(map[string]interface{}{"returnDocuments": "x"}))
	if errA == nil || errB == nil || errA.Error() != errB.Error() {
		t.Errorf("validation: typed %v, map %v", errA, errB)
	}
}
