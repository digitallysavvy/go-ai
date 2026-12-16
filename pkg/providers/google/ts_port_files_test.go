package google

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/google/src/google-files.test.ts. The TS createMockFiles
// fetch is a RoundTripper; no request leaves the process.

const filesBase = "https://generativelanguage.googleapis.com/v1beta"

func filesDefaultResource() map[string]interface{} {
	return map[string]interface{}{
		"name": "files/abc123", "displayName": "test-file", "mimeType": "application/pdf", "sizeBytes": "1024",
		"createTime": "2025-01-01T00:00:00Z", "updateTime": "2025-01-01T00:00:00Z", "expirationTime": "2025-01-02T00:00:00Z",
		"sha256Hash": "abc123hash", "uri": "https://generativelanguage.googleapis.com/v1beta/files/abc123", "state": "ACTIVE",
	}
}

type filesCall struct {
	req  *http.Request
	body []byte
}

type filesMock struct {
	mu            sync.Mutex
	fileResource  map[string]interface{}
	uploadURL     string
	initStatus    int
	uploadStatus  int
	pollResponses []string
	pollIndex     int
	calls         []filesCall
	noUploadURL   bool // the init response carries no x-goog-upload-url
	onRequest     func(*http.Request)
}

func newFilesMock() *filesMock {
	return &filesMock{fileResource: filesDefaultResource(), uploadURL: "https://upload.example.com/resume", initStatus: 200, uploadStatus: 200}
}

func filesResp(status int, hdr map[string]string, body string) *http.Response {
	h := http.Header{}
	for k, v := range hdr {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func (m *filesMock) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, filesCall{r, body})
	if m.onRequest != nil {
		m.onRequest(r)
	}
	u := r.URL.String()
	withState := func(state string) string {
		res := map[string]interface{}{}
		for k, v := range m.fileResource {
			res[k] = v
		}
		res["state"] = state
		b, _ := json.Marshal(res)
		return string(b)
	}
	switch {
	case strings.Contains(u, "/upload/v1beta/files") && r.Method == http.MethodPost && r.Header.Get("X-Goog-Upload-Command") == "start":
		if m.initStatus != 200 {
			return filesResp(m.initStatus, nil, "Init error"), nil
		}
		if m.noUploadURL {
			return filesResp(200, nil, ""), nil
		}
		return filesResp(200, map[string]string{"x-goog-upload-url": m.uploadURL}, ""), nil
	case u == m.uploadURL:
		if m.uploadStatus != 200 {
			return filesResp(m.uploadStatus, nil, "Upload error"), nil
		}
		state, _ := m.fileResource["state"].(string)
		if len(m.pollResponses) > 0 {
			state = m.pollResponses[0]
		}
		return filesResp(200, map[string]string{"Content-Type": "application/json"}, `{"file":`+withState(state)+`}`), nil
	case strings.HasPrefix(u, filesBase+"/"):
		m.pollIndex++
		state, _ := m.fileResource["state"].(string)
		if m.pollIndex < len(m.pollResponses) {
			state = m.pollResponses[m.pollIndex]
		}
		return filesResp(200, map[string]string{"Content-Type": "application/json"}, withState(state)), nil
	}
	return filesResp(404, nil, "Not found"), nil
}

func (m *filesMock) files() *FilesAPI {
	p := New(Config{APIKey: "test-api-key", BaseURL: filesBase, HTTPClient: &http.Client{Transport: m}})
	return p.Files().(*FilesAPI)
}

func (m *filesMock) find(pred func(filesCall) bool) *filesCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.calls {
		if pred(m.calls[i]) {
			return &m.calls[i]
		}
	}
	return nil
}

func filesUpload(t *testing.T, f *FilesAPI, data []byte, mediaType string, opts map[string]interface{}) (*types.UploadFileResult, error) {
	t.Helper()
	return f.UploadFile(context.Background(), types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeData, Data: data}, MediaType: mediaType, ProviderOptions: opts,
	})
}

