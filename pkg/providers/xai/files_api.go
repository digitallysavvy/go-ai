package xai

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"io"
	"math"
	stdhttp "net/http"
	"strconv"
	"strings"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/textdecode"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// FilesAPI implements provider.FilesAPI (plus the optional
// FileMetadataGetter/FileDownloader/FileDeleter capabilities) for xAI's
// `/files` endpoint. Mirrors TypeScript's XaiFiles
// (packages/xai/src/files/xai-files.ts).
type FilesAPI struct {
	provider *Provider
}

func (f *FilesAPI) SpecificationVersion() string {
	return "v4"
}

func (f *FilesAPI) Provider() string {
	return "xai.files"
}

// xaiFilesOptions mirrors TS xaiFilesOptionsSchema's behaviorally-relevant
// fields (teamId, expiresAfter). `filePath` is accepted by the TS schema but
// unused by XaiFiles' request logic, so it is omitted here.
type xaiFilesOptions struct {
	TeamID       *string `json:"teamId,omitempty"`
	ExpiresAfter *int    `json:"expiresAfter,omitempty"`
}

func extractXAIFilesOptions(providerOptions map[string]interface{}) (xaiFilesOptions, error) {
	var opts xaiFilesOptions
	raw, ok := providerOptions["xai"]
	if !ok || raw == nil {
		return opts, nil
	}
	// TS z.looseObject({teamId, filePath: z.string().optional(),
	// expiresAfter: z.number().int()...optional()}): a present null or a
	// non-string filePath is invalid.
	if m, ok := raw.(map[string]interface{}); ok {
		for _, k := range []string{"teamId", "filePath", "expiresAfter"} {
			if v, present := m[k]; present && v == nil {
				return opts, invalidXAIProviderOptions(fmt.Errorf("invalid input: %s is null", k))
			}
		}
		if v, present := m["filePath"]; present {
			if _, ok := v.(string); !ok {
				return opts, invalidXAIProviderOptions(fmt.Errorf("invalid input: expected string at filePath"))
			}
		}
	}
	b, err := jsonstr.StdMarshalOmittingUnsupported(raw) // caller options: a non-finite number is invalid (zod), not null
	if err != nil {
		return opts, invalidXAIProviderOptions(err)
	}
	if err := unmarshalExactKeys(b, &opts); err != nil {
		return opts, invalidXAIProviderOptions(err)
	}
	if opts.ExpiresAfter != nil && (*opts.ExpiresAfter < 3600 || *opts.ExpiresAfter > 2_592_000) {
		return opts, invalidXAIProviderOptions(fmt.Errorf("expiresAfter must be between 3600 and 2592000"))
	}
	return opts, nil
}

