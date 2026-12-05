package deepgram

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// goexitCancelText is a text source whose Cancel ends its goroutine.
type goexitCancelText struct{ *r110s3Text }

func (g goexitCancelText) Cancel(reason error) {
	g.r110s3Text.Cancel(reason)
	runtime.Goexit()
}

// Round 120: the run goroutine of the speech stream is guard.Go with the
// stream's end published in done. The caller's text source Cancel runs there,
// isolated: a runtime.Goexit in it (t.FailNow) neither keeps Close from
// returning nor hides the fault of the run, in every order of the two.
func TestR120mprovSpeechRunDoneSurvivesAGoexitInTextCancel(t *testing.T) {
	for _, withFault := range []bool{false, true} {
		for i := 0; i < 20; i++ {
			prev := deepgramSpeechStreamTestHook
			if withFault {
				deepgramSpeechStreamTestHook = func(name string) {
					if name == "keepalive:armed" {
						panic("run fault")
					}
				}
			}
			srv := r110s3NewServer(t)
			m := r110s3Model(srv, "flux", Config{})
			text := goexitCancelText{r110s3NewText()}
			res, err := m.DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: text, Voice: "haley"})
			deepgramSpeechStreamTestHook = prev
			if err != nil {
				t.Fatal(err)
			}
			_ = srv.accept(t)
			if withFault {
				var last error
				for {
					if _, e := res.Stream.Next(); e != nil {
						last = e
						break
					}
				}
				if last == nil || errors.Is(last, io.EOF) || errors.Is(last, context.Canceled) || !strings.Contains(last.Error(), "panicked") {
					t.Fatalf("#%d: Next = %v, want the fault of run", i, last)
				}
			}
			if err := res.Stream.Close(); err != nil { // returns: done released it
				t.Fatalf("Close = %v", err)
			}
		}
	}
}
