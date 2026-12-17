package lmnt

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// countingBody yields size zero bytes and counts what the reader took.
type countingBody struct {
	size, read int64
}

func (b *countingBody) Read(p []byte) (int, error) {
	if b.read >= b.size {
		return 0, io.EOF
	}
	n := int64(len(p))
	if rest := b.size - b.read; n > rest {
		n = rest
	}
	clear(p[:n])
	b.read += n
	return int(n), nil
}

func (b *countingBody) Close() error { return nil }

// A body that declares more than the SDK's 2 GiB download limit is refused
// without reading it, on the success path and on the error path (TS reads
// error bodies with readResponseWithSizeLimit; Go applies the same limit to
// the audio body, as every other Go speech model does through the shared
// client).
func TestSpeechModelBoundsResponseBodies(t *testing.T) {
	const bodySize = 8 << 20
	declared := strconv.FormatInt(3<<30, 10) // 3 GiB
	for _, status := range []int{http.StatusOK, http.StatusInternalServerError} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			body := &countingBody{size: bodySize}
			client := &http.Client{Transport: httpClientTestTransport(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode:    status,
					Header:        http.Header{"Content-Type": {"audio/mpeg"}, "Content-Length": {declared}},
					ContentLength: 3 << 30,
					Body:          body,
					Request:       req,
				}, nil
			})}
			p := New(Config{BaseURL: "fixture://provider.test", APIKey: httpClientTestSecret("sk-lmnt-", "FAKEboundExample"), HTTPClient: client})
			model, err := p.SpeechModel("aurora")
			if err != nil {
				t.Fatal(err)
			}
			_, err = model.DoGenerate(t.Context(), &provider.SpeechGenerateOptions{Text: "hello"})
			if err == nil {
				t.Fatal("DoGenerate accepted a body over the download limit")
			}
			if body.read >= bodySize {
				t.Fatalf("read the whole %d byte body; want it refused from Content-Length", body.read)
			}
			if status == http.StatusOK {
				var de *providererrors.DownloadError
				if !errors.As(err, &de) {
					t.Fatalf("err = %v, want a DownloadError", err)
				}
			}
		})
	}
}
