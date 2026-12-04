package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

// Round 118 caller sweep: GetAvailableModels fetches the metadata on a
// goroutine of its own; every func-typed Config field (found by reflection) is
// made to fault there, crossed with the fault kinds: the waiter gets an error,
// never a nil result with a nil error, never a hang.
func TestR118callersweepGatewayMetadataCells(t *testing.T) {
	var fields []string
	ct := reflect.TypeOf(Config{})
	for i := 0; i < ct.NumField(); i++ {
		if f := ct.Field(i); f.Type.Kind() == reflect.Func {
			fields = append(fields, f.Name)
		}
	}
	if len(fields) == 0 {
		t.Fatal("no func fields found: the reflection walk is broken")
	}
	var cells []faultcell.Cell
	for _, field := range fields {
		for _, f := range faultcell.Faults {
			field, f := field, f
			cells = append(cells, faultcell.Cell{Name: "metadata/" + field + "/" + f.Name, Run: func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"models":[]}`))
				}))
				defer srv.Close()
				cfg := Config{BaseURL: srv.URL, APIKey: "k"}
				if field == "APIKeyFunc" {
					cfg.APIKey = ""
				}
				fv := reflect.ValueOf(&cfg).Elem().FieldByName(field)
				fv.Set(reflect.MakeFunc(fv.Type(), func([]reflect.Value) []reflect.Value { f.Do(); return nil }))
				p, err := New(cfg)
				if err != nil {
					return // refused at construction: nothing started
				}
				var m *MetadataResponse
				var gerr error
				faultcell.Within(t, "GetAvailableModels", func() { m, gerr = p.GetAvailableModels(context.Background()) })
				if m == nil && gerr == nil {
					t.Fatal("a waiter got a nil result with a nil error")
				}
			}})
		}
	}
	// the caller's HTTP client: its RoundTrip and its response body
	for _, site := range []string{"roundtrip", "body-read"} {
		for _, f := range faultcell.Faults {
			site, f := site, f
			cells = append(cells, faultcell.Cell{Name: "metadata/HTTPClient-" + site + "/" + f.Name, Run: func(t *testing.T) {
				cfg := Config{BaseURL: "http://127.0.0.1:1", APIKey: "k", HTTPClient: &http.Client{Transport: r118csRT{site: site, do: f.Do}}}
				p, err := New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				var m *MetadataResponse
				var gerr error
				faultcell.Within(t, "GetAvailableModels", func() { m, gerr = p.GetAvailableModels(context.Background()) })
				if m == nil && gerr == nil {
					t.Fatal("a waiter got a nil result with a nil error")
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

type r118csRT struct {
	site string
	do   func()
}

type r118csBody struct {
	r118csRT
	read bool
}

func (b *r118csBody) Read(p []byte) (int, error) {
	if b.site == "body-read" {
		b.do()
	}
	return 0, io.EOF
}
func (b *r118csBody) Close() error { return nil }

func (r r118csRT) RoundTrip(req *http.Request) (*http.Response, error) {
	if r.site == "roundtrip" {
		r.do()
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: &r118csBody{r118csRT: r}, Request: req}, nil
}
