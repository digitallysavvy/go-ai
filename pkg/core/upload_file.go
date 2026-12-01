package core

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var ErrFilesAPINotSupported = errors.New("the provider does not support file uploads. Make sure it exposes a Files() method")

type UploadFileOptions struct {
	Data            interface{}
	MediaType       string
	Filename        string
	ProviderOptions map[string]interface{}

	// Headers are additional HTTP headers to send with the upload request.
	// Only applicable for HTTP-based providers (TS uploadFile headers).
	Headers map[string]string
}

func UploadFile(ctx context.Context, api interface{}, opts UploadFileOptions) (result *types.UploadFileResult, err error) {
	// A failed upload releases a stream the caller handed over (TS uploadFile).
	if fd, ok := opts.Data.(types.FileData); ok && fd.Type == types.FileDataTypeStream {
		defer func() {
			if err != nil {
				if c, ok := fd.Stream.(io.Closer); ok {
					_ = c.Close()
				}
			}
		}()
	}
	filesAPI, err := resolveFilesAPI(api)
	if err != nil {
		return nil, err
	}

	normalized, err := normalizeFileData(opts.Data)
	if err != nil {
		return nil, err
	}

	mediaType := opts.MediaType
	if mediaType == "" {
		switch normalized.Type {
		case types.FileDataTypeText:
			mediaType = "text/plain"
		case types.FileDataTypeData:
			dataBytes, derr := uploadDataBytes(normalized)
			if derr != nil {
				return nil, derr
			}
			mediaType = detectUploadMediaType(dataBytes)
		}
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}

	return filesAPI.UploadFile(ctx, types.UploadFileOptions{
		Data:            normalized,
		MediaType:       mediaType,
		Filename:        opts.Filename,
		ProviderOptions: opts.ProviderOptions,
		Headers:         opts.Headers,
	})
}

func uploadDataBytes(data types.FileData) ([]byte, error) {
	if len(data.Data) > 0 || data.DataString == "" {
		return data.Data, nil
	}
	decoded, err := types.DecodeFileDataString(data.DataString)
	if err != nil {
		return nil, fmt.Errorf("invalid base64 file data")
	}
	return decoded, nil
}

func detectUploadMediaType(data []byte) string {
	// TS detectMediaType: magic-number signatures only.
	if detected, ok := fileutil.DetectMediaTypeSignature(data, ""); ok && detected != "" {
		return detected
	}
	if isLikelyText(data) {
		return "text/plain"
	}
	return "application/octet-stream"
}

func isLikelyText(data []byte) bool {
	const checkLength = 512
	if len(data) == 0 {
		return false
	}
	limit := len(data)
	if limit > checkLength {
		limit = checkLength
	}
	for i := 0; i < limit; i++ {
		b := data[i]
		if b == 0x00 || (b < 0x20 && b != 0x09 && b != 0x0a && b != 0x0d) {
			return false
		}
	}
	return true
}

func resolveFilesAPI(api interface{}) (provider.FilesAPI, error) {
	switch v := api.(type) {
	case provider.FilesAPI:
		return v, nil
	case provider.FilesProvider:
		files := v.Files()
		if files == nil {
			return nil, ErrFilesAPINotSupported
		}
		return files, nil
	default:
		return nil, ErrFilesAPINotSupported
	}
}

func normalizeFileData(data interface{}) (types.FileData, error) {
	switch v := data.(type) {
	case []byte:
		return types.FileData{Type: types.FileDataTypeData, Data: v}, nil
	case string:
		return types.FileData{Type: types.FileDataTypeData, DataString: v}, nil
	case types.FileData:
		if v.Type == "" {
			return types.FileData{}, fmt.Errorf("file data type is required")
		}
		return v, nil
	default:
		return types.FileData{}, cycleguard.Errorf("unsupported file data type %T", data)
	}
}
