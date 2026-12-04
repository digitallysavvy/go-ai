package ai

// Round 117 core: StreamSpeech / StreamSpeechTranslation run the caller's
// model call (and its stream) on the pipe goroutine. A panic or runtime.Goexit
// there must fail the result's accessors, not end the process or leave them
// waiting. Child process per case.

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

func TestR117corePipesChild(t *testing.T) {
	c := os.Getenv("R117_PIPE_CASE")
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
		switch entry {
		case "StreamSpeech":
			m := &mockStreamingSpeechModel{doStream: func(ctx context.Context, o *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				return nil, f.raise(ctx)
			}}
			res, e := ExperimentalStreamSpeech(ctx, StreamSpeechOptions{Model: m, Text: "hi"})
			if e != nil {
				err = e
				return
			}
			_, err = res.Usage()
		case "ReadUIMessages":
			in := make(chan UIMessageChunk, 3)
			in <- UIMessageChunk{"type": "start"}
			in <- UIMessageChunk{"type": "text-delta", "id": "missing", "delta": "a"}
			close(in)
			out, errCh := ReadUIMessages(ctx, ReadUIMessagesOptions{Stream: in, TerminateOnError: true, OnError: func(error) { _ = f.raise(ctx) }})
			for range out {
			}
			err = <-errCh
		case "StreamSpeechTranslation":
			m := &mockSpeechTranslationModel{}
			m.doStreamFn = func(ctx context.Context, o *provider.SpeechTranslationStreamOptions) (*provider.SpeechTranslationStreamResult, error) {
				return nil, f.raise(ctx)
			}
			res, e := StreamSpeechTranslation(ctx, StreamSpeechTranslationOptions{Model: m, Audio: newMockChanAudioStream(), TargetLanguage: "es"})
			if e != nil {
				err = e
				return
			}
			_, err = res.TranslationText()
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

func TestR117corePipes(t *testing.T) {
	if os.Getenv("R117_PIPE_CASE") != "" {
		t.Skip("child")
	}
	for _, entry := range []string{"StreamSpeech", "StreamSpeechTranslation", "ReadUIMessages"} {
		for _, kind := range []string{"panic-error", "panic-string", "panic-nil", "goexit", "return-error", "block"} {
			entry, kind := entry, kind
			t.Run(entry+"/"+kind, func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(os.Args[0], "-test.run=^TestR117corePipesChild$", "-test.v")
				cmd.Env = append(os.Environ(), "R117_PIPE_CASE="+entry+"|"+kind)
				outb, err := cmd.CombinedOutput()
				out := string(outb)
				i := strings.Index(out, "R117-RESULT ")
				if err != nil || i < 0 {
					if len(out) > 800 {
						out = out[:800]
					}
					t.Fatalf("the process ended (%v):\n%s", err, out)
				}
				if line := strings.SplitN(out[i:], "\n", 2)[0]; !strings.Contains(line, "outcome=error") {
					t.Fatalf("%s: want the accessor to fail with an error: %s", kind, line)
				}
			})
		}
	}
}
