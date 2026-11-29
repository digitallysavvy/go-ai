package openai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// r100provbBatchStart runs DoStartBatch against a test server and returns the
// POST /batches body.
func r100provbBatchStart(t *testing.T, name string, providerOptions map[string]interface{}) (map[string]interface{}, error) {
	t.Helper()
	var created map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/files" {
			_, _ = w.Write([]byte(`{"id":"file-input"}`))
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&created)
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed"}`))
	}))
	defer srv.Close()
	b := New(Config{APIKey: "k", BaseURL: srv.URL, Name: name}).ExperimentalBatch()
	_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
		Requests:        []provider.BatchV4Request{openaiTextBatchRequest("france", "gpt-5.6", "What is the capital of France?")},
		ProviderOptions: providerOptions,
	})
	return created, err
}

// TS openai-batch.test.ts (47c1403ca6) "sends output_expires_after when
// outputFileExpiresAfter is set" and "accepts outputFileExpiresAfter %s".
func TestR100provbBatchSendsOutputExpiresAfter(t *testing.T) {
	for _, seconds := range []float64{172_800, 3600, 2_592_000} {
		created, err := r100provbBatchStart(t, "", map[string]interface{}{"openai": map[string]interface{}{"outputFileExpiresAfter": seconds}})
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]interface{}{
			"input_file_id": "file-input", "endpoint": "/v1/responses", "completion_window": "24h",
			"output_expires_after": map[string]interface{}{"anchor": "created_at", "seconds": seconds},
		}
		if !reflect.DeepEqual(created, want) {
			t.Fatalf("body = %#v, want %#v", created, want)
		}
	}
	// without the option the body is unchanged
	created, err := r100provbBatchStart(t, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := created["output_expires_after"]; ok {
		t.Fatalf("body = %#v", created)
	}
}

// TS "reads outputFileExpiresAfter from %s for azure-named providers".
func TestR100provbBatchOutputExpiresAfterNamespaces(t *testing.T) {
	opt := func(s float64) map[string]interface{} {
		return map[string]interface{}{"outputFileExpiresAfter": s}
	}
	for name, tc := range map[string]struct {
		options map[string]interface{}
		want    float64
	}{
		"azure":             {map[string]interface{}{"azure": opt(3600)}, 3600},
		"openai fallback":   {map[string]interface{}{"openai": opt(7200)}, 7200},
		"azure over openai": {map[string]interface{}{"azure": opt(3600), "openai": opt(7200)}, 3600},
	} {
		created, err := r100provbBatchStart(t, "azure", tc.options)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, _ := created["output_expires_after"].(map[string]interface{})
		if got["seconds"] != tc.want || got["anchor"] != "created_at" {
			t.Errorf("%s: output_expires_after = %#v", name, got)
		}
	}
}

// TS "rejects outputFileExpiresAfter %s before uploading the batch input file".
func TestR100provbBatchRejectsInvalidOutputExpiresAfter(t *testing.T) {
	for _, v := range []interface{}{float64(3599), float64(2_592_001), 3600.5, nil, "3600"} {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { atomic.AddInt32(&calls, 1) }))
		b := New(Config{APIKey: "k", BaseURL: srv.URL}).ExperimentalBatch()
		_, err := b.DoStartBatch(t.Context(), provider.BatchV4StartOptions{
			Requests:        []provider.BatchV4Request{openaiTextBatchRequest("a", "gpt-5.6", "Hi")},
			ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"outputFileExpiresAfter": v}},
		})
		srv.Close()
		var arg *providererrors.InvalidArgumentError
		if !asInvalidArgument(err, &arg) {
			t.Errorf("value %v: err = %v, want an invalid argument error", v, err)
		}
		if atomic.LoadInt32(&calls) != 0 {
			t.Errorf("value %v: %d requests were sent before the rejection", v, calls)
		}
	}
}

func asInvalidArgument(err error, target **providererrors.InvalidArgumentError) bool {
	for err != nil {
		if e, ok := err.(*providererrors.InvalidArgumentError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// TS "returns %s in status provider metadata", "treats empty-string file ids
// as missing" and "omits status provider metadata when OpenAI returns no file
// ids", for status and list.
func TestR100provbBatchStatusAndListCarryFileIDs(t *testing.T) {
	cases := []struct {
		name string
		body string
		want map[string]interface{} // nil: no providerMetadata
	}{
		{"both", `"output_file_id":"file-output","error_file_id":"file-errors"`, map[string]interface{}{"outputFileId": "file-output", "errorFileId": "file-errors"}},
		{"only output", `"output_file_id":"file-output","error_file_id":null`, map[string]interface{}{"outputFileId": "file-output"}},
		{"only error", `"output_file_id":null,"error_file_id":"file-errors"`, map[string]interface{}{"errorFileId": "file-errors"}},
		{"empty output", `"output_file_id":"","error_file_id":"file-errors"`, map[string]interface{}{"errorFileId": "file-errors"}},
		{"both empty", `"output_file_id":"","error_file_id":""`, nil},
		{"absent", `"status_note":1`, nil},
	}
	for _, tc := range cases {
		item := `{"id":"batch_123","status":"completed",` + tc.body + `}`
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/batches" {
				_, _ = w.Write([]byte(`{"data":[` + item + `],"has_more":false}`))
				return
			}
			_, _ = w.Write([]byte(item))
		}))
		b := NewBatch(New(Config{APIKey: "k", BaseURL: srv.URL}))
		check := func(kind string, meta map[string]interface{}) {
			var want map[string]interface{}
			if tc.want != nil {
				want = map[string]interface{}{"openai": tc.want}
			}
			if !reflect.DeepEqual(meta, want) {
				t.Errorf("%s %s: providerMetadata = %#v, want %#v", tc.name, kind, meta, want)
			}
		}
		status, err := b.DoGetBatchStatus(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
		if err != nil {
			t.Fatal(err)
		}
		check("status", status.ProviderMetadata)
		list, err := b.DoListBatches(t.Context(), provider.BatchV4ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		check("list", list.Batches[0].ProviderMetadata)
		srv.Close()
	}
}
