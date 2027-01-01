package xai

import (
	"bytes"
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/xai/src/files/xai-files.test.ts. Go idiom: the TS
// mocked fetch is an in-memory RoundTripper that records the request.

type tsXFilesCall struct {
	Method, URL string
	Header      http.Header
	Body        []byte
	N           int
}

type tsXFilesFake struct {
	calls  []tsXFilesCall
	status int
	ctype  string
	body   string
}

func (f *tsXFilesFake) RoundTrip(r *http.Request) (*http.Response, error) {
	var b []byte
	if r.Body != nil {
		b, _ = io.ReadAll(r.Body)
	}
	f.calls = append(f.calls, tsXFilesCall{Method: r.Method, URL: r.URL.Scheme + "://" + r.URL.Host + r.URL.EscapedPath(), Header: r.Header.Clone(), Body: b})
	h := http.Header{}
	if f.ctype != "" {
		h.Set("Content-Type", f.ctype)
	}
	st := f.status
	if st == 0 {
		st = 200
	}
	return &http.Response{StatusCode: st, Header: h, Body: io.NopCloser(strings.NewReader(f.body)), Request: r}, nil
}

const tsXFilesDefault = `{"id":"file-abc123","object":"file","bytes":3,"created_at":1234567890,"filename":"upload"}`

func tsXFilesSetup(body string) (*tsXFilesFake, *FilesAPI) {
	f := &tsXFilesFake{body: body, ctype: "application/json"}
	p := New(Config{APIKey: "test-key", BaseURL: "https://api.x.ai/v1", HTTPClient: &http.Client{Transport: f}})
	return f, p.Files().(*FilesAPI)
}

type tsXPart struct {
	Name, Filename string
	Data           []byte
}

func tsXParts(t *testing.T, c tsXFilesCall) []tsXPart {
	t.Helper()
	_, params, err := mime.ParseMediaType(c.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	mr := multipart.NewReader(bytes.NewReader(c.Body), params["boundary"])
	var out []tsXPart
	for {
		p, err := mr.NextPart()
		if err != nil {
			return out
		}
		d, _ := io.ReadAll(p)
		out = append(out, tsXPart{p.FormName(), p.FileName(), d})
	}
}

func tsXPartByName(parts []tsXPart, name string) *tsXPart {
	for i := range parts {
		if parts[i].Name == name {
			return &parts[i]
		}
	}
	return nil
}

func tsXUpload(t *testing.T, api *FilesAPI, data []byte, o func(*types.UploadFileOptions)) (*types.UploadFileResult, error) {
	t.Helper()
	opts := types.UploadFileOptions{Data: types.FileData{Type: types.FileDataTypeData, Data: data}, MediaType: "application/octet-stream"}
	if o != nil {
		o(&opts)
	}
	return api.UploadFile(context.Background(), opts)
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should send a multipart POST to /v1/files
func TestTSPortXAIFilesUploadSendsMultipartPOST(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	if _, err := tsXUpload(t, api, []byte{1, 2, 3}, nil); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 || f.calls[0].URL != "https://api.x.ai/v1/files" || f.calls[0].Method != "POST" {
		t.Fatalf("calls = %+v", f.calls)
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "file"); p == nil || !bytes.Equal(p.Data, []byte{1, 2, 3}) {
		t.Errorf("file part = %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should return providerReference with xai key set to id
func TestTSPortXAIFilesUploadProviderReference(t *testing.T) {
	_, api := tsXFilesSetup(`{"id":"file-xyz789","object":"file","bytes":3,"created_at":1234567890,"filename":"upload"}`)
	res, err := tsXUpload(t, api, []byte{1, 2, 3}, nil)
	if err != nil || !reflect.DeepEqual(res.ProviderReference, types.ProviderReference{"xai": "file-xyz789"}) {
		t.Fatalf("ref = %+v, %v", res, err)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should include providerMetadata with response data
func TestTSPortXAIFilesUploadProviderMetadata(t *testing.T) {
	_, api := tsXFilesSetup(`{"id":"file-abc123","object":"file","bytes":512,"created_at":1700000000,"filename":"data.csv"}`)
	res, err := tsXUpload(t, api, []byte{1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	xm, _ := res.ProviderMetadata["xai"].(map[string]interface{})
	if len(res.ProviderMetadata) != 1 || len(xm) != 3 || xm["filename"] != "data.csv" || jsonNum(xm["bytes"]) != 512 || jsonNum(xm["createdAt"]) != 1700000000 {
		t.Errorf("metadata = %#v", res.ProviderMetadata)
	}
}

func jsonNum(v interface{}) float64 {
	switch n := v.(type) {
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return -1
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should pass custom filename when provided
func TestTSPortXAIFilesUploadCustomFilename(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	if _, err := tsXUpload(t, api, []byte{1, 2, 3}, func(o *types.UploadFileOptions) { o.Filename = "custom-name.pdf" }); err != nil {
		t.Fatal(err)
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "file"); p == nil || p.Filename != "custom-name.pdf" {
		t.Errorf("file part = %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should use default filename "blob" when not provided
func TestTSPortXAIFilesUploadDefaultFilename(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	if _, err := tsXUpload(t, api, []byte{1, 2, 3}, nil); err != nil {
		t.Fatal(err)
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "file"); p == nil || p.Filename != "blob" {
		t.Errorf("file part = %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should pass teamId as team_id when provided
func TestTSPortXAIFilesUploadTeamID(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	_, err := tsXUpload(t, api, []byte{1}, func(o *types.UploadFileOptions) {
		o.ProviderOptions = map[string]interface{}{"xai": map[string]interface{}{"teamId": "team-123"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "team_id"); p == nil || string(p.Data) != "team-123" {
		t.Errorf("team_id = %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should not include team_id when not provided
func TestTSPortXAIFilesUploadOmitsTeamID(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	if _, err := tsXUpload(t, api, []byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "team_id"); p != nil {
		t.Errorf("team_id present: %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should convert base64 string data to bytes
func TestTSPortXAIFilesUploadBase64Data(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	_, err := api.UploadFile(context.Background(), types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeData, DataString: "dGVzdA=="}, MediaType: "application/octet-stream"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %d", len(f.calls))
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "file"); p == nil || !bytes.Equal(p.Data, []byte{116, 101, 115, 116}) {
		t.Errorf("file part = %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should omit null response fields from providerMetadata
func TestTSPortXAIFilesUploadOmitsNullResponseFields(t *testing.T) {
	_, api := tsXFilesSetup(`{"id":"file-abc123","object":"file","bytes":null,"created_at":null,"filename":null}`)
	res, err := tsXUpload(t, api, []byte{1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	xm, ok := res.ProviderMetadata["xai"].(map[string]interface{})
	if !ok || len(xm) != 0 || len(res.ProviderMetadata) != 1 {
		t.Errorf("metadata = %#v, want {xai: {}}", res.ProviderMetadata)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should return empty warnings array
func TestTSPortXAIFilesUploadEmptyWarnings(t *testing.T) {
	_, api := tsXFilesSetup(tsXFilesDefault)
	res, err := tsXUpload(t, api, []byte{1}, nil)
	if err != nil || res.Warnings == nil || len(res.Warnings) != 0 {
		t.Fatalf("warnings = %#v, %v", res.Warnings, err)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should have specificationVersion v4
func TestTSPortXAIFilesSpecificationVersion(t *testing.T) {
	_, api := tsXFilesSetup(tsXFilesDefault)
	if got := api.SpecificationVersion(); got != "v4" {
		t.Errorf("SpecificationVersion() = %q", got)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should have the correct provider name
func TestTSPortXAIFilesProviderName(t *testing.T) {
	_, api := tsXFilesSetup(tsXFilesDefault)
	if got := api.Provider(); got != "xai.files" {
		t.Errorf("Provider() = %q", got)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should append expires_after before the file part
func TestTSPortXAIFilesUploadExpiresAfterBeforeFile(t *testing.T) {
	f, api := func() (*tsXFilesFake, *FilesAPI) {
		f := &tsXFilesFake{body: `{"id":"file-abc123","object":"file","bytes":3,"created_at":1234567890,"filename":"upload","expires_at":1234740690}`, ctype: "application/json"}
		p := New(Config{APIKey: "test-key", BaseURL: "https://api.x.ai/v1", HTTPClient: &http.Client{Transport: f}})
		return f, p.Files().(*FilesAPI)
	}()
	res, err := tsXUpload(t, api, []byte{1, 2, 3}, func(o *types.UploadFileOptions) {
		o.ProviderOptions = map[string]interface{}{"xai": map[string]interface{}{"expiresAfter": 172800}}
	})
	if err != nil {
		t.Fatal(err)
	}
	parts := tsXParts(t, f.calls[0])
	var names []string
	for _, p := range parts {
		names = append(names, p.Name)
	}
	if !reflect.DeepEqual(names, []string{"expires_after", "file"}) {
		t.Errorf("part order = %v", names)
	}
	if p := tsXPartByName(parts, "expires_after"); p == nil || string(p.Data) != "172800" {
		t.Errorf("expires_after = %+v", p)
	}
	xm, _ := res.ProviderMetadata["xai"].(map[string]interface{})
	if jsonNum(xm["expiresAt"]) != 1234740690 {
		t.Errorf("metadata = %#v", xm)
	}
	if res.ExpiresAt == nil || !res.ExpiresAt.Equal(time.Unix(1234740690, 0)) {
		t.Errorf("ExpiresAt = %v", res.ExpiresAt)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile > should omit expires_after when not requested
func TestTSPortXAIFilesUploadOmitsExpiresAfter(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	if _, err := tsXUpload(t, api, []byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	if p := tsXPartByName(tsXParts(t, f.calls[0]), "expires_after"); p != nil {
		t.Errorf("expires_after present: %+v", p)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile (stream data) > should stream multipart uploads with fields preceding the file part
func TestTSPortXAIFilesUploadStreamFieldsPrecedeFile(t *testing.T) {
	f, api := tsXFilesSetup(`{"id":"file-stream1","object":"file","bytes":3,"created_at":1234567890,"filename":"upload"}`)
	res, err := api.UploadFile(context.Background(), types.UploadFileOptions{
		Data:      types.FileData{Type: types.FileDataTypeStream, Stream: io.MultiReader(strings.NewReader("{\"a\":1}\n"), strings.NewReader("{\"b\":2}\n"))},
		MediaType: "application/jsonl", Filename: "batch.jsonl",
		ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{"expiresAfter": 172800, "teamId": "team-1"}},
	})
	if err != nil || res.ProviderReference["xai"] != "file-stream1" {
		t.Fatalf("res = %+v, %v", res, err)
	}
	c := f.calls[0]
	if c.URL != "https://api.x.ai/v1/files" || c.Method != "POST" || !strings.HasPrefix(c.Header.Get("Content-Type"), "multipart/form-data; boundary=") {
		t.Errorf("call = %s %s %s", c.Method, c.URL, c.Header.Get("Content-Type"))
	}
	parts := tsXParts(t, c)
	var names []string
	for _, p := range parts {
		names = append(names, p.Name)
	}
	if !reflect.DeepEqual(names, []string{"expires_after", "team_id", "file"}) {
		t.Errorf("part order = %v", names)
	}
	if p := tsXPartByName(parts, "expires_after"); string(p.Data) != "172800" {
		t.Errorf("expires_after = %q", p.Data)
	}
	if p := tsXPartByName(parts, "team_id"); string(p.Data) != "team-1" {
		t.Errorf("team_id = %q", p.Data)
	}
	if p := tsXPartByName(parts, "file"); p.Filename != "batch.jsonl" || string(p.Data) != "{\"a\":1}\n{\"b\":2}\n" {
		t.Errorf("file = %+v", p)
	}
}

type tsXCancelReader struct {
	io.Reader
	closed bool
}

func (c *tsXCancelReader) Close() error { c.closed = true; return nil }

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile (expiresAfter validation) > should cancel stream data when expiresAfter is invalid
func TestTSPortXAIFilesCancelsStreamOnInvalidExpiresAfter(t *testing.T) {
	f, api := tsXFilesSetup(tsXFilesDefault)
	s := &tsXCancelReader{Reader: strings.NewReader("x")}
	_, err := api.UploadFile(context.Background(), types.UploadFileOptions{
		Data: types.FileData{Type: types.FileDataTypeStream, Stream: s}, MediaType: "application/jsonl",
		ProviderOptions: map[string]interface{}{"xai": map[string]interface{}{"expiresAfter": 100}},
	})
	if err == nil || !s.closed || len(f.calls) != 0 {
		t.Fatalf("err = %v, closed = %v, calls = %d", err, s.closed, len(f.calls))
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > uploadFile (expiresAfter validation) > should reject invalid expiresAfter %j without a fetch call
func TestTSPortXAIFilesRejectsInvalidExpiresAfter(t *testing.T) {
	// 0.5 and 3599.5 are non-integers; Go passes them as the float the caller wrote.
	for _, v := range []interface{}{100, 0.5, 3599.5, 2592001} {
		f, api := tsXFilesSetup(tsXFilesDefault)
		_, err := tsXUpload(t, api, []byte{1}, func(o *types.UploadFileOptions) {
			o.ProviderOptions = map[string]interface{}{"xai": map[string]interface{}{"expiresAfter": v}}
		})
		if err == nil || len(f.calls) != 0 {
			t.Errorf("expiresAfter %v: err = %v, calls = %d", v, err, len(f.calls))
		}
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > getFileMetadata > should retrieve file metadata via GET
func TestTSPortXAIFilesGetFileMetadata(t *testing.T) {
	f, api := tsXFilesSetup(`{"id":"file-abc123","object":"file","bytes":1024,"created_at":1700000000,"expires_at":1700172800,"filename":"test.jsonl"}`)
	res, err := api.GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: types.ProviderReference{"xai": "file-abc123"}})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls[0].URL != "https://api.x.ai/v1/files/file-abc123" || f.calls[0].Method != "GET" {
		t.Errorf("call = %+v", f.calls[0])
	}
	if res.ProviderReference["xai"] != "file-abc123" || res.ByteSize == nil || *res.ByteSize != 1024 ||
		res.CreatedAt == nil || !res.CreatedAt.Equal(time.Unix(1700000000, 0)) || res.ExpiresAt == nil || !res.ExpiresAt.Equal(time.Unix(1700172800, 0)) {
		t.Errorf("res = %+v", res)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > getFileMetadata > should reject a blank xai file id (%j)
func TestTSPortXAIFilesRejectsBlankFileID(t *testing.T) {
	for _, id := range []string{"", "   "} {
		_, api := tsXFilesSetup(tsXFilesDefault)
		_, err := api.GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: types.ProviderReference{"xai": id}})
		if err == nil || !strings.Contains(err.Error(), "file reference is missing an 'xai' file id.") {
			t.Errorf("id %q: err = %v", id, err)
		}
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > getFileMetadata > should encode a dot-segment file id (%j) so it cannot retarget the path
func TestTSPortXAIFilesEncodesDotSegmentFileID(t *testing.T) {
	for id, want := range map[string]string{".": "https://api.x.ai/v1/files/%252E", "..": "https://api.x.ai/v1/files/%252E%252E"} {
		f, api := tsXFilesSetup(tsXFilesDefault)
		if _, err := api.GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: types.ProviderReference{"xai": id}}); err != nil {
			t.Fatal(err)
		}
		if f.calls[0].URL != want {
			t.Errorf("id %q: url = %q, want %q", id, f.calls[0].URL, want)
		}
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > getFileMetadata > should reject a reference without an xai file id
func TestTSPortXAIFilesRejectsReferenceWithoutXAIID(t *testing.T) {
	_, api := tsXFilesSetup(tsXFilesDefault)
	_, err := api.GetFileMetadata(context.Background(), provider.FileMetadataOptions{File: types.ProviderReference{"openai": "file-abc123"}})
	if err == nil || !strings.Contains(err.Error(), "file reference is missing an 'xai' file id.") {
		t.Errorf("err = %v", err)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > downloadFile > should download file content as a stream
func TestTSPortXAIFilesDownloadsContentAsStream(t *testing.T) {
	f, api := tsXFilesSetup("{\"result\":\"ok\"}\n")
	f.ctype = "application/octet-stream"
	res, err := api.DownloadFile(context.Background(), provider.DownloadFileOptions{File: types.ProviderReference{"xai": "file-abc123"}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Content)
	if f.calls[0].URL != "https://api.x.ai/v1/files/file-abc123/content" || f.calls[0].Method != "GET" || string(b) != "{\"result\":\"ok\"}\n" {
		t.Errorf("call = %+v, body = %q", f.calls[0], b)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > downloadFile > should expose the response content type as mediaType (parameters stripped)
func TestTSPortXAIFilesDownloadMediaTypeStripsParameters(t *testing.T) {
	f, api := tsXFilesSetup("{\"result\":\"ok\"}\n")
	f.ctype = "application/jsonl; charset=utf-8"
	res, err := api.DownloadFile(context.Background(), provider.DownloadFileOptions{File: types.ProviderReference{"xai": "file-abc123"}})
	if err != nil || res.MediaType != "application/jsonl" {
		t.Fatalf("mediaType = %q, %v", res.MediaType, err)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > downloadFile > should omit mediaType when the response has no content type
func TestTSPortXAIFilesDownloadOmitsMediaType(t *testing.T) {
	f, api := tsXFilesSetup("bytes")
	f.ctype = ""
	res, err := api.DownloadFile(context.Background(), provider.DownloadFileOptions{File: types.ProviderReference{"xai": "file-abc123"}})
	// Go idiom: undefined is the empty string.
	if err != nil || res.MediaType != "" {
		t.Fatalf("mediaType = %q, %v", res.MediaType, err)
	}
}

// TS: packages/xai/src/files/xai-files.test.ts :: XaiFiles > deleteFile > should delete a file via DELETE
func TestTSPortXAIFilesDeletesFile(t *testing.T) {
	f, api := tsXFilesSetup(`{"id":"file-abc123","object":"file","deleted":true}`)
	res, err := api.DeleteFile(context.Background(), provider.DeleteFileOptions{File: types.ProviderReference{"xai": "file-abc123"}})
	if err != nil {
		t.Fatal(err)
	}
	if f.calls[0].URL != "https://api.x.ai/v1/files/file-abc123" || f.calls[0].Method != "DELETE" || !res.Deleted || res.ProviderReference["xai"] != "file-abc123" {
		t.Errorf("call = %+v, res = %+v", f.calls[0], res)
	}
}
