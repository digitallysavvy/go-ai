package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/anthropic/src/files/anthropic-files.test.ts. The TS tests
// run against a local test server; here an in-memory http.RoundTripper stands
// in for it, so no listener is needed. Idiom differences that apply to every
// case: an unset TS field (undefined) is "" or a nil pointer in Go, an
// AbortSignal is a cancelled context, a thrown error is a returned error.

const tsFilesBase = "https://api.anthropic.com/v1"

type tsFilesCall struct {
	Method string
	URL    string // scheme://host + escaped path
	Query  string // raw query
	Header http.Header
	Body   []byte
}

type tsFilesFake struct {
	mu      sync.Mutex
	calls   []tsFilesCall
	respond func(r *http.Request) (status int, header http.Header, body []byte)
}

func (f *tsFilesFake) RoundTrip(r *http.Request) (*http.Response, error) {
	// A real transport refuses a request whose context is already cancelled.
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	f.mu.Lock()
	f.calls = append(f.calls, tsFilesCall{Method: r.Method, URL: r.URL.Scheme + "://" + r.URL.Host + r.URL.EscapedPath(), Query: r.URL.RawQuery, Header: r.Header.Clone(), Body: body})
	f.mu.Unlock()
	status, h, b := f.respond(r)
	if h == nil {
		h = http.Header{}
	}
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Header: h, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
}

func tsFilesJSON(v interface{}) func(*http.Request) (int, http.Header, []byte) {
	b, _ := json.Marshal(v)
	return func(*http.Request) (int, http.Header, []byte) {
		return 200, http.Header{"Content-Type": {"application/json"}}, b
	}
}

func tsFilesBinary(contentType, body string) func(*http.Request) (int, http.Header, []byte) {
	return func(*http.Request) (int, http.Header, []byte) {
		h := http.Header{}
		if contentType != "" {
			h.Set("Content-Type", contentType)
		}
		return 200, h, []byte(body)
	}
}

// tsFilesAPI builds a provider like the TS createFiles helper (x-api-key
// test-api-key, api.anthropic.com/v1) over the fake transport.
func tsFilesAPI(t *testing.T, f *tsFilesFake, mutate func(*Config)) *FilesAPI {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", "")
	cfg := Config{APIKey: "test-api-key", BaseURL: tsFilesBase, HTTPClient: &http.Client{Transport: f}}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg).Files().(*FilesAPI)
}

var tsFilesSuccess = map[string]interface{}{
	"id": "file-abc123", "type": "file", "filename": "test.pdf", "mime_type": "application/pdf",
	"size_bytes": 12345, "created_at": "2025-04-14T12:00:00Z", "downloadable": true,
}

func tsFilesUpload(t *testing.T, files *FilesAPI, mutate func(*types.UploadFileOptions)) (*types.UploadFileResult, error) {
	t.Helper()
	opts := types.UploadFileOptions{
		Data:      types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}},
		MediaType: "application/octet-stream",
	}
	if mutate != nil {
		mutate(&opts)
	}
	return files.UploadFile(context.Background(), opts)
}

func tsFilesMultipartFile(t *testing.T, c tsFilesCall) *multipart.Part {
	t.Helper()
	mt, params, err := mime.ParseMediaType(c.Header.Get("Content-Type"))
	if err != nil || !strings.HasPrefix(mt, "multipart/") {
		t.Fatalf("Content-Type = %q", c.Header.Get("Content-Type"))
	}
	r := multipart.NewReader(bytes.NewReader(c.Body), params["boundary"])
	for {
		p, err := r.NextPart()
		if err != nil {
			t.Fatalf("no file part: %v", err)
		}
		if p.FormName() == "file" {
			return p
		}
	}
}

const tsMissingID = "file reference is missing an 'anthropic' file id."

