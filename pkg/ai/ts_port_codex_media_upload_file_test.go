package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexFileUploadFunc func(context.Context, types.UploadFileOptions) (*types.UploadFileResult, error)

func (f codexFileUploadFunc) UploadFile(ctx context.Context, opts types.UploadFileOptions) (*types.UploadFileResult, error) {
	return f(ctx, opts)
}

type codexFilesProvider struct {
	*testutil.MockProvider
	files func() provider.FilesAPI
}

func (p codexFilesProvider) Files() provider.FilesAPI { return p.files() }

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should throw when ProviderV4 has no files() method
func TestTSPortCodexMedia2UploadFileUnsupportedProvider(t *testing.T) {
	result, err := UploadFile(t.Context(), UploadFileOptions{API: &testutil.MockProvider{}, Data: types.FileData{Type: "data", Data: []byte{1}}})
	const message = "the provider does not support file uploads. Make sure it exposes a Files() method"
	if result != nil || !errors.Is(err, ErrFilesAPINotSupported) || err.Error() != message {
		t.Fatalf("result = %#v, error = %v, want ErrFilesAPINotSupported with text %q", result, err, message)
	}
}

func codexUploadFileResult() *types.UploadFileResult {
	return &types.UploadFileResult{
		ProviderReference: map[string]string{"mock-provider": "file-abc123"},
		ProviderMetadata:  map[string]interface{}{"mock-provider": map[string]interface{}{"size": 1024}},
		Warnings:          []types.Warning{},
	}
}

func TestTSPortCodexMedia2UploadFileOptions(t *testing.T) {
	data := types.FileData{Type: "data", Data: []byte{1}}
	stream := &closeTracker{Reader: strings.NewReader("")}
	pm := map[string]interface{}{"mock-provider": map[string]interface{}{"purpose": "assistants"}}
	for _, tc := range []struct {
		name                string
		data                types.FileData
		mediaType, filename string
		options             map[string]interface{}
		checkResult         bool
	}{
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should pass tagged data through to files.uploadFile
		{"TaggedBytes", types.FileData{Type: "data", Data: []byte{1, 2, 3}}, "application/octet-stream", "", nil, true},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should pass tagged base64 string data through to files.uploadFile
		{"TaggedBase64", types.FileData{Type: "data", DataString: "dGVzdA=="}, "text/plain", "", nil, false},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should default mediaType to text/plain for tagged text data
		{"Text", types.FileData{Type: "text", Text: "hello world"}, "text/plain", "", nil, false},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should default mediaType to application/octet-stream for stream data
		{"Stream", types.FileData{Type: "stream", Stream: stream}, "application/octet-stream", "", nil, false},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should forward providerOptions to files.uploadFile
		{"ProviderOptions", data, "application/octet-stream", "", pm, false},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should pass undefined providerOptions when not provided
		{"ProviderOptionsUnset", data, "application/octet-stream", "", nil, false},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should pass filename through to files.uploadFile
		{"Filename", data, "application/octet-stream", "test.pdf", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &mockUploadFilesAPI{res: codexUploadFileResult()}
			result, err := UploadFile(t.Context(), UploadFileOptions{API: api, Data: tc.data, Filename: tc.filename, ProviderOptions: tc.options})
			if err != nil {
				t.Fatal(err)
			}
			want := types.UploadFileOptions{Data: tc.data, MediaType: tc.mediaType, Filename: tc.filename, ProviderOptions: tc.options}
			if !reflect.DeepEqual(api.last, want) {
				t.Fatalf("call = %#v, want %#v", api.last, want)
			}
			if tc.checkResult && !reflect.DeepEqual(result, codexUploadFileResult()) {
				t.Fatalf("result = %#v, want original reference, metadata and empty warnings", result)
			}
		})
	}
}

