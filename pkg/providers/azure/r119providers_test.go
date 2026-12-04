package azure

import (
	"context"
	"fmt"
	"io"
	stdhttp "net/http"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r119RT struct {
	mask  int
	kind  string
	calls atomic.Int32
}

func (r *r119RT) RoundTrip(req *stdhttp.Request) (*stdhttp.Response, error) {
	i := int(r.calls.Add(1)) - 1
	if r.mask&(1<<i) != 0 {
		switch r.kind {
		case "panic":
			panic("transport panic")
		case "goexit":
			runtime.Goexit()
		default:
			return nil, fmt.Errorf("transport error %d", i)
		}
	}
	return &stdhttp.Response{StatusCode: 200, Header: stdhttp.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(maiImageResponse)), Request: req}, nil
}

// Round 119: N images of which a subset faults: the call returns an error and
// no result, for every N (one included: the request still runs on a goroutine
// of the SDK).
func TestR119providersAzureMAIImageFaultSubsets(t *testing.T) {
	cells := 0
	for n := 1; n <= 4; n++ {
		for mask := 0; mask < 1<<n; mask++ {
			for _, kind := range []string{"error", "panic", "goexit"} {
				cells++
				rt := &r119RT{mask: mask, kind: kind}
				p, err := New(Config{APIKey: "k", ResourceName: "r", MaiBaseURL: "http://127.0.0.1:1/mai/v1/", BaseURL: "http://127.0.0.1:1/openai",
					HTTPClient: &stdhttp.Client{Transport: rt}})
				if err != nil {
					t.Fatal(err)
				}
				m, err := p.ImageModel("MAI-Image-2.6")
				if err != nil {
					t.Fatal(err)
				}
				nn := n
				res, gerr := m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "p", N: &nn})
				label := fmt.Sprintf("n=%d mask=%b %s", n, mask, kind)
				if mask == 0 {
					if gerr != nil || res == nil || len(res.Images) != n {
						t.Fatalf("%s: clean run: %v", label, gerr)
					}
					continue
				}
				if gerr == nil || res != nil {
					t.Fatalf("%s: partial result presented as complete (res=%v err=%v)", label, res != nil, gerr)
				}
				if kind != "error" && !strings.Contains(gerr.Error(), "panicked") && !strings.Contains(gerr.Error(), "Goexit") {
					t.Fatalf("%s: err = %v", label, gerr)
				}
			}
		}
	}
	t.Logf("%d cells", cells)
}
