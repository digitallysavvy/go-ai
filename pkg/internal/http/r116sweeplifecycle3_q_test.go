package http

import (
	"io"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the streaming
// multipart body. The file part's Content is the pipe the test controls; one
// Read that returns bytes is one element.

func r116sl3qMultipartExits(t *testing.T, name string, closable bool) {
	streamcontract.RunExits(t, name, streamcontract.ExitsConfig{
		Frame: "0123456789abcdef",
		Cut:   "01234",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		var content io.Reader = src
		if !closable {
			content = struct{ io.Reader }{src} // a plain reader: Close cannot interrupt it
		}
		body, _, err := NewMultipartStreamBody([]MultipartStreamPart{
			{Name: "purpose", Value: "x"},
			{IsFile: true, Name: "file", Filename: "f.bin", Content: content},
		})
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4096)
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error {
				for {
					n, err := body.Read(buf)
					if n > 0 {
						return nil
					}
					if err != nil {
						return err
					}
				}
			},
			Close: body.Close,
		}}
	})
}

func TestR116SL3QMultipartBodyExits(t *testing.T) {
	r116sl3qMultipartExits(t, "multipartBody", true)
	r116sl3qMultipartExits(t, "multipartBody_plainReaderContent", false)
}