// UploadFile uploads a file to xAI's Files API (`POST /files`). Both inline
// data and streaming data (types.FileDataTypeStream) are supported;
// streaming uploads are sent via a streaming multipart body so the whole
// file is never buffered in memory, mirroring TypeScript's
// postMultipartStreamToApi path for `{ type: 'stream' }` data in
// XaiFiles#uploadFile.
func (f *FilesAPI) UploadFile(ctx context.Context, opts types.UploadFileOptions) (*types.UploadFileResult, error) {
	// Release the caller's stream on any failure path below, mirroring TS's
	// `data.stream.cancel(error)` guarantee.
	succeeded := false
	defer func() {
		if !succeeded {
			closeXAIStreamOnError(opts.Data)
		}
	}()

	xaiOpts, err := extractXAIFilesOptions(opts.ProviderOptions)
	if err != nil {
		return nil, err
	}

	// TS resolves the headers (the API key) before it converts the file data.
	client, err := f.provider.resolvedClient(ctx)
	if err != nil {
		return nil, err
	}

	// xAI rejects uploads where expires_after (or team_id) arrives after the
	// file part, so all fields precede the file, mirroring TS's FormData
	// append order / MultipartStreamPart ordering.
	var parts []internalhttp.MultipartStreamPart
	if xaiOpts.ExpiresAfter != nil {
		parts = append(parts, internalhttp.MultipartStreamPart{Name: "expires_after", Value: strconv.Itoa(*xaiOpts.ExpiresAfter)})
	}
	if xaiOpts.TeamID != nil {
		parts = append(parts, internalhttp.MultipartStreamPart{Name: "team_id", Value: *xaiOpts.TeamID})
	}

	mediaType := opts.MediaType
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}

	var content io.Reader
	if opts.Data.Type == types.FileDataTypeStream {
		content = opts.Data.Stream
	} else {
		fileBytes, ferr := inlineFileBytes(opts.Data)
		if ferr != nil {
			return nil, ferr
		}
		content = bytes.NewReader(fileBytes)
	}
	parts = append(parts, internalhttp.MultipartStreamPart{
		IsFile: true, Name: "file", Filename: chooseFilename(opts.Filename), MediaType: mediaType, Content: content,
		// TS sends inline bytes as a FormData Blob (postFormDataToApi).
		FormData: opts.Data.Type != types.FileDataTypeStream,
	})

	body, contentType, err := internalhttp.NewMultipartStreamBody(parts)
	if err != nil {
		return nil, err
	}
	defer body.Close() //nolint:errcheck

	resp, err := client.Do(ctx, internalhttp.Request{
		Method: stdhttp.MethodPost,
		Path:   "/files",
		Body:   body,
		Headers: internalhttp.MergeHeaders(opts.Headers, map[string]string{
			"Content-Type": contentType,
		}),
	})
	if err != nil {
		return nil, internalhttp.UnwrapFetchRejection(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { // TS !response.ok
		return nil, newXAIProviderErrorFrom(f.Provider(), resp.StatusError(resp.Body))
	}

	resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	if err := providerutils.MediaResponseValidator(f.Provider(), providerutils.SchemaXAIFile)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}
	var out xaiFileResponse
	if err := providerutils.UnmarshalChunk(resp.Body, &out); err != nil {
		return nil, err
	}

	// TS `response.filename ?? filename`, reported when truthy.
	filename := opts.Filename
	if out.Filename != nil {
		filename = *out.Filename
	}

	succeeded = true
	return &types.UploadFileResult{
		ProviderReference: types.ProviderReference{"xai": out.ID},
		MediaType:         opts.MediaType,
		Filename:          filename,
		ByteSize:          xaiByteSize(out.Bytes),
		CreatedAt:         xaiUnixSecondsToTime(out.CreatedAt),
		ExpiresAt:         xaiUnixSecondsToTime(out.ExpiresAt),
		ProviderMetadata:  map[string]interface{}{"xai": xaiFileMetadata(out)},
		Warnings:          []types.Warning{},
	}, nil
}

// closeXAIStreamOnError releases a stream-type upload's underlying reader
// when preparation or the request fails, mirroring TypeScript's
// `data.stream.cancel(error)` in XaiFiles#uploadFile's catch block.
func closeXAIStreamOnError(data types.FileData) {
	if data.Type != types.FileDataTypeStream || data.Stream == nil {
		return
	}
	if closer, ok := data.Stream.(io.Closer); ok {
		_ = closer.Close()
	}
}

