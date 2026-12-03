package wsguard

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type panicAudio struct{}

func (panicAudio) Next(context.Context) ([]byte, error) { panic("boom") }
func (panicAudio) Cancel(error)                         { panic("cancel boom") }

type panicText struct{}

func (panicText) Next(context.Context) (*provider.SpeechStreamTextPart, error) { panic("boom") }
func (panicText) Cancel(error)                                                  { panic("cancel boom") }

func TestPanickingSourcesBecomeErrors(t *testing.T) {
	a := Audio(panicAudio{})
	if _, err := a.Next(context.Background()); err == nil || !strings.Contains(err.Error(), "audio source panicked: boom") {
		t.Fatalf("audio Next = %v", err)
	}
	a.Cancel(nil)
	x := Text(panicText{})
	if _, err := x.Next(context.Background()); err == nil || !strings.Contains(err.Error(), "text source panicked: boom") {
		t.Fatalf("text Next = %v", err)
	}
	x.Cancel(nil)
	if Audio(nil) != nil || Text(nil) != nil {
		t.Fatal("nil sources must stay nil")
	}
}

func TestCancelHelpersAcceptNil(t *testing.T) {
	CancelAudio(nil)
	CancelText(nil)
}