func filesMustUpload(t *testing.T, f *FilesAPI, data []byte, mediaType string, opts map[string]interface{}) *types.UploadFileResult {
	t.Helper()
	res, err := filesUpload(t, f, data, mediaType, opts)
	if err != nil {
		t.Fatalf("UploadFile() = %v", err)
	}
	return res
}

type filesCtxKey struct{}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should reject stream data at runtime and cancel the stream
func TestTSPortGoogleFilesRejectsStreamData(t *testing.T) {
	m := newFilesMock()
	rc := &closeSpy{Reader: strings.NewReader("abc")}
	_, err := m.files().UploadFile(context.Background(), types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeStream, Stream: rc}, MediaType: "application/pdf",
	})
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) {
		t.Fatalf("err = %v, want UnsupportedFunctionalityError", err)
	}
	if !rc.closed {
		t.Fatal("the stream was not released (TS: cancel called)")
	}
	if len(m.calls) != 0 {
		t.Fatalf("%d requests were made", len(m.calls))
	}
}

type closeSpy struct {
	io.Reader
	closed bool
}

func (c *closeSpy) Close() error { c.closed = true; return nil }

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should thread per-call headers and abortSignal through the upload
func TestTSPortGoogleFilesThreadsHeadersAndAbortSignal(t *testing.T) {
	m := newFilesMock()
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), filesCtxKey{}, "caller"))
	defer cancel()
	_, err := m.files().UploadFile(ctx, types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeData, Data: []byte{1, 2, 3}}, MediaType: "application/pdf",
		Headers: map[string]string{"x-request-id": "req-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	init := m.find(func(c filesCall) bool { return strings.Contains(c.req.URL.String(), "/upload/v1beta/files") })
	up := m.find(func(c filesCall) bool { return c.req.URL.String() == "https://upload.example.com/resume" })
	if init == nil || up == nil {
		t.Fatal("missing init or upload call")
	}
	if got := init.req.Header.Get("x-request-id"); got != "req-1" {
		t.Errorf("x-request-id on init = %q", got)
	}
	// An AbortSignal is a context here: both requests must carry the caller's
	// context (derive from it and end with it). TS asserts signal identity.
	for name, c := range map[string]*filesCall{"init": init, "upload": up} {
		if c.req.Context().Value(filesCtxKey{}) != "caller" {
			t.Errorf("%s request context does not derive from the caller context", name)
		}
		cancel()
		if c.req.Context().Err() == nil {
			t.Errorf("%s request context is not cancelled with the caller context", name)
		}
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should send correct headers for resumable upload initiation
func TestTSPortGoogleFilesResumableInitHeaders(t *testing.T) {
	m := newFilesMock()
	filesMustUpload(t, m.files(), []byte{1, 2, 3}, "application/pdf", nil)
	init := m.find(func(c filesCall) bool { return strings.Contains(c.req.URL.String(), "/upload/v1beta/files") })
	want := map[string]string{
		"X-Goog-Upload-Protocol": "resumable", "X-Goog-Upload-Command": "start", "X-Goog-Upload-Header-Content-Length": "3",
		"X-Goog-Upload-Header-Content-Type": "application/pdf", "Content-Type": "application/json", "x-goog-api-key": "test-api-key",
	}
	for k, v := range want {
		if got := init.req.Header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func filesInitBody(t *testing.T, m *filesMock) map[string]interface{} {
	t.Helper()
	init := m.find(func(c filesCall) bool {
		return strings.Contains(c.req.URL.String(), "/upload/v1beta/files") && len(c.body) > 0
	})
	if init == nil {
		t.Fatal("no init body")
	}
	var got map[string]interface{}
	if err := json.Unmarshal(init.body, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should include displayName in initiation body when provided
func TestTSPortGoogleFilesIncludesDisplayName(t *testing.T) {
	m := newFilesMock()
	filesMustUpload(t, m.files(), []byte{1}, "text/plain", map[string]interface{}{"google": map[string]interface{}{"displayName": "my-document"}})
	want := map[string]interface{}{"file": map[string]interface{}{"display_name": "my-document"}}
	if got := filesInitBody(t, m); !jsonEq(got, want) {
		t.Fatalf("body = %v", got)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should omit displayName from body when not provided
func TestTSPortGoogleFilesOmitsDisplayName(t *testing.T) {
	m := newFilesMock()
	filesMustUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if got := filesInitBody(t, m); !jsonEq(got, map[string]interface{}{"file": map[string]interface{}{}}) {
		t.Fatalf("body = %v", got)
	}
}

func jsonEq(a, b interface{}) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

// A Go request has no JS Uint8Array body: the TS assertion that the header
// map has no Content-Length property cannot be made, because net/http ignores
// a Content-Length header on a client request and writes the length of the
// body; the request's ContentLength (3) is asserted instead.
// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should send ArrayBuffer-backed data and let fetch derive its content length
func TestTSPortGoogleFilesSendsBufferDataWithDerivedLength(t *testing.T) {
	m := newFilesMock()
	m.uploadURL = "https://upload.example.com/resume-session"
	filesMustUpload(t, m.files(), []byte{10, 20, 30}, "application/octet-stream", map[string]interface{}{})
	up := m.find(func(c filesCall) bool { return c.req.URL.String() == m.uploadURL })
	if up.req.Method != http.MethodPost {
		t.Errorf("method = %s", up.req.Method)
	}
	if up.req.Header.Get("X-Goog-Upload-Offset") != "0" || up.req.Header.Get("X-Goog-Upload-Command") != "upload, finalize" {
		t.Errorf("headers = %v", up.req.Header)
	}
	if up.req.ContentLength != 3 || !bytes.Equal(up.body, []byte{10, 20, 30}) {
		t.Errorf("ContentLength = %d, body = %v", up.req.ContentLength, up.body)
	}
}

// JS identity (`body toBe bytes`) cannot be asserted in Go; the nearest input
// is a 3-byte window into a 5-byte buffer, and the body must be exactly that
// window, not the whole buffer.
// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should preserve ArrayBuffer-backed upload data
func TestTSPortGoogleFilesPreservesBufferWindow(t *testing.T) {
	m := newFilesMock()
	buf := make([]byte, 5)
	view := buf[1:4]
	copy(view, []byte{10, 20, 30})
	filesMustUpload(t, m.files(), view, "application/octet-stream", map[string]interface{}{})
	up := m.find(func(c filesCall) bool { return c.req.URL.String() == m.uploadURL })
	if !bytes.Equal(up.body, []byte{10, 20, 30}) {
		t.Fatalf("body = %v", up.body)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should return providerReference with google key set to file URI
func TestTSPortGoogleFilesProviderReference(t *testing.T) {
	res := filesMustUpload(t, newFilesMock().files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if len(res.ProviderReference) != 1 || res.ProviderReference["google"] != "https://generativelanguage.googleapis.com/v1beta/files/abc123" {
		t.Fatalf("providerReference = %v", res.ProviderReference)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should return empty warnings when filename is not provided
func TestTSPortGoogleFilesEmptyWarnings(t *testing.T) {
	res := filesMustUpload(t, newFilesMock().files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if res.Warnings == nil || len(res.Warnings) != 0 {
		t.Fatalf("warnings = %#v, want an empty list", res.Warnings)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should return unsupported warning when filename is provided
func TestTSPortGoogleFilesFilenameWarning(t *testing.T) {
	res, err := newFilesMock().files().UploadFile(context.Background(), types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeData, Data: []byte{1}}, MediaType: "application/octet-stream",
		Filename: "test.pdf", ProviderOptions: map[string]interface{}{},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 1 || res.Warnings[0].Type != "unsupported" || res.Warnings[0].Feature != "filename" {
		t.Fatalf("warnings = %+v", res.Warnings)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should return providerMetadata with file details
func TestTSPortGoogleFilesProviderMetadata(t *testing.T) {
	res := filesMustUpload(t, newFilesMock().files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	want := map[string]interface{}{"google": map[string]interface{}{
		"name": "files/abc123", "displayName": "test-file", "mimeType": "application/pdf", "sizeBytes": "1024", "state": "ACTIVE",
		"uri":        "https://generativelanguage.googleapis.com/v1beta/files/abc123",
		"createTime": "2025-01-01T00:00:00Z", "updateTime": "2025-01-01T00:00:00Z", "expirationTime": "2025-01-02T00:00:00Z", "sha256Hash": "abc123hash",
	}}
	if !jsonEq(res.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %v", res.ProviderMetadata)
	}
}

// TS passes a base64 string ({type:'data', data: btoa('hello')}); Go carries it as DataString.
// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > should handle base64 string data
func TestTSPortGoogleFilesBase64StringData(t *testing.T) {
	m := newFilesMock()
	_, err := m.files().UploadFile(context.Background(), types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeData, DataString: "aGVsbG8="}, MediaType: "application/octet-stream", ProviderOptions: map[string]interface{}{},
	})
	if err != nil {
		t.Fatal(err)
	}
	up := m.find(func(c filesCall) bool { return c.req.URL.String() == m.uploadURL })
	if string(up.body) != "hello" {
		t.Fatalf("upload body = %q", up.body)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > polling > should preserve $name in the polling URL
func TestTSPortGoogleFilesPollingURL(t *testing.T) {
	for _, tc := range []struct{ name, expectedPath, key string }{
		{"files/abc/../../secret", "files%2Fabc%2F..%2F..%2Fsecret", ""},
		{"files/.", "files/%252E", ""},
		{"files/..", "files/%252E%252E", ""},
		{".", "%252E", ""},
		{"..", "%252E%252E", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newFilesMock()
			m.fileResource["name"] = tc.name
			m.pollResponses = []string{"PROCESSING", "ACTIVE"}
			var pollURL string
			m.onRequest = func(r *http.Request) {
				if strings.HasPrefix(r.URL.String(), filesBase+"/") {
					pollURL = r.URL.String()
				}
			}
			filesMustUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{"google": map[string]interface{}{"pollIntervalMs": 1}})
			if pollURL != filesBase+"/"+tc.expectedPath {
				t.Fatalf("poll URL = %q, want %q", pollURL, filesBase+"/"+tc.expectedPath)
			}
		})
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > polling > should reject promptly when aborted during the polling delay
func TestTSPortGoogleFilesAbortDuringPollingDelay(t *testing.T) {
	m := newFilesMock()
	m.pollResponses = []string{"PROCESSING", "PROCESSING"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	time.AfterFunc(10*time.Millisecond, cancel)
	start := time.Now()
	_, err := m.files().UploadFile(ctx, types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeData, Data: []byte{1}}, MediaType: "application/octet-stream",
		ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"pollIntervalMs": 60000, "pollTimeoutMs": 120000}},
	})
	if err == nil {
		t.Fatal("expected an error")
	}
	if d := time.Since(start); d >= 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > polling > should poll until file state becomes ACTIVE
func TestTSPortGoogleFilesPollsUntilActive(t *testing.T) {
	m := newFilesMock()
	m.pollResponses = []string{"PROCESSING", "PROCESSING", "ACTIVE"}
	res := filesMustUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{"google": map[string]interface{}{"pollIntervalMs": 10}})
	if res.ProviderReference["google"] != "https://generativelanguage.googleapis.com/v1beta/files/abc123" {
		t.Fatalf("providerReference = %v", res.ProviderReference)
	}
	var polls []string
	for _, c := range m.calls {
		if strings.Contains(c.req.URL.String(), "files/abc123") {
			polls = append(polls, c.req.URL.String())
		}
	}
	if len(polls) < 1 || polls[0] != filesBase+"/files/abc123" {
		t.Fatalf("poll calls = %v", polls)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > polling > should not poll when file is immediately ACTIVE
func TestTSPortGoogleFilesNoPollWhenActive(t *testing.T) {
	m := newFilesMock()
	filesMustUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	for _, c := range m.calls {
		u := c.req.URL.String()
		if strings.Contains(u, "files/abc123") && !strings.Contains(u, "/upload/") {
			t.Fatalf("unexpected poll call %s", u)
		}
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > polling > should throw when file state is FAILED
func TestTSPortGoogleFilesFailedState(t *testing.T) {
	m := newFilesMock()
	m.fileResource["state"] = "FAILED"
	_, err := filesUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "File processing failed") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > polling > should throw on poll timeout
func TestTSPortGoogleFilesPollTimeout(t *testing.T) {
	m := newFilesMock()
	m.fileResource["state"] = "PROCESSING"
	_, err := filesUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{"google": map[string]interface{}{"pollIntervalMs": 10, "pollTimeoutMs": 50}})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > error handling > should throw when initiation request fails
func TestTSPortGoogleFilesInitFails(t *testing.T) {
	m := newFilesMock()
	m.initStatus = 500
	_, err := filesUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "Failed to initiate resumable upload") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > error handling > should throw when no upload URL is returned
func TestTSPortGoogleFilesNoUploadURL(t *testing.T) {
	m := newFilesMock()
	m.noUploadURL = true
	_, err := filesUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "No upload URL") {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > error handling > should throw when upload request fails
func TestTSPortGoogleFilesUploadFails(t *testing.T) {
	m := newFilesMock()
	m.uploadStatus = 500
	_, err := filesUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	if err == nil || !strings.Contains(err.Error(), "Failed to upload file data") {
		t.Fatalf("err = %v", err)
	}
}

func TestTSPortGoogleFilesProviderOptions(t *testing.T) {
	// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > provider options > should accept valid provider options
	t.Run("valid", func(t *testing.T) {
		res := filesMustUpload(t, newFilesMock().files(), []byte{1}, "text/plain", map[string]interface{}{
			"google": map[string]interface{}{"displayName": "test", "pollIntervalMs": 5000, "pollTimeoutMs": 60000}})
		if res.ProviderReference["google"] == "" {
			t.Fatal("providerReference.google is empty")
		}
	})
	// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > provider options > should work without provider options
	t.Run("none", func(t *testing.T) {
		res := filesMustUpload(t, newFilesMock().files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
		if res.ProviderReference["google"] == "" {
			t.Fatal("providerReference.google is empty")
		}
	})
	// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > provider options > should pass through unknown properties via passthrough
	t.Run("passthrough", func(t *testing.T) {
		res := filesMustUpload(t, newFilesMock().files(), []byte{1}, "text/plain", map[string]interface{}{
			"google": map[string]interface{}{"customField": "custom-value"}})
		if res.ProviderReference["google"] == "" {
			t.Fatal("providerReference.google is empty")
		}
	})
}

// TS: packages/google/src/google-files.test.ts :: GoogleFiles > uploadFile > response metadata > should omit optional fields from metadata when not present
func TestTSPortGoogleFilesOmitsAbsentMetadata(t *testing.T) {
	m := newFilesMock()
	m.fileResource = map[string]interface{}{"name": "files/minimal", "mimeType": "text/plain",
		"uri": "https://generativelanguage.googleapis.com/v1beta/files/minimal", "state": "ACTIVE"}
	res := filesMustUpload(t, m.files(), []byte{1}, "application/octet-stream", map[string]interface{}{})
	meta, _ := res.ProviderMetadata["google"].(map[string]interface{})
	// TS toEqual treats displayName/sizeBytes: undefined as absent.
	want := map[string]interface{}{"name": "files/minimal", "mimeType": "text/plain", "state": "ACTIVE",
		"uri": "https://generativelanguage.googleapis.com/v1beta/files/minimal"}
	if !jsonEq(meta, want) {
		t.Fatalf("metadata = %v", meta)
	}
	for _, k := range []string{"createTime", "expirationTime", "sha256Hash"} {
		if _, ok := meta[k]; ok {
			t.Errorf("metadata has %s", k)
		}
	}
}
