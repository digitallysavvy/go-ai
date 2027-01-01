package deepseek

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const dsFileOK = `{"id":"file-api-abc123","object":"file","bytes":1024,"created_at":1700000000,"filename":"image.png","purpose":"user_data","expires_at":null}`

type dsUpload struct {
	calls  int32
	header http.Header
	fields map[string]string
	file   struct {
		name, ctype string
		size        int
	}
}

// dsFilesAPI returns a FilesAPI whose transport records the multipart upload.
func dsFilesAPI(t *testing.T, cfg Config, body string) (*FilesAPI, *dsUpload) {
	t.Helper()
	rec := &dsUpload{fields: map[string]string{}}
	cfg.APIKey = "test-api-key"
	cfg.BaseURL = "https://deepseek.example"
	cfg.HTTPClient = &http.Client{Transport: deepseekRoundTripper(func(r *http.Request) (*http.Response, error) {
		if err := r.Context().Err(); err != nil {
			return nil, err // like net/http, an already-cancelled request is never sent
		}
		atomic.AddInt32(&rec.calls, 1)
		rec.header = r.Header.Clone()
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			t.Errorf("content-type: %v", err)
		} else {
			mr := multipart.NewReader(r.Body, params["boundary"])
			for {
				part, err := mr.NextPart()
				if err != nil {
					break
				}
				b, _ := io.ReadAll(part)
				if part.FormName() == "file" {
					rec.file.name, rec.file.ctype, rec.file.size = part.FileName(), part.Header.Get("Content-Type"), len(b)
					continue
				}
				rec.fields[part.FormName()] = string(b)
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	return &FilesAPI{provider: New(cfg)}, rec
}

func dsData(b []byte) types.FileData { return types.FileData{Type: types.FileDataTypeData, Data: b} }

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should reject a response without a file id
func TestTSPortFilesRejectsMissingID(t *testing.T) {
	f, _ := dsFilesAPI(t, Config{}, `{"object":"file","bytes":1024,"created_at":1700000000,"filename":"comic-cat.png","purpose":"user_data"}`)
	_, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png"})
	if !providerutils.IsInvalidJSONResponse(err) {
		t.Fatalf("error = %v, want Invalid JSON response", err)
	}
	if !strings.Contains(err.Error(), `"id"`) {
		t.Fatalf("error %q does not name field \"id\"", err.Error())
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should omit expires_after fields when no expiry is requested
func TestTSPortFilesOmitsExpiresAfter(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileOK)
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"expires_after[anchor]", "expires_after[seconds]"} {
		if _, ok := rec.fields[k]; ok {
			t.Errorf("field %s present", k)
		}
	}
	if rec.fields["purpose"] != "user_data" {
		t.Errorf("fields = %v", rec.fields)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should pass authentication and custom headers
func TestTSPortFilesAuthAndCustomHeaders(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{Headers: map[string]string{"Custom-Header": "custom-value"}}, dsFileOK)
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	if got := rec.header.Get("Authorization"); got != "Bearer test-api-key" {
		t.Errorf("Authorization = %q", got)
	}
	if got := rec.header.Get("Custom-Header"); got != "custom-value" {
		t.Errorf("Custom-Header = %q", got)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should handle base64-encoded data
func TestTSPortFilesBase64Data(t *testing.T) {
	f, _ := dsFilesAPI(t, Config{}, dsFileOK)
	res, err := f.UploadFile(context.Background(), types.UploadFileOptions{
		Data:      types.FileData{Type: types.FileDataTypeData, DataString: base64.StdEncoding.EncodeToString([]byte("image bytes"))},
		MediaType: "image/png",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.ProviderReference) != 1 || res.ProviderReference["deepseek"] != "file-api-abc123" {
		t.Fatalf("ProviderReference = %v", res.ProviderReference)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should accept $format uploads
func TestTSPortFilesAcceptsFormats(t *testing.T) {
	rows := []struct {
		format, mediaType, filename string
		data                        []byte
	}{
		{"JPEG", "image/jpeg", "image.jpeg", []byte{0xff, 0xd8, 0xff}},
		{"PNG", "image/png", "image.png", []byte{0x89, 0x50, 0x4e, 0x47}},
		{"GIF", "image/gif", "image.gif", []byte{0x47, 0x49, 0x46}},
		{"WebP", "image/webp", "image.webp", []byte{0x52, 0x49, 0x46, 0x46, 0, 0, 0, 0, 0x57, 0x45, 0x42, 0x50}},
	}
	for _, r := range rows {
		t.Run(r.format, func(t *testing.T) {
			f, rec := dsFilesAPI(t, Config{}, dsFileOK)
			if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData(r.data), MediaType: r.mediaType, Filename: r.filename}); err != nil {
				t.Fatal(err)
			}
			if rec.calls != 1 {
				t.Fatalf("requests = %d, want 1", rec.calls)
			}
		})
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should accept the image/jpg media type alias
func TestTSPortFilesAcceptsJpgAlias(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileOK)
	res, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{0xff, 0xd8}), MediaType: "image/jpg", Filename: "image.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.file.name != "image.jpg" || rec.file.ctype != "image/jpg" {
		t.Errorf("file part = %+v", rec.file)
	}
	if res.MediaType != "image/jpg" || rec.calls != 1 {
		t.Errorf("mediaType=%q calls=%d", res.MediaType, rec.calls)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should accept supported base64-encoded file content
func TestTSPortFilesAcceptsBase64Content(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileOK)
	_, err := f.UploadFile(context.Background(), types.UploadFileOptions{
		Data:      types.FileData{Type: types.FileDataTypeData, DataString: base64.StdEncoding.EncodeToString([]byte("GIF89a"))},
		MediaType: "application/octet-stream",
	})
	if err != nil || rec.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, rec.calls)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should accept a file at the 64 MiB size limit
func TestTSPortFilesAcceptsSizeLimit(t *testing.T) {
	data := make([]byte, 64*1024*1024)
	copy(data, []byte{0x89, 0x50, 0x4e, 0x47})
	f, rec := dsFilesAPI(t, Config{}, dsFileOK)
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData(data), MediaType: "image/png", Filename: "image.png"}); err != nil {
		t.Fatal(err)
	}
	if rec.calls != 1 {
		t.Fatalf("calls = %d", rec.calls)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should accept a filename at the 512-character limit
func TestTSPortFilesAcceptsFilenameLimit(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileOK)
	name := string(bytes.Repeat([]byte("a"), 508)) + ".png"
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: name}); err != nil {
		t.Fatal(err)
	}
	if rec.calls != 1 {
		t.Fatalf("calls = %d", rec.calls)
	}
}
