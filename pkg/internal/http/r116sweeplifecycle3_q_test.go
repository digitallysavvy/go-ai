package http

import (
	"context"
	"fmt"
	"io"
	stdhttp "net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the streaming
// multipart body. The file part's Content is the pipe the test controls; one
// Read that returns bytes is one element.

func r116sl3qMultipartExits(t *testing.T, name string, closable bool) {
	streamcontract.RunExits(t, name, streamcontract.ExitsConfig{
		Frame: "0123456789abcdef",
		Cut:   "01234",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		var content io.Reader = src
		if !closable {
			content = struct{ io.Reader }{src} // a plain reader: Close cannot interrupt it
		}
		body, _, err := NewMultipartStreamBody([]MultipartStreamPart{
			{Name: "purpose", Value: "x"},
			{IsFile: true, Name: "file", Filename: "f.bin", Content: content},
		})
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4096)
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error {
				for {
					n, err := body.Read(buf)
					if n > 0 {
						return nil
					}
					if err != nil {
						return err
					}
				}
			},
			Close: body.Close,
		}}
	})
}

func TestR116SL3QMultipartBodyExits(t *testing.T) {
	r116sl3qMultipartExits(t, "multipartBody", true)
	r116sl3qMultipartExits(t, "multipartBody_plainReaderContent", false)
}

// Config.HeadersFunc / HeadersFuncCtx and Request.ValidateResponse run on the
// request path, on the caller's goroutine: the panic must reach the caller.
func r116sl3qHTTPRun(plugCfg func(*Config), plugReq func(*Request)) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	srv := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	cfg := Config{BaseURL: srv.URL}
	plugCfg(&cfg)
	req := Request{Method: stdhttp.MethodGet, Path: "/x"}
	plugReq(&req)
	var v map[string]interface{}
	err := NewClient(cfg).DoJSON(context.Background(), req, &v)
	return fmt.Sprint("returned, err=", err)
}

var r116sl3qHTTPCBTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116sl3qHTTPRun(func(c *Config) { plug(c) }, func(*Request) {})
	}},
	"Request": {Zero: Request{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116sl3qHTTPRun(func(*Config) {}, func(r *Request) { plug(r) })
	}},
}

func TestR116SL3QCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3qHTTPCBTable) }
func TestR116SL3QCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3qHTTPCBTable, "TestR116SL3QCallbackCellChild")
}
func TestR116SL3QCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3qHTTPCBTable, map[string]string{})
}
