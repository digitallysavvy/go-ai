package deepinfra

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestR110provfixImageCyclicOptionIsAnErrorAndSendsNothing(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	cyc := map[string]interface{}{"x": 1}
	cyc["self"] = cyc
	for name, v := range map[string]interface{}{"cyclic": cyc, "chanInMap": map[string]interface{}{"k": make(chan int)}, "cyclicNested": map[string]interface{}{"k": []interface{}{cyc}}} {
		im, err := New(Config{APIKey: "k", BaseURL: srv.URL}).ImageModel("m")
		if err != nil {
			t.Fatal(err)
		}
		_, err = im.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a", ProviderOptions: map[string]interface{}{"deepinfra": v}})
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if n := atomic.LoadInt32(&hits); n != 0 {
		t.Fatalf("%d requests sent, want 0", n)
	}
}
