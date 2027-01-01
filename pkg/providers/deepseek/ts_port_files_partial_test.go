package deepseek

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const dsFileComic = `{"id":"file-api-abc123","object":"file","bytes":1024,"created_at":1700000000,"filename":"comic-cat.png","purpose":"user_data","expires_at":null}`

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should upload an image with the user_data purpose
func TestTSPortFilesUploadImageUserData(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileComic)
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: "comic-cat.png"}); err != nil {
		t.Fatal(err)
	}
	if rec.fields["purpose"] != "user_data" || rec.file.name != "comic-cat.png" || rec.file.size != 3 || rec.file.ctype != "image/png" {
		t.Fatalf("fields = %v, file = %+v", rec.fields, rec.file)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should thread per-call headers and abortSignal
func TestTSPortFilesCallHeadersAndAbort(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileComic)
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: "comic-cat.png", Headers: map[string]string{"x-request-id": "req-1"}}); err != nil {
		t.Fatal(err)
	}
	if got := rec.header.Get("x-request-id"); got != "req-1" {
		t.Fatalf("x-request-id = %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.UploadFile(ctx, types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: "comic-cat.png"}); err == nil {
		t.Fatal("expected an error for a cancelled context")
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should return a DeepSeek provider reference and response metadata
func TestTSPortFilesReferenceAndMetadata(t *testing.T) {
	f, _ := dsFilesAPI(t, Config{}, `{"id":"file-api-xyz789","object":"file","bytes":1024,"created_at":1700000000,"filename":"comic-cat.png","purpose":"user_data","expires_at":1700003600}`)
	res, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: "comic-cat.png"})
	if err != nil {
		t.Fatal(err)
	}
	wantMeta := map[string]interface{}{"deepseek": map[string]interface{}{
		"object": "file", "filename": "comic-cat.png", "purpose": "user_data",
		"bytes": int64(1024), "createdAt": int64(1700000000), "expiresAt": int64(1700003600),
	}}
	if len(res.Warnings) != 0 || res.Warnings == nil || res.ProviderReference["deepseek"] != "file-api-xyz789" || len(res.ProviderReference) != 1 ||
		res.Filename != "comic-cat.png" || res.MediaType != "image/png" || !reflect.DeepEqual(res.ProviderMetadata, wantMeta) {
		t.Fatalf("result = %#v", res)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should tolerate $name optional response metadata and fall back to the request filename
func TestTSPortFilesToleratesOptionalMetadata(t *testing.T) {
	for name, body := range map[string]string{
		"omitted": `{"id":"file-api-incomplete"}`,
		"null":    `{"id":"file-api-incomplete","object":null,"bytes":null,"created_at":null,"filename":null,"purpose":null,"expires_at":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := dsFilesAPI(t, Config{}, body)
			res, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: "request-filename.png"})
			if err != nil {
				t.Fatal(err)
			}
			meta, _ := res.ProviderMetadata["deepseek"].(map[string]interface{})
			if res.Warnings == nil || len(res.Warnings) != 0 || len(res.ProviderReference) != 1 || res.ProviderReference["deepseek"] != "file-api-incomplete" ||
				res.Filename != "request-filename.png" || res.MediaType != "image/png" || meta == nil || len(meta) != 0 || len(res.ProviderMetadata) != 1 {
				t.Fatalf("result = %#v", res)
			}
		})
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should reject an invalid %s response field
func TestTSPortFilesRejectsInvalidResponseField(t *testing.T) {
	for _, tc := range []struct {
		field string
		value string
	}{
		{"object", `"document"`}, {"purpose", `"assistants"`}, {"bytes", `-1`}, {"bytes", `1.5`},
		{"created_at", `-1`}, {"created_at", `1.5`}, {"expires_at", `-1`}, {"expires_at", `1.5`}, {"filename", `123`},
	} {
		t.Run(tc.field+"="+tc.value, func(t *testing.T) {
			vals := map[string]string{"id": `"file-api-invalid"`, "object": `"file"`, "bytes": `1024`, "created_at": `1700000000`, "filename": `"comic-cat.png"`, "purpose": `"user_data"`}
			vals[tc.field] = tc.value
			var parts []string
			for k, v := range vals {
				parts = append(parts, fmt.Sprintf("%q:%s", k, v))
			}
			f, _ := dsFilesAPI(t, Config{}, "{"+strings.Join(parts, ",")+"}")
			_, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png"})
			if !providerutils.IsInvalidJSONResponse(err) {
				t.Fatalf("error = %v, want Invalid JSON response", err)
			}
			if !strings.Contains(err.Error(), `"`+tc.field+`"`) {
				t.Fatalf("error %q does not name field %q", err.Error(), tc.field)
			}
		})
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should pass expires_after as bracketed multipart fields
func TestTSPortFilesExpiresAfterBracketed(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileComic)
	_, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png",
		ProviderOptions: map[string]interface{}{"deepseek": map[string]interface{}{"expiresAfter": 3600}}})
	if err != nil {
		t.Fatal(err)
	}
	if rec.fields["expires_after[anchor]"] != "created_at" || rec.fields["expires_after[seconds]"] != "3600" {
		t.Fatalf("fields = %v", rec.fields)
	}
	if _, ok := rec.fields["expires_after"]; ok {
		t.Fatal("plain expires_after field present")
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should reject an expiry outside the supported range
func TestTSPortFilesExpiryOutOfRange(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileComic)
	_, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png",
		ProviderOptions: map[string]interface{}{"deepseek": map[string]interface{}{"expiresAfter": 3599}}})
	if err == nil || rec.calls != 0 {
		t.Fatalf("err = %v, calls = %d", err, rec.calls)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should accept a supported filename when the media type is generic
func TestTSPortFilesGenericMediaTypeUpperCaseExtension(t *testing.T) {
	f, rec := dsFilesAPI(t, Config{}, dsFileOK)
	if _, err := f.UploadFile(context.Background(), types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "application/octet-stream", Filename: "image.PNG"}); err != nil {
		t.Fatal(err)
	}
	if rec.calls != 1 {
		t.Fatalf("calls = %d", rec.calls)
	}
}

// TS: packages/deepseek/src/files/deepseek-files.test.ts :: DeepSeek Files - uploadFile > should reject $name without making a fetch call
func TestTSPortFilesRejectsInvalidUploads(t *testing.T) {
	for _, tc := range []struct {
		name     string
		opts     types.UploadFileOptions
		argument string
		message  string
	}{
		{"unsupported media type", types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "text/plain", Filename: "notes.txt"}, "mediaType", `Received unsupported media type "text/plain".`},
		{"unsupported detected file content", types.UploadFileOptions{Data: dsData([]byte{0x25, 0x50, 0x44, 0x46}), MediaType: "image/png", Filename: "image.png"}, "data", `Detected unsupported file content type "application/pdf".`},
		{"file larger than 64 MiB", types.UploadFileOptions{Data: dsData(make([]byte, 64*1024*1024+1)), MediaType: "image/png", Filename: "image.png"}, "data", "Received 67,108,865 bytes."},
		{"filename longer than 512 characters", types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "image/png", Filename: strings.Repeat("a", 509) + ".png"}, "filename", "Received 513 characters."},
		{"undetectable content without a supported filename", types.UploadFileOptions{Data: dsData([]byte{1, 2, 3}), MediaType: "application/octet-stream"}, "mediaType", "Provide a supported media type or a filename ending in .jpg, .jpeg, .png, .gif, or .webp."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, rec := dsFilesAPI(t, Config{}, dsFileOK)
			_, err := f.UploadFile(context.Background(), tc.opts)
			var ia *providererrors.InvalidArgumentError
			if !errors.As(err, &ia) || ia.Field != tc.argument || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("err = %#v", err)
			}
			if rec.calls != 0 {
				t.Fatal("a request was sent")
			}
		})
	}
}
