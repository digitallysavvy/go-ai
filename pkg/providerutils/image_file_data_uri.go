package providerutils

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/imageutil"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// ImageFileToDataURI is TS convertImageModelFileToDataUri: a URL file is
// returned as is, any other file is a data URI (`data:<mediaType>;base64,<data>`,
// with no bytes too, `data:<mediaType>;base64,`).
//
// TS types the media type as required. fallbackMediaType is the Go-only
// safeguard for a caller that left it empty: "" keeps the TS text (an empty
// type), fireworks, togetherai and xai pass "image/png" (their request bodies
// have always carried that type for a file without one).
func ImageFileToDataURI(file provider.ImageFile, fallbackMediaType string) string {
	if file.Type == "url" {
		return file.URL
	}
	mediaType := file.MediaType
	if mediaType == "" {
		mediaType = fallbackMediaType
	}
	return imageutil.ConvertToDataURI(file.Data, mediaType)
}
