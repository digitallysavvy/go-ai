package workflow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/workflow/src/workflow-agent-timeout.test.ts. TS tests
// resolveTimeoutSettings, which maps the timeout option (a number or an
// object of milliseconds) to the internal settings and validates it. Go keeps
// the caller's time.Duration fields as they are, so the checks read the Go
// twins: validateWorkflowTimeout, workflowCallTimeout and
// workflowExpiredTotalContext. Number shorthands and NaN/Infinity/string
// values have no Go form and are split off as na-proposed rows.

func wf3tsMax() time.Duration { return time.Duration(workflowMaxTimeoutMs) * time.Millisecond }

// wf3tsInvalid asserts TS expectInvalidArgument for the Go validation.
func wf3tsInvalid(t *testing.T, name string, cfg *ai.TimeoutConfig, parameter string) {
	t.Helper()
	err := validateWorkflowTimeout(cfg)
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || !strings.Contains(err.Error(), parameter) {
		t.Fatalf("%s: err = %v (%T), want an InvalidArgumentError containing %q", name, err, err, parameter)
	}
}

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > returns no settings for an undefined timeout
func TestTSPortWf3TimeoutSettingsNoSettingsForAnUndefinedTimeout(t *testing.T) {
	if err := validateWorkflowTimeout(nil); err != nil {
		t.Fatalf("validate(nil) = %v, want nil", err)
	}
	if got := workflowCallTimeout(nil, nil, nil); got != nil {
		t.Fatalf("call timeout = %+v, want none", got)
	}
	if ctx, expired := workflowExpiredTotalContext(context.Background(), nil); expired || ctx.Err() != nil {
		t.Fatalf("expired = %v, ctx error = %v, want an untouched context", expired, ctx.Err())
	}
}

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > maps the object form to the individual timeouts
//
// There is no mapping step in Go: the call uses the four durations as given.
func TestTSPortWf3TimeoutSettingsObjectFormKeepsTheIndividualTimeouts(t *testing.T) {
	cfg := &ai.TimeoutConfig{Total: wf3tmoDur(1000), PerStep: wf3tmoDur(200), FirstChunk: wf3tmoDur(300), PerChunk: wf3tmoDur(400)}
	if err := validateWorkflowTimeout(cfg); err != nil {
		t.Fatal(err)
	}
	got := workflowCallTimeout(nil, cfg, nil)
	if got == nil || *got.Total != time.Second || *got.PerStep != 200*time.Millisecond || *got.FirstChunk != 300*time.Millisecond || *got.PerChunk != 400*time.Millisecond {
		t.Fatalf("call timeout = %+v, want total 1000, step 200, first chunk 300, chunk 400 ms", got)
	}
}

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > accepts the timer bounds
func TestTSPortWf3TimeoutSettingsAcceptsTheTimerBounds(t *testing.T) {
	zero := time.Duration(0)
	max := wf3tsMax()
	for name, cfg := range map[string]*ai.TimeoutConfig{
		"total 0":    {Total: &zero},
		"all bounds": {Total: &max, PerStep: &zero, FirstChunk: &max, PerChunk: &zero},
	} {
		if err := validateWorkflowTimeout(cfg); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := workflowCallTimeout(nil, cfg, nil); got != cfg {
			t.Fatalf("%s: call timeout = %+v, want the values unchanged", name, got)
		}
	}
}

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > treats a negative total timeout as a deadline that has passed
func TestTSPortWf3TimeoutSettingsNegativeTotalIsADeadlineThatHasPassed(t *testing.T) {
	for _, total := range []*time.Duration{wf3tmoDur(-1), wf3tmoDur(-250.5)} {
		cfg := &ai.TimeoutConfig{Total: total}
		if err := validateWorkflowTimeout(cfg); err != nil {
			t.Fatalf("total %v: %v", *total, err)
		}
		ctx, expired := workflowExpiredTotalContext(context.Background(), cfg)
		var te *ai.TimeoutError
		if !expired || !errors.As(context.Cause(ctx), &te) {
			t.Fatalf("total %v: expired = %v, cause = %v, want an expired context with a TimeoutError", *total, expired, context.Cause(ctx))
		}
	}
}

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > rejects %s as the total timeout
//
// Expressed: a value above the timer limit. NaN, Infinity, -Infinity and a
// string are split off as #non-finite (type-level).
func TestTSPortWf3TimeoutSettingsRejectsATotalAboveTheTimerLimit(t *testing.T) {
	over := wf3tsMax() + time.Millisecond
	wf3tsInvalid(t, "a value above the timer limit", &ai.TimeoutConfig{Total: &over}, "timeout")
}

// TS: packages/workflow/src/workflow-agent-timeout.test.ts :: resolveTimeoutSettings > rejects %s
//
// Expressed: a negative firstChunkMs, chunkMs and stepMs and a chunkMs above
// the timer limit. A NaN totalMs and stepMs and an infinite firstChunkMs are
// split off as #non-finite (type-level).
func TestTSPortWf3TimeoutSettingsRejectsInvalidObjectFields(t *testing.T) {
	negative := -time.Millisecond
	over := wf3tsMax() + time.Millisecond
	cases := []struct {
		name      string
		cfg       ai.TimeoutConfig
		parameter string
	}{
		{"a negative firstChunkMs", ai.TimeoutConfig{FirstChunk: &negative}, "timeout.firstChunkMs"},
		{"a negative chunkMs", ai.TimeoutConfig{PerChunk: &negative}, "timeout.chunkMs"},
		{"a negative stepMs", ai.TimeoutConfig{PerStep: &negative}, "timeout.stepMs"},
		{"a chunkMs above the timer limit", ai.TimeoutConfig{PerChunk: &over}, "timeout.chunkMs"},
	}
	for _, c := range cases {
		cfg := c.cfg
		wf3tsInvalid(t, c.name, &cfg, c.parameter)
	}
}