func TestTSPortCodexMedia2UploadFileFailedStream(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		api           interface{}
	}{
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should cancel stream data when the api has no files() method
		{"NoFiles", "does not support file uploads", &testutil.MockProvider{}},
		// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should cancel stream data when the provider upload rejects
		{"Rejected", "validation failed", &mockUploadFilesAPI{err: errors.New("validation failed")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stream := &closeTracker{Reader: strings.NewReader("")}
			_, err := UploadFile(t.Context(), UploadFileOptions{API: tc.api, Data: types.FileData{Type: "stream", Stream: stream}})
			if err == nil || !strings.Contains(err.Error(), tc.message) || !stream.closed {
				t.Fatalf("error = %v, want %q, stream closed = %t", err, tc.message, stream.closed)
			}
		})
	}
}

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should forward abortSignal and headers to files.uploadFile
func TestTSPortCodexMedia2UploadFileContextAndHeaders(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	headers := map[string]string{"x-request-id": "req-1"}
	var gotCtx context.Context
	var gotHeaders map[string]string
	api := codexFileUploadFunc(func(ctx context.Context, opts types.UploadFileOptions) (*types.UploadFileResult, error) {
		gotCtx, gotHeaders = ctx, opts.Headers
		return codexUploadFileResult(), nil
	})
	_, err := UploadFile(ctx, UploadFileOptions{API: api, Data: types.FileData{Type: "data", Data: []byte{1, 2, 3}}, Headers: headers})
	if err != nil || gotCtx != ctx || !reflect.DeepEqual(gotHeaders, headers) {
		t.Fatalf("headers = %v, same context = %t, error = %v", gotHeaders, gotCtx == ctx, err)
	}
}

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should pass byteSize/createdAt/expiresAt through from the provider result
func TestTSPortCodexMedia2UploadFileLifetime(t *testing.T) {
	raw := codexUploadFileResult()
	size := int64(2048)
	created, expires := time.Unix(1700000000, 0), time.Unix(1700172800, 0)
	raw.ByteSize, raw.CreatedAt, raw.ExpiresAt = &size, &created, &expires
	result, err := UploadFile(t.Context(), UploadFileOptions{API: &mockUploadFilesAPI{res: raw}, Data: types.FileData{Type: "data", Data: []byte{1, 2, 3}}})
	if err != nil || result.ByteSize == nil || *result.ByteSize != 2048 || result.CreatedAt == nil || !result.CreatedAt.Equal(created) || result.ExpiresAt == nil || !result.ExpiresAt.Equal(expires) {
		t.Fatalf("result = %#v, error = %v, want 2048 bytes and both original dates", result, err)
	}
}

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should pass warnings from provider result
func TestTSPortCodexMedia2UploadFileWarnings(t *testing.T) {
	warnings := []types.Warning{{Type: "unsupported", Feature: "filename"}}
	raw := &types.UploadFileResult{ProviderReference: map[string]string{"mock-provider": "file-abc"}, Warnings: warnings}
	result, err := UploadFile(t.Context(), UploadFileOptions{API: &mockUploadFilesAPI{res: raw}, Data: types.FileData{Type: "data", Data: []byte{1}}, Filename: "test.pdf"})
	if err != nil || !reflect.DeepEqual(result.Warnings, warnings) {
		t.Fatalf("result = %#v, want warnings %#v, error = %v", result, warnings, err)
	}
}

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should resolve FilesV4 from ProviderV4 with files() method
func TestTSPortCodexMedia2UploadFileProvider(t *testing.T) {
	calls := 0
	files := &mockUploadFilesAPI{res: codexUploadFileResult()}
	api := codexFilesProvider{MockProvider: &testutil.MockProvider{}, files: func() provider.FilesAPI { calls++; return files }}
	_, err := UploadFile(t.Context(), UploadFileOptions{API: api, Data: types.FileData{Type: "data", Data: []byte{1}}})
	if err != nil || calls != 1 || !reflect.DeepEqual(files.last.Data.Data, []byte{1}) {
		t.Fatalf("resolver calls = %d, upload = %#v, error = %v", calls, files.last, err)
	}
}

// TS: packages/ai/src/upload-file/upload-file.test.ts :: uploadFile > should return result without providerMetadata when not provided
func TestTSPortCodexMedia2UploadFileNoMetadata(t *testing.T) {
	ref := types.ProviderReference{"mock-provider": "file-xyz"}
	raw := &types.UploadFileResult{ProviderReference: ref, Warnings: []types.Warning{}}
	result, err := UploadFile(t.Context(), UploadFileOptions{API: &mockUploadFilesAPI{res: raw}, Data: types.FileData{Type: "data", Data: []byte{1}}})
	if err != nil || !reflect.DeepEqual(result.ProviderReference, ref) || result.ProviderMetadata != nil {
		t.Fatalf("result = %#v, want original reference and no metadata, error = %v", result, err)
	}
}
