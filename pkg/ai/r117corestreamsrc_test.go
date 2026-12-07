package ai

// Round 117 core: the helpers that read a caller-implemented
// provider.TextStream on an SDK goroutine (ToTextStream, the text-stream HTTP
// response, NewStreamTextResultFromParts). Next ends with each kind of
// failure after 0 or 1 chunks, in a child process. Oracle: the process
// survives, the consumer's read ends (no hang), and the failure reaches the
// consumer as an error (a silent end is a truncated result passed off as a
// complete one).

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR117coreStreamSrcChild(t *testing.T) {
	c := os.Getenv("R117_SRC_CASE")
	if c == "" {
		t.Skip("child")
	}
	p := strings.Split(c, "|")
	entry, point, kind := p[0], p[1], p[2]
	f := r117mfFault{point: point, kind: kind}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if kind == "block" {
		go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	}
	mk := func() provider.TextStream {
		return &r117mfStream{f: f, ctx: ctx, chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "a"}, {Type: provider.ChunkTypeText, Text: "b"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}}
	}
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		switch entry {
		case "ToTextStream":
			out, errCh := ToTextStream(ctx, mk())
			for range out {
			}
			err = <-errCh
		case "TextStreamResponse":
			resp, e := CreateTextStreamResponseFromStream(ctx, mk(), nil)
			if e != nil {
				err = e
				return
			}
			_, err = io.ReadAll(resp.Body)
		case "ExternalParts":
			res := NewStreamTextResultFromParts(ctx, mk(), ExternalStreamOptions{})
			_, err = res.ReadAll()
			if err == nil {
				err = res.Err()
			}
		}
	}()
	outcome := "hang"
	select {
	case <-done:
		outcome = "swallowed"
		if err != nil {
			outcome = "error"
		}
	case <-time.After(10 * time.Second):
	}
	fmt.Printf("R117-RESULT outcome=%s\n", outcome)
}

func TestR117coreStreamSrc(t *testing.T) {
	if os.Getenv("R117_SRC_CASE") != "" {
		t.Skip("child")
	}
	for _, entry := range []string{"ToTextStream", "TextStreamResponse", "ExternalParts"} {
		for _, point := range []string{"next0", "next1"} {
			for _, kind := range []string{"panic-error", "panic-string", "panic-nil", "goexit", "return-error", "block"} {
				entry, point, kind := entry, point, kind
				t.Run(entry+"/"+point+"/"+kind, func(t *testing.T) {
					t.Parallel()
					cmd := exec.Command(os.Args[0], "-test.run=^TestR117coreStreamSrcChild$", "-test.v")
					cmd.Env = append(os.Environ(), "R117_SRC_CASE="+entry+"|"+point+"|"+kind)
					outb, err := cmd.CombinedOutput()
					out := string(outb)
					i := strings.Index(out, "R117-RESULT ")
					if err != nil || i < 0 {
						if len(out) > 800 {
							out = out[:800]
						}
						t.Fatalf("the process ended (%v):\n%s", err, out)
					}
					line := strings.SplitN(out[i:], "\n", 2)[0]
					if !strings.Contains(line, "outcome=error") {
						t.Fatalf("%s: want the consumer to see an error: %s", kind, line)
					}
				})
			}
		}
	}
}
