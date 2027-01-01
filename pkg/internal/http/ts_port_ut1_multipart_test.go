package http

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/provider-utils/src/post-multipart-stream-to-api.test.ts.
// Go idiom: postMultipartStreamToApi is Client.Do with the body and
// Content-Type of NewMultipartStreamBody over an injected RoundTripper (the
// TS mocked `fetch`); a TS ReadableStream source is an io.Reader whose
// io.Closer is the TS cancel(); a TS Uint8Array is a bytes.Reader. `duplex:
// 'half'` is a JS fetch option with no Go form.

type ut1RoundTripper func(*http.Request) (*http.Response, error)

func (f ut1RoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ut1Client(rt ut1RoundTripper) *Client {
	return NewClient(Config{BaseURL: "https://api.test.com", HTTPClient: &http.Client{Transport: rt}})
}

func ut1JSONResponse(status int, statusText, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Status: fmt.Sprintf("%d %s", status, statusText), ContentLength: -1,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   io.NopCloser(strings.NewReader(body)),
	}
}

// ut1Upload posts the parts and returns the request the transport saw, with
// its whole body, and the decoded result.
func ut1Upload(t *testing.T, parts []MultipartStreamPart, headers map[string]string, status int, respBody string) (*http.Request, []byte, string, error) {
	t.Helper()
	var seen *http.Request
	var raw []byte
	var readErr error
	client := ut1Client(func(r *http.Request) (*http.Response, error) {
		seen = r
		raw, readErr = io.ReadAll(r.Body)
		_ = r.Body.Close() // a RoundTripper closes the request body
		return ut1JSONResponse(status, http.StatusText(status), respBody), nil
	})
	body, ct, err := NewMultipartStreamBody(parts)
	if err != nil {
		t.Fatal(err)
	}
	h := map[string]string{"Content-Type": ct}
	for k, v := range headers {
		h[k] = v
	}
	var out struct {
		ID string `json:"id"`
	}
	err = client.DoJSON(context.Background(), Request{Method: http.MethodPost, Path: "/files", Headers: h, Body: body}, &out)
	if readErr != nil {
		t.Fatalf("reading the request body: %v", readErr)
	}
	return seen, raw, out.ID, err
}

func ut1ParseForm(t *testing.T, contentType string, raw []byte) (names []string, values map[string]string, files map[string][]byte, fileNames, fileTypes map[string]string) {
	t.Helper()
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		t.Fatal(err)
	}
	values, files, fileNames, fileTypes = map[string]string{}, map[string][]byte{}, map[string]string{}, map[string]string{}
	mr := multipart.NewReader(bytes.NewReader(raw), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(part)
		names = append(names, part.FormName())
		if part.FileName() != "" {
			files[part.FormName()], fileNames[part.FormName()] = data, part.FileName()
			fileTypes[part.FormName()] = part.Header.Get("Content-Type")
		} else {
			values[part.FormName()] = string(data)
		}
	}
}

// TS: packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > sends a parseable multipart body with parts in array order
func TestTSPortUT1MultipartSendsParseableBodyInOrder(t *testing.T) {
	req, raw, id, err := ut1Upload(t, []MultipartStreamPart{
		{Name: "purpose", Value: "batch"},
		{Name: "expires_after[seconds]", Value: "172800"},
		{IsFile: true, Name: "file", Filename: "batch.jsonl", MediaType: "application/jsonl", Content: io.MultiReader(strings.NewReader("{\"a\":1}\n"), strings.NewReader("{\"b\":2}\n"))},
	}, map[string]string{"Authorization": "Bearer test"}, 200, `{"id":"file-123"}`)
	if err != nil || id != "file-123" {
		t.Fatalf("result id = %q, err = %v, want file-123", id, err)
	}
	if req.URL.String() != "https://api.test.com/files" || req.Method != http.MethodPost {
		t.Fatalf("request = %s %s, want POST https://api.test.com/files", req.Method, req.URL)
	}
	ct := req.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "multipart/form-data; boundary=ai-sdk-multipart-") || req.Header.Get("Authorization") != "Bearer test" {
		t.Fatalf("headers content-type %q authorization %q", ct, req.Header.Get("Authorization"))
	}
	names, values, files, fileNames, fileTypes := ut1ParseForm(t, ct, raw)
	if strings.Join(names, ",") != "purpose,expires_after[seconds],file" {
		t.Fatalf("part order = %v", names)
	}
	if values["purpose"] != "batch" || values["expires_after[seconds]"] != "172800" {
		t.Fatalf("field values = %v", values)
	}
	if fileNames["file"] != "batch.jsonl" || string(files["file"]) != "{\"a\":1}\n{\"b\":2}\n" {
		t.Fatalf("file %q = %q", fileNames["file"], files["file"])
	}
	if fileTypes["file"] != "application/jsonl" {
		t.Fatalf("file part type = %q, want application/jsonl", fileTypes["file"])
	}
}

