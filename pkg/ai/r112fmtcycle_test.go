package ai

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Each site below turned a caller value into error text with %v: a value that
// contains itself was a fatal stack overflow (round 112, fmt class).
var r112fmtcycleSites = map[string]func(any) string{
	"ai.r112fmtcycleStreamPartCause": func(v any) string {
		if err := streamPartCause(v); err != nil {
			return err.Error()
		}
		return "<nil>" // a nil payload has no cause
	},
	"ai.r112fmtcycleSpeechError": func(v any) string { return speechErrorFromPayload(v).Error() },
	"ai.r112fmtcycleToolResultError": func(v any) string {
		return providerToolResultFromError(types.ToolErrorContent{ToolCallID: "c", ToolName: "t", Error: v}).Error.Error()
	},
	"ai.r112fmtcycleSmoothChunking": func(v any) string { return newSmoothStreamChunkingError(v).Error() },
}

func init() {
	for name, fn := range r112fmtcycleSites {
		fmtcheck.Child(fmtcheck.Entry(name, fn))
		fmtcheck.Child(fmtcheck.ChainEntry(name+"Chain", fn))
	}
}

func TestR112fmtcycleErrorTextSites(t *testing.T) {
	for name, fn := range r112fmtcycleSites {
		t.Run(name, func(t *testing.T) {
			fmtcheck.Run(t, fmtcheck.Entry(name, fn))
			fmtcheck.Run(t, fmtcheck.ChainEntry(name+"Chain", fn))
		})
	}
}

func TestR112fmtcycleErrorTextUnchangedForOrdinaryValues(t *testing.T) {
	for name, tc := range map[string]struct {
		got  string
		want string
	}{
		"cause map":    {r112fmtcycleSites["ai.r112fmtcycleStreamPartCause"](map[string]any{"a": 1}), "map[a:1]"},
		"cause int":    {r112fmtcycleSites["ai.r112fmtcycleStreamPartCause"](7), "7"},
		"speech slice": {r112fmtcycleSites["ai.r112fmtcycleSpeechError"]([]any{"a", 1}), "[a 1]"},
		"tool error":   {r112fmtcycleSites["ai.r112fmtcycleToolResultError"](map[string]any{"code": 5}), "map[code:5]"},
		"chunking int": {r112fmtcycleSites["ai.r112fmtcycleSmoothChunking"](3), "chunking must be \"word\", \"line\", a *regexp.Regexp, or a ChunkDetector function. Received: 3"},
	} {
		if tc.got != tc.want && name != "chunking int" {
			t.Errorf("%s: got %q, want %q", name, tc.got, tc.want)
		}
		if name == "chunking int" && !strings.Contains(tc.got, tc.want) {
			t.Errorf("%s: got %q, want it to contain %q", name, tc.got, tc.want)
		}
	}
}