func tsMustFail(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > preserves API errors and async request headers for %s
func TestTSPortFilesPreservesAPIErrorsAndAsyncHeaders(t *testing.T) {
	for _, op := range []string{"getFileMetadata", "downloadFile", "deleteFile"} {
		t.Run(op, func(t *testing.T) {
			f := &tsFilesFake{respond: func(*http.Request) (int, http.Header, []byte) {
				return 404, http.Header{"Content-Type": {"application/json"}}, []byte(`{"type":"error","error":{"type":"not_found_error","message":"File not found"}}`)
			}}
			var tokenCalls int
			files := tsFilesAPI(t, f, func(c *Config) {
				c.APIKey = ""
				c.AuthTokenFunc = func(context.Context) (string, error) { tokenCalls++; return "test-token", nil }
			})
			ref := types.ProviderReference{"anthropic": "file-abc123"}
			hdr := map[string]string{"x-request-id": "request-1"}
			var err error
			switch op {
			case "getFileMetadata":
				_, err = files.GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: ref, Headers: hdr})
			case "downloadFile":
				_, err = files.DownloadFile(context.Background(), provider.DownloadFileOptions{File: ref, Headers: hdr})
			case "deleteFile":
				_, err = files.DeleteFile(context.Background(), provider.DeleteFileOptions{File: ref, Headers: hdr})
			}
			var perr *providererrors.ProviderError
			if !errors.As(err, &perr) || perr.StatusCode != 404 || perr.Message != "File not found" {
				t.Fatalf("err = %#v, want statusCode 404 and message 'File not found'", err)
			}
			if tokenCalls != 1 {
				t.Errorf("token supplier called %d times, want once", tokenCalls)
			}
			h := f.calls[0].Header
			if h.Get("authorization") != "Bearer test-token" || h.Get("x-request-id") != "request-1" || h.Get("anthropic-beta") != "files-api-2025-04-14" {
				t.Errorf("request headers = %v", h)
			}
		})
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > sends POST to /v1/files with correct beta header
func TestTSPortFilesUploadSendsPostWithBetaHeader(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	if _, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].Method != "POST" || f.calls[0].URL != "https://api.anthropic.com/v1/files" {
		t.Fatalf("calls = %+v", f.calls)
	}
	if got := f.calls[0].Header.Get("anthropic-beta"); got != "files-api-2025-04-14" {
		t.Errorf("anthropic-beta = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > rejects stream data at runtime and cancels the stream
func TestTSPortFilesUploadRejectsStreamData(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	s := &tsCancelSpy{Reader: strings.NewReader("data")}
	_, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), func(o *types.UploadFileOptions) {
		o.Data = types.FileData{Type: types.FileDataTypeStream, Stream: s}
	})
	var unsup *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsup) {
		t.Fatalf("err = %#v, want UnsupportedFunctionalityError", err)
	}
	if !s.closed {
		t.Error("the stream was not cancelled (closed)")
	}
	if len(f.calls) != 0 {
		t.Errorf("%d requests were sent", len(f.calls))
	}
}

type tsCancelSpy struct {
	io.Reader
	closed bool
}