// GetFileMetadata retrieves a previously uploaded file's metadata
// (`GET /files/{id}`). Mirrors TS XaiFiles#getFileMetadata.
func (f *FilesAPI) GetFileMetadata(ctx context.Context, opts provider.FileMetadataOptions) (*provider.FileMetadataResult, error) {
	fileID, err := xaiFileID(opts.File)
	if err != nil {
		return nil, err
	}

	resp, err := f.provider.client.Do(ctx, internalhttp.Request{
		Method:  stdhttp.MethodGet,
		Path:    "/files/" + providerutils.EncodePathSegment(fileID),
		Headers: opts.Headers,
	})
	if err != nil {
		return nil, internalhttp.UnwrapFetchRejection(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { // TS !response.ok
		return nil, newXAIProviderErrorFrom(f.Provider(), resp.StatusError(resp.Body))
	}

	resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	if err := providerutils.MediaResponseValidator(f.Provider(), providerutils.SchemaXAIFile)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}
	var out xaiFileResponse
	if err := providerutils.UnmarshalChunk(resp.Body, &out); err != nil {
		return nil, err
	}

	return &provider.FileMetadataResult{
		ProviderReference: types.ProviderReference{"xai": out.ID},
		Filename:          xaiFilesString(out.Filename),
		ByteSize:          xaiByteSize(out.Bytes),
		CreatedAt:         xaiUnixSecondsToTime(out.CreatedAt),
		ExpiresAt:         xaiUnixSecondsToTime(out.ExpiresAt),
		ProviderMetadata:  map[string]interface{}{"xai": xaiFileMetadata(out)},
		Warnings:          []types.Warning{},
	}, nil
}

// DownloadFile streams a previously uploaded file's content
// (`GET /files/{id}/content`). Mirrors TS XaiFiles#downloadFile.
func (f *FilesAPI) DownloadFile(ctx context.Context, opts provider.DownloadFileOptions) (*provider.DownloadFileResult, error) {
	fileID, err := xaiFileID(opts.File)
	if err != nil {
		return nil, err
	}

	httpResp, err := f.provider.client.DoStream(ctx, internalhttp.Request{
		Method:  stdhttp.MethodGet,
		Path:    "/files/" + providerutils.EncodePathSegment(fileID) + "/content",
		Headers: opts.Headers,
	})
	if err != nil {
		var statusErr *internalhttp.HTTPStatusError
		if errors.As(err, &statusErr) {
			return nil, newXAIProviderErrorFrom(f.Provider(), statusErr)
		}
		return nil, internalhttp.UnwrapFetchRejection(err)
	}

	// Media type from the content endpoint's Content-Type, without
	// parameters, mirroring TS's responseHeaders['content-type'].split(';')[0].
	mediaType := ""
	if ct := providerutils.FetchHeaderText(httpResp.Header, "Content-Type"); ct != "" {
		mediaType = providerutils.JSTrim(strings.SplitN(ct, ";", 2)[0])
	}

	return &provider.DownloadFileResult{
		Content:   httpResp.Body,
		MediaType: mediaType,
		Warnings:  []types.Warning{},
	}, nil
}

// DeleteFile deletes a previously uploaded file (`DELETE /files/{id}`).
// Mirrors TS XaiFiles#deleteFile.
func (f *FilesAPI) DeleteFile(ctx context.Context, opts provider.DeleteFileOptions) (*provider.DeleteFileResult, error) {
	fileID, err := xaiFileID(opts.File)
	if err != nil {
		return nil, err
	}

	resp, err := f.provider.client.Do(ctx, internalhttp.Request{
		Method:  stdhttp.MethodDelete,
		Path:    "/files/" + providerutils.EncodePathSegment(fileID),
		Headers: opts.Headers,
	})
	if err != nil {
		return nil, internalhttp.UnwrapFetchRejection(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 { // TS !response.ok
		return nil, newXAIProviderErrorFrom(f.Provider(), resp.StatusError(resp.Body))
	}

	resp.Body = []byte(textdecode.UTF8(resp.Body)) // TS response.text(): BOM dropped, invalid UTF-8 replaced
	if err := providerutils.MediaResponseValidator(f.Provider(), providerutils.SchemaFileDelete)(resp.StatusCode, resp.Headers, resp.Body); err != nil {
		return nil, err
	}
	var out struct {
		ID      string `json:"id"`
		Deleted bool   `json:"deleted"`
	}
	if err := jsonexact.Unmarshal(resp.Body, &out); err != nil {
		return nil, err
	}

	return &provider.DeleteFileResult{
		ProviderReference: types.ProviderReference{"xai": out.ID},
		Deleted:           out.Deleted,
		Warnings:          []types.Warning{},
	}, nil
}

// xaiFileID extracts the 'xai' entry from a provider file reference,
// mirroring TS XaiFiles#getFileId.
func xaiFileID(ref types.ProviderReference) (string, error) {
	id := ref["xai"]
	if providerutils.JSTrim(id) == "" {
		return "", providererrors.NewArgumentError("file", "file reference is missing an 'xai' file id.", nil)
	}
	return id, nil
}

// xaiFileResponse mirrors TS xaiFilesResponseSchema.
type xaiFileResponse struct {
	ID        string   `json:"id"`
	Object    string   `json:"object,omitempty"`
	Bytes     *float64 `json:"bytes,omitempty"` // TS z.number(): a fraction is kept in the metadata
	CreatedAt *float64 `json:"created_at,omitempty"`
	ExpiresAt *float64 `json:"expires_at,omitempty"`
	Filename  *string  `json:"filename,omitempty"`
	Purpose   *string  `json:"purpose,omitempty"`
	Status    *string  `json:"status,omitempty"`
}

func xaiFilesString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// xaiFileMetadata mirrors TS XaiFiles#toFileMetadata: each field that is
// not null (a present empty string included).
func xaiFileMetadata(r xaiFileResponse) map[string]interface{} {
	meta := map[string]interface{}{}
	if r.Filename != nil {
		meta["filename"] = *r.Filename
	}
	if r.Purpose != nil {
		meta["purpose"] = *r.Purpose
	}
	if r.Bytes != nil {
		meta["bytes"] = xaiUnixSecondsMetadataValue(*r.Bytes)
	}
	if r.CreatedAt != nil {
		meta["createdAt"] = xaiUnixSecondsMetadataValue(*r.CreatedAt)
	}
	if r.Status != nil {
		meta["status"] = *r.Status
	}
	if r.ExpiresAt != nil {
		meta["expiresAt"] = xaiUnixSecondsMetadataValue(*r.ExpiresAt)
	}
	return meta
}

// xaiUnixSecondsToTime converts a wire timestamp in unix seconds (TS
// z.number(), so it may be fractional) as TS new Date(seconds * 1000):
// milliseconds are kept (truncated). Nil, or outside the JS Date range (an
// Invalid Date in TS), is nil.
func xaiUnixSecondsToTime(sec *float64) *time.Time {
	if sec == nil {
		return nil
	}
	ms := *sec * 1000
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return nil
	}
	t := time.UnixMilli(int64(ms)).UTC()
	return &t
}

// xaiByteSize is the wire byte count as the int64 ByteSize field: a
// fraction is truncated (the provider metadata keeps the exact number).
func xaiByteSize(v *float64) *int64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || math.Abs(*v) > 9e18 {
		return nil
	}
	n := int64(*v)
	return &n
}

// xaiUnixSecondsMetadataValue reports a wire number in provider metadata: an
// integral value stays an int64 (as v0.5 reported it), a fractional one
// (TS z.number() accepts it) is the float64 TS reports.
func xaiUnixSecondsMetadataValue(v float64) interface{} {
	if v == math.Trunc(v) && math.Abs(v) < 1<<53 {
		return int64(v)
	}
	return v
}

func inlineFileBytes(data types.FileData) ([]byte, error) {
	switch data.Type {
	case types.FileDataTypeData:
		if data.DataString != "" {
			return types.DecodeFileDataString(data.DataString)
		}
		return data.Data, nil
	case types.FileDataTypeText:
		return []byte(data.Text), nil
	default:
		return nil, fmt.Errorf("unsupported file data type %q", data.Type)
	}
}

func chooseFilename(filename string) string {
	if filename == "" {
		return "blob"
	}
	return filename
}

var (
	_ provider.FileMetadataGetter = (*FilesAPI)(nil)
	_ provider.FileDownloader     = (*FilesAPI)(nil)
	_ provider.FileDeleter        = (*FilesAPI)(nil)
)
