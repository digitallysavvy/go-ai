package ai

// Round 117 core2: a caller-implemented Output (an exported interface) runs
// on the SDK's goroutines (the streaming processor, the element stream).
// Each method ends with each kind of failure, through each entry point, in a
// child process. Oracle: the process survives and the consumer's read ends;
// a synchronous entry may let the panic reach the caller's own goroutine
// (recovered by the harness).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r117c2Out struct{ where, kind string }

func (o r117c2Out) ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error) {
	if o.where == "format" {
		if err := r117c2Raise(o.kind); err != nil {
			return nil, err
		}
	}
	return nil, nil
}
func (o r117c2Out) ParseCompleteOutput(ctx context.Context, opts ParseCompleteOutputOptions) ([]string, error) {
	if o.where == "complete" {
		if err := r117c2Raise(o.kind); err != nil {
			return nil, err
		}
	}
	return []string{opts.Text}, nil
}
func (o r117c2Out) ParsePartialOutput(ctx context.Context, opts ParsePartialOutputOptions) (*PartialOutput[[]string], error) {
	if o.where == "partial" {
		if err := r117c2Raise(o.kind); err != nil {
			return nil, err
		}
	}
	return &PartialOutput[[]string]{Partial: []string{opts.Text}}, nil
}

func TestR117core2OutputChild(t *testing.T) {
	c := os.Getenv("R117C2_OUT")
	if c == "" {
		t.Skip("child")
	}
	p := strings.Split(c, "|")
	entry, where, kind := p[0], p[1], p[2]
	out := r117c2Out{where, kind}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		defer func() { _ = recover() }() // a panic on the caller's own goroutine is the caller's
		switch entry {
		case "GenerateText":
			_, err = GenerateText(ctx, GenerateTextOptions{Model: &r117c2Model{ctx: ctx, point: "none"}, Prompt: "p", Output: out})
		case "StreamText":
			var r *StreamTextResult
			r, err = StreamText(ctx, StreamTextOptions{Model: &r117c2Model{ctx: ctx, point: "none"}, Prompt: "p", Output: out})
			if err == nil {
				_, err = r.ReadAll()
			}
		case "ElementStreamWithOutput":
			r, e := StreamText(ctx, StreamTextOptions{Model: &r117c2Model{ctx: ctx, point: "none"}, Prompt: "p"})
			if e != nil {
				err = e
				return
			}
			for range ElementStreamWithOutput[string](r, out) {
			}
		}
	}()
	select {
	case <-done:
		fmt.Println("R117-RESULT ok")
	case <-time.After(10 * time.Second):
		fmt.Println("R117-RESULT hang")
	}
	_ = err
}

func TestR117core2OutputFaults(t *testing.T) {
	if os.Getenv("R117C2_OUT") != "" {
		t.Skip("child")
	}
	for _, entry := range []string{"GenerateText", "StreamText", "ElementStreamWithOutput"} {
		for _, where := range []string{"format", "complete", "partial"} {
			for _, kind := range r117c2Kinds {
				entry, where, kind := entry, where, kind
				t.Run(entry+"/"+where+"/"+kind, func(t *testing.T) {
					t.Parallel()
					cmd := exec.Command(os.Args[0], "-test.run=^TestR117core2OutputChild$", "-test.v")
					cmd.Env = append(os.Environ(), "R117C2_OUT="+entry+"|"+where+"|"+kind)
					outb, err := cmd.CombinedOutput()
					out := string(outb)
					if err != nil || !strings.Contains(out, "R117-RESULT ok") {
						if len(out) > 900 {
							out = out[:900]
						}
						t.Fatalf("the process ended or hung (%v):\n%s", err, out)
					}
				})
			}
		}
	}
}
