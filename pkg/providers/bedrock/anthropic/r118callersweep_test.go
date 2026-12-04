package anthropic

import (
	"io"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

type r118csBody struct {
	site string
	do   func()
}

func (b *r118csBody) Read(p []byte) (int, error) {
	if b.site == "read" {
		b.do()
	}
	return 0, io.EOF
}

func (b *r118csBody) Close() error {
	if b.site == "close" {
		b.do()
	}
	return nil
}

// Round 118 caller sweep: transformEventStreamToSSE reads and closes the
// response body of the caller's HTTP client on a goroutine of its own. A fault
// there is the read error of the stream the consumer reads.
func TestR118callersweepBedrockEventStreamBodyCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range faultcell.Faults {
		for _, site := range []string{"read", "close"} {
			f, site := f, site
			cells = append(cells, faultcell.Cell{Name: "eventstream/" + site + "/" + f.Name, Run: func(t *testing.T) {
				rc := transformEventStreamToSSE(&r118csBody{site: site, do: f.Fire}, nil)
				var err error
				faultcell.Within(t, "ReadAll", func() { _, err = io.ReadAll(rc) })
				// a Close fault comes after a clean end of the stream: the
				// reader sees the end or the fault, never a hang or a kill
				if err != nil && !faultcell.IsFaultText(err.Error()) && !strings.Contains(err.Error(), "faultcell") {
					t.Fatalf("read error = %v", err)
				}
				if site == "read" && err == nil {
					t.Fatal("a fault of Read was swallowed")
				}
				_ = rc.Close()
			}})
		}
	}
	faultcell.RunAll(t, cells)
}
