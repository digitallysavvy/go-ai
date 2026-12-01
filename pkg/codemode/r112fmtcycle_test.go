package codemode

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
)

// r112fmtcycleHostTool runs a host tool that panics with v through
// raceAgainstAbort (the call every nested host-tool step goes through) and
// returns the text of the error the caller gets.
func r112fmtcycleHostTool(v any) string {
	_, err := raceAgainstAbort(context.Background(), func() (string, error) {
		panic(v)
	})
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func init() {
	fmtcheck.Child(fmtcheck.Entry("codemode.r112fmtcycleHostTool", r112fmtcycleHostTool))
	fmtcheck.Child(fmtcheck.ChainEntry("codemode.r112fmtcycleHostToolChain", r112fmtcycleHostTool))
}

// A host tool that panics with a self-referential value used to be formatted
// with %v: a fatal stack overflow that kills the process (round 112, fmt
// class).
func TestR112fmtcycleHostToolPanicValue(t *testing.T) {
	fmtcheck.Run(t, fmtcheck.Entry("codemode.r112fmtcycleHostTool", r112fmtcycleHostTool))
	fmtcheck.Run(t, fmtcheck.ChainEntry("codemode.r112fmtcycleHostToolChain", r112fmtcycleHostTool))
}

func TestR112fmtcycleHostToolPanicTextUnchanged(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{"boom", "host tool panicked: boom"},
		{errors.New("bad tool"), "host tool panicked: bad tool"},
		{7, "host tool panicked: 7"},
		{[]any{"a", 1}, "host tool panicked: [a 1]"},
	} {
		if got := r112fmtcycleHostTool(tc.v); got != tc.want {
			t.Errorf("panic(%#v): got %q, want %q", tc.v, got, tc.want)
		}
	}
}

// r112fmtcycleStrip runs the TypeScript stripper with a core that panics with
// v and returns the error text.
func r112fmtcycleStrip(v any) string {
	_, err := stripWithRecover("let x = 1", func(string) (string, error) { panic(v) })
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func init() {
	fmtcheck.Child(fmtcheck.Entry("codemode.r112fmtcycleStrip", r112fmtcycleStrip))
	fmtcheck.Child(fmtcheck.ChainEntry("codemode.r112fmtcycleStripChain", r112fmtcycleStrip))
}

func TestR112fmtcycleStripperPanicValue(t *testing.T) {
	fmtcheck.Run(t, fmtcheck.Entry("codemode.r112fmtcycleStrip", r112fmtcycleStrip))
	fmtcheck.Run(t, fmtcheck.ChainEntry("codemode.r112fmtcycleStripChain", r112fmtcycleStrip))
	if got := r112fmtcycleStrip("boom"); got != "codemode: TypeScript type stripper panicked: boom" {
		t.Errorf("ordinary panic text changed: %q", got)
	}
}
