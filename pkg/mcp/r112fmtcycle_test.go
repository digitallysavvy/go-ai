package mcp

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
)

// r112fmtcycleElicit drives the elicitation handler panic path
// (waitForElicitation) with a handler that panics with v and returns the text
// of the error the caller gets.
func r112fmtcycleElicit(v any) string {
	c := &MCPClient{ctx: context.Background(), connLost: make(chan struct{})}
	_, err := c.waitForElicitation(context.Background(), func(context.Context, ElicitationRequest) (ElicitResult, error) {
		panic(v)
	}, ElicitationRequest{})
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func init() {
	fmtcheck.Child(fmtcheck.Entry("mcp.r112fmtcycleElicit", r112fmtcycleElicit))
	fmtcheck.Child(fmtcheck.ChainEntry("mcp.r112fmtcycleElicitChain", r112fmtcycleElicit))
}

// A cyclic panic value of an elicitation handler used to be formatted with %v:
// a fatal stack overflow that kills the process (round 112, fmt class).
func TestR112fmtcycleElicitationPanicValue(t *testing.T) {
	fmtcheck.Run(t, fmtcheck.Entry("mcp.r112fmtcycleElicit", r112fmtcycleElicit))
	fmtcheck.Run(t, fmtcheck.ChainEntry("mcp.r112fmtcycleElicitChain", r112fmtcycleElicit))
}

// Ordinary panic values keep their text byte for byte.
func TestR112fmtcycleElicitationPanicTextUnchanged(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{"boom", "boom"},
		{errors.New("bad handler"), "bad handler"},
		{42, "42"},
		{map[string]any{"a": 1}, "map[a:1]"},
	} {
		if got := r112fmtcycleElicit(tc.v); got != tc.want {
			t.Errorf("panic(%#v): got %q, want %q", tc.v, got, tc.want)
		}
	}
}
