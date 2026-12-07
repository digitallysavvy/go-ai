package wsguard

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/panicvals"
	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r119Audio struct {
	provider.AudioStream
	v interface{}
}

func (a r119Audio) Next(context.Context) ([]byte, error) { panic(a.v) }

type r119Text struct {
	provider.SpeechTextStream
	v interface{}
}

func (a r119Text) Next(context.Context) (*provider.SpeechStreamTextPart, error) { panic(a.v) }

// Round 119: the panic text of a source is built without trusting the value.
func TestR119providersSourcePanicText(t *testing.T) {
	for _, pv := range panicvals.All() {
		pv := pv
		t.Run(pv.Name, func(t *testing.T) {
			var errs [2]error
			ended := make(chan bool, 1)
			go func() {
				finished := false
				defer func() { ended <- finished }()
				_, errs[0] = Audio(r119Audio{v: pv.V}).Next(context.Background())
				_, errs[1] = Text(r119Text{v: pv.V}).Next(context.Background())
				finished = true
			}()
			if !<-ended {
				t.Fatal("goroutine ended inside Next")
			}
			for i, err := range errs {
				if err == nil || !strings.Contains(err.Error(), "source panicked") {
					t.Errorf("source %d: %v", i, err)
				}
			}
		})
	}
}
