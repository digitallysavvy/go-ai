package azure

import (
	"context"
	"io"
	stdhttp "net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r118csRT struct {
	do    func()
	calls atomic.Int32
	site  string // roundtrip | body-read | body-close
}

func (r *r118csRT) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	r.calls.Add(1)
	if r.site == "roundtrip" {
		r.do()
	}
	return &stdhttp.Response{StatusCode: 200, Header: stdhttp.Header{"Content-Type": []string{"application/json"}}, Body: &r118csBody{r: strings.NewReader(maiImageResponse), rt: r}, Request: req}, nil
}

type r118csBody struct {
	r  io.Reader
	rt *r118csRT
}

func (b *r118csBody) Read(p []byte) (int, error) {
	if b.rt.site == "body-read" {
		b.rt.do()
	}
	return b.r.Read(p)
}

func (b *r118csBody) Close() error {
	if b.rt.site == "body-close" {
		b.rt.do()
	}
	return nil
}

// Round 118 caller sweep: MAI image generation sends one request per image on
// goroutines of its own, through the caller's HTTP client. A fault of its
// RoundTrip or of the response body is the call's error.
func TestR118callersweepAzureMAIImageCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range faultcell.Faults {
		for _, site := range []string{"roundtrip", "body-read", "body-close"} {
			f, site := f, site
			cells = append(cells, faultcell.Cell{Name: "mai-image/" + site + "/" + f.Name, Run: func(t *testing.T) {
				p, err := New(Config{APIKey: "k", ResourceName: "r", MaiBaseURL: "http://127.0.0.1:1/mai/v1/", BaseURL: "http://127.0.0.1:1/openai",
					HTTPClient: &stdhttp.Client{Transport: &r118csRT{do: f.Fire, site: site}}})
				if err != nil {
					t.Fatal(err)
				}
				m, err := p.ImageModel("MAI-Image-2.6")
				if err != nil {
					t.Fatal(err)
				}
				n := 3
				var gerr error
				faultcell.Within(t, "DoGenerate", func() {
					_, gerr = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "p", N: &n})
				})
				if gerr == nil || !faultcell.IsFaultText(gerr.Error()) {
					t.Fatalf("DoGenerate error = %v, want the fault", gerr)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