// TS: packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > supports Uint8Array file content and omitted filename/mediaType
func TestTSPortUT1MultipartDefaultsFilenameAndMediaType(t *testing.T) {
	req, raw, _, err := ut1Upload(t, []MultipartStreamPart{{IsFile: true, Name: "file", Content: bytes.NewReader([]byte("raw-bytes"))}}, nil, 200, `{"id":"file-456"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "Content-Type: application/octet-stream") {
		t.Fatalf("body has no default media type: %q", raw)
	}
	_, _, files, fileNames, _ := ut1ParseForm(t, req.Header.Get("Content-Type"), raw)
	if fileNames["file"] != "blob" || string(files["file"]) != "raw-bytes" {
		t.Fatalf("file name %q content %q, want blob and raw-bytes (a part without a filename= would be a scalar field)", fileNames["file"], files["file"])
	}
}

// TS: packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > escapes CR/LF and quotes in part names and filenames
func TestTSPortUT1MultipartEscapesCRLFAndQuotes(t *testing.T) {
	_, raw, _, err := ut1Upload(t, []MultipartStreamPart{{IsFile: true, Name: "file", Filename: "evil\"\r\nX-Injected: 1.jsonl", Content: strings.NewReader("x")}}, nil, 200, `{"id":"file-789"}`)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, `filename="evil\"X-Injected: 1.jsonl"`) {
		t.Fatalf("body = %q, want filename=\"evil\\\"X-Injected: 1.jsonl\"", body)
	}
	if strings.Contains(body, "evil\"\r\nX-Injected") {
		t.Fatalf("body keeps the injected line: %q", body)
	}
}

func ut1WaitClosed(t *testing.T, closed <-chan struct{}) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(10 * time.Second): // watchdog, not a synchronisation delay
		t.Fatal("the source content was not released")
	}
}

// TS: packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > cancels un-entered source streams when fetch rejects before consuming the body
//
// The real transport must close the request body when the dial fails. The
// dialer refuses every connection, as a closed loopback port does, so the test
// needs no listener and no port another process could take.
func TestTSPortUT1MultipartReleasesSourceWhenFetchRejects(t *testing.T) {
	var dials atomic.Int32
	refuse := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
	}
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	src := &closeTrackingReader{PipeReader: pr, closed: make(chan struct{})}
	client := NewClient(Config{BaseURL: "http://127.0.0.1:1", HTTPClient: &http.Client{Transport: &http.Transport{DialContext: refuse}}})
	body, ct, err := NewMultipartStreamBody([]MultipartStreamPart{
		{Name: "purpose", Value: "batch"},
		{IsFile: true, Name: "file", Filename: "batch.jsonl", Content: src},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	err = client.DoJSON(context.Background(), Request{Method: http.MethodPost, Path: "/files", Headers: map[string]string{"Content-Type": ct}, Body: body}, &out)
	if err == nil {
		t.Fatal("err = nil, want the connection failure")
	}
	if dials.Load() == 0 {
		t.Fatalf("the transport never dialed: %v", err)
	}
	ut1WaitClosed(t, src.closed)
}

// TS: packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > cancels an in-flight source read when the request is abandoned mid-body
//
// A loopback server reads the preamble and the first file chunk, then drops
// the connection while the source read for the next chunk is pending (the TS
// mocked fetch reads twice, then rejects): the request returns with an error
// and the source is released.
func TestTSPortUT1MultipartReleasesSourceWhenAbandonedMidBody(t *testing.T) {
	pr, pw := io.Pipe()
	defer func() { _ = pw.Close() }()
	go func() { _, _ = pw.Write([]byte("first-chunk")) }() // one chunk, then the source stays open
	src := &closeTrackingReader{PipeReader: pr, closed: make(chan struct{})}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got []byte
		buf := make([]byte, 4096)
		for !bytes.Contains(got, []byte("first-chunk")) {
			n, err := r.Body.Read(buf)
			got = append(got, buf[:n]...)
			if err != nil {
				return
			}
		}
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	}))
	srv.Start()
	defer srv.Close()
	client := NewClient(Config{BaseURL: srv.URL, HTTPClient: &http.Client{Transport: &http.Transport{}}})
	body, ct, err := NewMultipartStreamBody([]MultipartStreamPart{{IsFile: true, Name: "file", Filename: "batch.jsonl", Content: src}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		var out map[string]any
		done <- client.DoJSON(context.Background(), Request{Method: http.MethodPost, Path: "/files", Headers: map[string]string{"Content-Type": ct}, Body: body}, &out)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("err = nil, want the dropped connection")
		}
	case <-time.After(10 * time.Second): // watchdog
		t.Fatal("the request did not return after the server dropped the connection mid-body (the transport waits for the stalled source read)")
	}
	ut1WaitClosed(t, src.closed)
}

// TS: packages/provider-utils/src/post-multipart-stream-to-api.test.ts :: postMultipartStreamToApi > throws an APICallError for a failed response
func TestTSPortUT1MultipartFailedResponseIsAPICallError(t *testing.T) {
	_, _, _, err := ut1Upload(t, []MultipartStreamPart{{Name: "purpose", Value: "batch"}}, nil, 400, "bad request")
	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != 400 || statusErr.Text() != "Bad Request" || string(statusErr.Body) != "bad request" {
		t.Fatalf("err = %v (%T), want an HTTPStatusError 400 Bad Request with body", err, err)
	}
	if perr := providererrors.NewProviderError("test", 0, "", "", err); perr.StatusCode != 400 || perr.ResponseBody != "bad request" {
		t.Fatalf("provider error = %+v", perr)
	}
}

// Ports of packages/provider-utils/src/delete-from-api.test.ts. Go idiom:
// deleteFromApi is Client.DoJSON with Method DELETE over an injected
// RoundTripper.

// TS: packages/provider-utils/src/delete-from-api.test.ts :: deleteFromApi > sends a DELETE request and parses the response
func TestTSPortUT1DeleteFromAPISendsDeleteAndParses(t *testing.T) {
	var seen *http.Request
	client := ut1Client(func(r *http.Request) (*http.Response, error) {
		seen = r
		return ut1JSONResponse(200, "OK", `{"id":"file-123","deleted":true}`), nil
	})
	var out struct {
		ID      string `json:"id"`
		Deleted bool   `json:"deleted"`
	}
	err := client.DoJSON(context.Background(), Request{Method: http.MethodDelete, Path: "/files/file-123", Headers: map[string]string{"Authorization": "Bearer test"}}, &out)
	if err != nil || out.ID != "file-123" || !out.Deleted {
		t.Fatalf("result = %+v, err = %v, want {file-123 true}", out, err)
	}
	if seen.URL.String() != "https://api.test.com/files/file-123" || seen.Method != http.MethodDelete || seen.Header.Get("Authorization") != "Bearer test" {
		t.Fatalf("request = %s %s authorization %q", seen.Method, seen.URL, seen.Header.Get("Authorization"))
	}
}

// TS: packages/provider-utils/src/delete-from-api.test.ts :: deleteFromApi > throws an APICallError for a failed response
func TestTSPortUT1DeleteFromAPIFailedResponseIsAPICallError(t *testing.T) {
	client := ut1Client(func(*http.Request) (*http.Response, error) {
		return ut1JSONResponse(404, "Not Found", "not found"), nil
	})
	var out map[string]any
	err := client.DoJSON(context.Background(), Request{Method: http.MethodDelete, Path: "/files/file-missing"}, &out)
	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != 404 || statusErr.Text() != "Not Found" {
		t.Fatalf("err = %v (%T), want an HTTPStatusError 404 Not Found", err, err)
	}
	if perr := providererrors.NewProviderError("test", 0, "", "", err); perr.StatusCode != 404 || perr.ResponseBody != "not found" {
		t.Fatalf("provider error = %+v", perr)
	}
}
