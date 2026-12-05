package ai

// Round 117 core: the SDK's own fan-out goroutines that call a caller
// function (embedding / image / video model, download transport) end the
// process on a panic and block their collector on runtime.Goexit unless the
// call is guarded (goGuarded). Child process per case; oracle as in
// r117coremodelfault_test.go.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r117fanTransport struct {
	f r117mfFault
	c context.Context
}

func (t r117fanTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.f.raise(t.c); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("unreachable")
}

func TestR117coreFanoutChild(t *testing.T) {
	c := os.Getenv("R117_FAN_CASE")
	if c == "" {
		t.Skip("child")
	}
	p := strings.Split(c, "|")
	entry, kind := p[0], p[1]
	f := r117mfFault{point: "any", kind: kind}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if kind == "block" {
		go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	}
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		switch entry {
		case "EmbedMany":
			m := &testutil.MockEmbeddingModel{MaxEmbeddings: 1, ParallelSupport: true,
				DoEmbedManyFunc: func(ctx context.Context, in []string, o *provider.EmbedModelOptions) (*types.EmbeddingsResult, error) {
					return nil, f.raise(ctx)
				}}
			_, err = EmbedMany(ctx, EmbedManyOptions{Model: m, Inputs: []string{"a", "b", "c"}, MaxParallelCalls: 3})
		case "GenerateImage":
			m := &testutil.MockImageModel{MaxImages: 1,
				DoGenerateFunc: func(ctx context.Context, o *provider.ImageGenerateOptions) (*types.ImageResult, error) {
					return nil, f.raise(ctx)
				}}
			one, three := 1, 3
			_, err = GenerateImage(ctx, GenerateImageOptions{Model: m, Prompt: "p", N: &three, MaxImagesPerCall: one, MaxRetries: &[]int{0}[0]})
		case "GenerateVideo":
			one := 1
			m := &mockVideoModel{maxPerCall: &one, generateFn: func(ctx context.Context, o *provider.VideoModelV3CallOptions) (*provider.VideoModelV3Response, error) {
				return nil, f.raise(ctx)
			}}
			_, err = GenerateVideo(ctx, GenerateVideoOptions{Model: m, Prompt: VideoPrompt{Text: "p"}, N: 3, MaxRetries: &[]int{0}[0]})
		case "CreateDownload":
			dl := CreateDownload(&DownloadOptions{Transport: r117fanTransport{f, ctx}})
			_, err = dl(ctx, []DownloadRequest{{URL: "https://8.8.8.8/a"}, {URL: "https://8.8.4.4/b"}})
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

func TestR117coreFanout(t *testing.T) {
	if os.Getenv("R117_FAN_CASE") != "" {
		t.Skip("child")
	}
	for _, entry := range []string{"EmbedMany", "GenerateImage", "GenerateVideo", "CreateDownload"} {
		for _, kind := range []string{"panic-error", "panic-string", "panic-nil", "goexit", "return-error", "block"} {
			entry, kind := entry, kind
			t.Run(entry+"/"+kind, func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(os.Args[0], "-test.run=^TestR117coreFanoutChild$", "-test.v")
				cmd.Env = append(os.Environ(), "R117_FAN_CASE="+entry+"|"+kind)
				outb, err := cmd.CombinedOutput()
				out := string(outb)
				i := strings.Index(out, "R117-RESULT ")
				if err != nil || i < 0 {
					if len(out) > 1000 {
						out = out[:1000]
					}
					t.Fatalf("the process ended (%v):\n%s", err, out)
				}
				line := strings.SplitN(out[i:], "\n", 2)[0]
				if !strings.Contains(line, "outcome=error") {
					t.Fatalf("%s: want the call to fail with an error: %s", kind, line)
				}
			})
		}
	}
}
