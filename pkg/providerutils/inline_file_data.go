package providerutils

import (
	"fmt"
	"io"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// InlineFileBytes is TS convertInlineFileDataToUint8Array: inline file data
// (text, bytes or a base64 string) as raw bytes.
//
//   - text data is its UTF-8 bytes;
//   - bytes data is returned as is (the same backing array);
//   - string data is decoded as base64;
//   - stream data is rejected: the stream is released unread (closed when it
//     is an io.Closer, TS stream.cancel) and the call fails with an
//     UnsupportedFunctionalityError "streaming file upload". A provider that
//     does support streaming uploads (xai) handles stream data before it calls
//     this, as TS does.
//
// TS has no failure for other data types (its union is closed); a Go value
// of an unknown type is an error.
func InlineFileBytes(data types.FileData) ([]byte, error) {
	switch data.Type {
	case types.FileDataTypeStream:
		if closer, ok := data.Stream.(io.Closer); ok {
			_ = closer.Close()
		}
		return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "streaming file upload"}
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
