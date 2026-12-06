package providerutils

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/imageutil"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// ImageFileToDataURI is TS convertImageModelFileToDataUri: a file of Type "url"
// is its URL, any other file is a data URI, `data:<mediaType>;base64,<data>`
// (with no bytes too, `data:<mediaType>;base64,`). Nothing else decides: a file
// with an empty media type gives `data:;base64,...`, and a file with a URL
// and Type "file" is its bytes, as in TS (the media type is required there).
func ImageFileToDataURI(file provider.ImageFile) string {
	if file.Type == "url" {
		return file.URL
	}
	return imageutil.ConvertToDataURI(file.Data, file.MediaType)
}