func (s *tsCancelSpy) Close() error { s.closed = true; return nil }

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > threads per-call headers and abortSignal
func TestTSPortFilesUploadThreadsHeadersAndAbortSignal(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	files := tsFilesAPI(t, f, nil)
	if _, err := tsFilesUpload(t, files, func(o *types.UploadFileOptions) { o.Headers = map[string]string{"x-request-id": "req-1"} }); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Header.Get("x-request-id"); got != "req-1" {
		t.Errorf("x-request-id = %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := files.UploadFile(ctx, types.UploadFileOptions{
		Data:      types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}},
		MediaType: "application/octet-stream",
	})
	if err == nil {
		t.Fatal("an upload with a cancelled context succeeded")
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > sends x-api-key header
func TestTSPortFilesUploadSendsAPIKeyHeader(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	if _, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Header.Get("x-api-key"); got != "test-api-key" {
		t.Errorf("x-api-key = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > resolves auth tokens for each upload without changing beta header precedence
func TestTSPortFilesUploadResolvesAuthTokenPerUpload(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	tokens := []string{"first-token", "refreshed-token"}
	var calls int
	files := tsFilesAPI(t, f, func(c *Config) {
		c.APIKey = ""
		c.Headers = map[string]string{"anthropic-beta": "provider-beta"}
		c.AuthTokenFunc = func(context.Context) (string, error) { calls++; return tokens[calls-1], nil }
	})
	for i := 0; i < 2; i++ {
		_, err := tsFilesUpload(t, files, func(o *types.UploadFileOptions) {
			o.Headers = map[string]string{"anthropic-beta": "request-beta,files-api-2025-04-14"}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Errorf("token supplier called %d times, want 2", calls)
	}
	for i, want := range []string{"Bearer first-token", "Bearer refreshed-token"} {
		c := f.calls[i]
		if got := c.Header.Get("authorization"); got != want {
			t.Errorf("call %d authorization = %q, want %q", i, got, want)
		}
		if got := c.Header.Values("x-api-key"); len(got) != 0 {
			t.Errorf("call %d x-api-key = %q, want none", i, got)
		}
		if got := c.Header.Values("anthropic-beta"); len(got) != 1 || got[0] != "request-beta,files-api-2025-04-14" {
			t.Errorf("call %d anthropic-beta = %q", i, got)
		}
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > sends multipart form data with file
func TestTSPortFilesUploadSendsMultipartFile(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	if _, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil); err != nil {
		t.Fatal(err)
	}
	if p := tsFilesMultipartFile(t, f.calls[0]); p == nil {
		t.Fatal("no file part")
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > uses default filename "blob" when not specified
func TestTSPortFilesUploadDefaultFilenameBlob(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	if _, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil); err != nil {
		t.Fatal(err)
	}
	if got := tsFilesMultipartFile(t, f.calls[0]).FileName(); got != "blob" {
		t.Errorf("filename = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > uses custom filename from spec options
func TestTSPortFilesUploadCustomFilename(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	_, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), func(o *types.UploadFileOptions) { o.Filename = "custom-name.pdf" })
	if err != nil {
		t.Fatal(err)
	}
	if got := tsFilesMultipartFile(t, f.calls[0]).FileName(); got != "custom-name.pdf" {
		t.Errorf("filename = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > uses mediaType from spec options
func TestTSPortFilesUploadMediaTypeFromOptions(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	_, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), func(o *types.UploadFileOptions) { o.MediaType = "application/pdf" })
	if err != nil {
		t.Fatal(err)
	}
	if got := tsFilesMultipartFile(t, f.calls[0]).Header.Get("Content-Type"); got != "application/pdf" {
		t.Errorf("file part type = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > returns providerReference with anthropic key set to file ID
func TestTSPortFilesUploadReturnsProviderReference(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	res, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "file-abc123"}) {
		t.Errorf("providerReference = %v", res.ProviderReference)
	}
}

var tsFilesWantMetadata = map[string]interface{}{
	"anthropic": map[string]interface{}{
		"filename": "test.pdf", "mimeType": "application/pdf", "sizeBytes": int64(12345),
		"createdAt": "2025-04-14T12:00:00Z", "downloadable": true,
	},
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > returns providerMetadata with response data
func TestTSPortFilesUploadReturnsProviderMetadata(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	res, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Go: sizeBytes is an int64 (TS number).
	if !reflect.DeepEqual(res.ProviderMetadata, tsFilesWantMetadata) {
		t.Errorf("providerMetadata = %#v", res.ProviderMetadata)
	}
}

func tsFilesWith(overrides map[string]interface{}) map[string]interface{} {
	m := map[string]interface{}{}
	for k, v := range tsFilesSuccess {
		m[k] = v
	}
	for k, v := range overrides {
		m[k] = v
	}
	return m
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > omits downloadable from providerMetadata when null
func TestTSPortFilesUploadOmitsNullDownloadable(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesWith(map[string]interface{}{"downloadable": nil}))}
	res, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := res.ProviderMetadata["anthropic"].(map[string]interface{})
	if _, ok := meta["downloadable"]; ok || meta == nil {
		t.Errorf("providerMetadata.anthropic = %#v, want no downloadable key", meta)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > uploadFile > handles base64 string data
func TestTSPortFilesUploadHandlesBase64StringData(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	res, err := tsFilesUpload(t, tsFilesAPI(t, f, nil), func(o *types.UploadFileOptions) {
		o.Data = types.FileData{Type: types.FileDataTypeData, DataString: "AQID"}
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "file-abc123"}) {
		t.Errorf("providerReference = %v", res.ProviderReference)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > maps upload and metadata fields consistently with expiry %s
func TestTSPortFilesUploadAndMetadataAreConsistent(t *testing.T) {
	two7 := "2027-01-01T00:00:00Z"
	for _, tc := range []struct {
		name    string
		body    map[string]interface{}
		expires *string
	}{
		{"undefined", tsFilesWith(nil), nil},
		{"null", tsFilesWith(map[string]interface{}{"expires_at": nil}), nil},
		{two7, tsFilesWith(map[string]interface{}{"expires_at": two7}), &two7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &tsFilesFake{respond: tsFilesJSON(tc.body)}
			files := tsFilesAPI(t, f, nil)
			up, err := files.UploadFile(context.Background(), types.UploadFileOptions{
				Data: types.FileData{Type: types.FileDataTypeText, Text: "hello"}, MediaType: "text/plain",
			})
			if err != nil {
				t.Fatal(err)
			}
			md, err := files.GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: up.ProviderReference})
			if err != nil {
				t.Fatal(err)
			}
			// expect(metadata).toEqual(uploaded): the two Go result types carry the same fields.
			if !reflect.DeepEqual(md.ProviderReference, up.ProviderReference) || md.Filename != up.Filename || md.MediaType != up.MediaType ||
				!reflect.DeepEqual(md.ByteSize, up.ByteSize) || !reflect.DeepEqual(md.CreatedAt, up.CreatedAt) || !reflect.DeepEqual(md.ExpiresAt, up.ExpiresAt) ||
				!reflect.DeepEqual(md.ProviderMetadata, up.ProviderMetadata) || !reflect.DeepEqual(md.Warnings, up.Warnings) {
				t.Fatalf("metadata %+v != uploaded %+v", md, up)
			}
			created := time.Date(2025, 4, 14, 12, 0, 0, 0, time.UTC)
			if md.MediaType != "application/pdf" || md.ByteSize == nil || *md.ByteSize != 12345 || md.CreatedAt == nil || !md.CreatedAt.Equal(created) {
				t.Errorf("metadata = %+v", md)
			}
			if tc.expires == nil {
				if md.ExpiresAt != nil {
					t.Errorf("expiresAt = %v, want unset", md.ExpiresAt)
				}
			} else if want, _ := time.Parse(time.RFC3339, *tc.expires); md.ExpiresAt == nil || !md.ExpiresAt.Equal(want) {
				t.Errorf("expiresAt = %v, want %v", md.ExpiresAt, want)
			}
		})
	}
}

func tsFilesDelete(t *testing.T, f *tsFilesFake, ref types.ProviderReference, mutate func(*provider.DeleteFileOptions)) (*provider.DeleteFileResult, error) {
	t.Helper()
	opts := provider.DeleteFileOptions{File: ref}
	if mutate != nil {
		mutate(&opts)
	}
	return tsFilesAPI(t, f, nil).DeleteFile(context.Background(), opts)
}

var tsFilesDeleted = map[string]interface{}{"id": "file-abc123", "type": "file_deleted"}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should delete a file via DELETE
func TestTSPortFilesDeleteViaDELETE(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesDeleted)}
	res, err := tsFilesDelete(t, f, types.ProviderReference{"anthropic": "file-abc123"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls[0].Method != "DELETE" || !res.Deleted || !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "file-abc123"}) {
		t.Errorf("method %s, result %+v", f.calls[0].Method, res)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > reports successful deletion with an omitted/null type (%s)
func TestTSPortFilesDeleteOmittedOrNullType(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]interface{}
	}{
		{"undefined", map[string]interface{}{"id": "file-abc123"}},
		{"null", map[string]interface{}{"id": "file-abc123", "type": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &tsFilesFake{respond: tsFilesJSON(tc.body)}
			res, err := tsFilesDelete(t, f, types.ProviderReference{"anthropic": "file-abc123"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !res.Deleted || !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "file-abc123"}) {
				t.Errorf("result = %+v", res)
			}
		})
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should reject a blank anthropic file id
func TestTSPortFilesDeleteRejectsBlankID(t *testing.T) {
	files := tsFilesAPI(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, nil)
	_, err := files.DeleteFile(context.Background(), provider.DeleteFileOptions{File: types.ProviderReference{"anthropic": ""}})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should reject a whitespace-only anthropic file id
func TestTSPortFilesDeleteRejectsWhitespaceID(t *testing.T) {
	files := tsFilesAPI(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, nil)
	_, err := files.DeleteFile(context.Background(), provider.DeleteFileOptions{File: types.ProviderReference{"anthropic": "   "}})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should reject a reference without an anthropic file id
func TestTSPortFilesDeleteRejectsReferenceWithoutID(t *testing.T) {
	files := tsFilesAPI(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, nil)
	_, err := files.DeleteFile(context.Background(), provider.DeleteFileOptions{File: types.ProviderReference{"other": "file-abc123"}})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should send anthropic-beta header
func TestTSPortFilesDeleteSendsBetaHeader(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesDeleted)}
	if _, err := tsFilesDelete(t, f, types.ProviderReference{"anthropic": "file-abc123"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Header.Get("anthropic-beta"); got != "files-api-2025-04-14" {
		t.Errorf("anthropic-beta = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should support abortSignal
func TestTSPortFilesDeleteSupportsAbortSignal(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesDeleted)}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := tsFilesAPI(t, f, nil).DeleteFile(ctx, provider.DeleteFileOptions{File: types.ProviderReference{"anthropic": "file-abc123"}})
	if err == nil {
		t.Fatal("DeleteFile with a cancelled context succeeded")
	}
}

var tsFilesIDCases = []struct{ id, encoded string }{
	{".", "%252E"}, {"..", "%252E%252E"}, {"file/a?#%", "file%2Fa%3F%23%25"},
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > deleteFile > should encode file id $fileId as one URL path segment
func TestTSPortFilesDeleteEncodesFileID(t *testing.T) {
	for _, tc := range tsFilesIDCases {
		t.Run(tc.id, func(t *testing.T) {
			f := &tsFilesFake{respond: tsFilesJSON(map[string]interface{}{"id": tc.id})}
			if _, err := tsFilesDelete(t, f, types.ProviderReference{"anthropic": tc.id}, nil); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 1 || f.calls[0].URL != "https://api.anthropic.com/v1/files/"+tc.encoded {
				t.Errorf("calls = %+v, want one to /v1/files/%s", f.calls, tc.encoded)
			}
		})
	}
}

func tsFilesMetadata(t *testing.T, f *tsFilesFake, ref types.ProviderReference) (*provider.FileMetadataResult, error) {
	t.Helper()
	return tsFilesAPI(t, f, nil).GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: ref})
}

var tsFilesNoDownloadable = tsFilesWith(map[string]interface{}{"downloadable": nil})

func init() { delete(tsFilesNoDownloadable, "downloadable") }

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should retrieve file metadata via GET
func TestTSPortFilesGetMetadataViaGET(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}
	res, err := tsFilesMetadata(t, f, types.ProviderReference{"anthropic": "file-abc123"})
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2025, 4, 14, 12, 0, 0, 0, time.UTC)
	if f.calls[0].Method != "GET" || !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "file-abc123"}) ||
		res.Filename != "test.pdf" || res.MediaType != "application/pdf" || res.ByteSize == nil || *res.ByteSize != 12345 ||
		res.CreatedAt == nil || !res.CreatedAt.Equal(created) {
		t.Errorf("method %s, result %+v", f.calls[0].Method, res)
	}
	if !reflect.DeepEqual(res.ProviderMetadata, tsFilesWantMetadata) {
		t.Errorf("providerMetadata = %#v", res.ProviderMetadata)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should handle metadata without downloadable field
func TestTSPortFilesGetMetadataWithoutDownloadable(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesNoDownloadable)}
	res, err := tsFilesMetadata(t, f, types.ProviderReference{"anthropic": "file-abc123"})
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := res.ProviderMetadata["anthropic"].(map[string]interface{})
	if _, ok := meta["downloadable"]; ok || meta == nil {
		t.Errorf("providerMetadata.anthropic = %#v, want no downloadable key", meta)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > handles omitted or null metadata fields: %j
func TestTSPortFilesGetMetadataOmittedOrNullFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]interface{}
	}{
		{"only id", map[string]interface{}{"id": "file-abc123"}},
		{"nulls", map[string]interface{}{"id": "file-abc123", "type": nil, "filename": nil, "mime_type": nil, "size_bytes": nil, "created_at": nil, "downloadable": nil}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &tsFilesFake{respond: tsFilesJSON(tc.body)}
			res, err := tsFilesMetadata(t, f, types.ProviderReference{"anthropic": "file-abc123"})
			if err != nil {
				t.Fatal(err)
			}
			// Go: undefined is "" for filename and nil for byteSize / createdAt.
			if !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"anthropic": "file-abc123"}) || res.Filename != "" || res.ByteSize != nil || res.CreatedAt != nil {
				t.Errorf("result = %+v", res)
			}
		})
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should reject a blank anthropic file id
func TestTSPortFilesGetMetadataRejectsBlankID(t *testing.T) {
	_, err := tsFilesMetadata(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, types.ProviderReference{"anthropic": ""})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should reject a whitespace-only anthropic file id
func TestTSPortFilesGetMetadataRejectsWhitespaceID(t *testing.T) {
	_, err := tsFilesMetadata(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, types.ProviderReference{"anthropic": "   "})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should reject a reference without an anthropic file id
func TestTSPortFilesGetMetadataRejectsReferenceWithoutID(t *testing.T) {
	_, err := tsFilesMetadata(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, types.ProviderReference{"other": "file-abc123"})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should send anthropic-beta header
func TestTSPortFilesGetMetadataSendsBetaHeader(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesJSON(tsFilesNoDownloadable)}
	if _, err := tsFilesMetadata(t, f, types.ProviderReference{"anthropic": "file-abc123"}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[0].Header.Get("anthropic-beta"); got != "files-api-2025-04-14" {
		t.Errorf("anthropic-beta = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should support abortSignal
func TestTSPortFilesGetMetadataSupportsAbortSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	files := tsFilesAPI(t, &tsFilesFake{respond: tsFilesJSON(tsFilesSuccess)}, nil)
	if _, err := files.GetFileMetadata(ctx, provider.FileMetadataOptions{File: types.ProviderReference{"anthropic": "file-abc123"}}); err == nil {
		t.Fatal("GetFileMetadata with a cancelled context succeeded")
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > getFileMetadata > should encode file id $fileId as one URL path segment
func TestTSPortFilesGetMetadataEncodesFileID(t *testing.T) {
	for _, tc := range tsFilesIDCases {
		t.Run(tc.id, func(t *testing.T) {
			body := tsFilesWith(map[string]interface{}{"id": tc.id})
			delete(body, "downloadable")
			f := &tsFilesFake{respond: tsFilesJSON(body)}
			if _, err := tsFilesMetadata(t, f, types.ProviderReference{"anthropic": tc.id}); err != nil {
				t.Fatal(err)
			}
			if len(f.calls) != 1 || f.calls[0].URL != "https://api.anthropic.com/v1/files/"+tc.encoded {
				t.Errorf("calls = %+v, want one to /v1/files/%s", f.calls, tc.encoded)
			}
		})
	}
}

func tsFilesDownload(t *testing.T, f *tsFilesFake, ref types.ProviderReference) (*provider.DownloadFileResult, error) {
	t.Helper()
	return tsFilesAPI(t, f, nil).DownloadFile(context.Background(), provider.DownloadFileOptions{File: ref})
}

func tsReadAll(t *testing.T, r *provider.DownloadFileResult) string {
	t.Helper()
	defer func() { _ = r.Content.Close() }()
	b, err := io.ReadAll(r.Content)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > omits unknown download media types (%s)
func TestTSPortFilesDownloadOmitsUnknownMediaTypes(t *testing.T) {
	for _, tc := range []struct{ name, contentType string }{{"undefined", ""}, {"empty", ""}, {"charset only", "; charset=utf-8"}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &tsFilesFake{respond: func(*http.Request) (int, http.Header, []byte) {
				h := http.Header{}
				if tc.name != "undefined" {
					h["Content-Type"] = []string{tc.contentType} // present, possibly empty
				}
				return 200, h, []byte("file content")
			}}
			res, err := tsFilesDownload(t, f, types.ProviderReference{"anthropic": "file-abc123"})
			if err != nil {
				t.Fatal(err)
			}
			if res.MediaType != "" {
				t.Errorf("mediaType = %q, want unset", res.MediaType)
			}
			if got := tsReadAll(t, res); got != "file content" {
				t.Errorf("content = %q", got)
			}
		})
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should download file content as a stream
func TestTSPortFilesDownloadAsStream(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesBinary("application/octet-stream", "test file content")}
	res, err := tsFilesDownload(t, f, types.ProviderReference{"anthropic": "file-abc123"})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls[0].Method != "GET" || res.Content == nil {
		t.Fatalf("method %s, content %v", f.calls[0].Method, res.Content)
	}
	if got := tsReadAll(t, res); got != "test file content" {
		t.Errorf("content = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should expose the response content type as mediaType (parameters stripped)
func TestTSPortFilesDownloadMediaTypeStripsParameters(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesBinary("application/pdf; charset=utf-8", "test file content")}
	res, err := tsFilesDownload(t, f, types.ProviderReference{"anthropic": "file-abc123"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Content.Close() }()
	if res.MediaType != "application/pdf" {
		t.Errorf("mediaType = %q", res.MediaType)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > uses the test server default content-type header
func TestTSPortFilesDownloadUsesServerDefaultContentType(t *testing.T) {
	// The TS test server answers a binary response with application/octet-stream
	// when no header is given; the fake sends that header explicitly.
	f := &tsFilesFake{respond: tsFilesBinary("application/octet-stream", "test file content")}
	res, err := tsFilesDownload(t, f, types.ProviderReference{"anthropic": "file-abc123"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Content.Close() }()
	if res.MediaType != "application/octet-stream" {
		t.Errorf("mediaType = %q", res.MediaType)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should reject a blank anthropic file id
func TestTSPortFilesDownloadRejectsBlankID(t *testing.T) {
	_, err := tsFilesDownload(t, &tsFilesFake{respond: tsFilesBinary("", "x")}, types.ProviderReference{"anthropic": ""})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should reject a whitespace-only anthropic file id
func TestTSPortFilesDownloadRejectsWhitespaceID(t *testing.T) {
	_, err := tsFilesDownload(t, &tsFilesFake{respond: tsFilesBinary("", "x")}, types.ProviderReference{"anthropic": "   "})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should reject a reference without an anthropic file id
func TestTSPortFilesDownloadRejectsReferenceWithoutID(t *testing.T) {
	_, err := tsFilesDownload(t, &tsFilesFake{respond: tsFilesBinary("", "x")}, types.ProviderReference{"other": "file-abc123"})
	tsMustFail(t, err, tsMissingID)
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should send anthropic-beta header
func TestTSPortFilesDownloadSendsBetaHeader(t *testing.T) {
	f := &tsFilesFake{respond: tsFilesBinary("application/octet-stream", "test file content")}
	res, err := tsFilesDownload(t, f, types.ProviderReference{"anthropic": "file-abc123"})
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Content.Close()
	if got := f.calls[0].Header.Get("anthropic-beta"); got != "files-api-2025-04-14" {
		t.Errorf("anthropic-beta = %q", got)
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should support abortSignal
func TestTSPortFilesDownloadSupportsAbortSignal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	files := tsFilesAPI(t, &tsFilesFake{respond: tsFilesBinary("", "x")}, nil)
	if _, err := files.DownloadFile(ctx, provider.DownloadFileOptions{File: types.ProviderReference{"anthropic": "file-abc123"}}); err == nil {
		t.Fatal("DownloadFile with a cancelled context succeeded")
	}
}

// TS: packages/anthropic/src/files/anthropic-files.test.ts :: AnthropicFiles > downloadFile > should encode file id $fileId as one URL path segment
func TestTSPortFilesDownloadEncodesFileID(t *testing.T) {
	for _, tc := range tsFilesIDCases {
		t.Run(tc.id, func(t *testing.T) {
			f := &tsFilesFake{respond: tsFilesBinary("application/pdf", "test file content")}
			res, err := tsFilesDownload(t, f, types.ProviderReference{"anthropic": tc.id})
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Content.Close()
			if len(f.calls) != 1 || f.calls[0].URL != "https://api.anthropic.com/v1/files/"+tc.encoded+"/content" {
				t.Errorf("calls = %+v, want one to /v1/files/%s/content", f.calls, tc.encoded)
			}
		})
	}
}
