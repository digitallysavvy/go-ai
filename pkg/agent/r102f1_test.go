package agent

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// TS ToolLoopAgent: the call's experimental_onToolCallStart/Finish is dropped
// once a stable callback exists at either level.
func TestR102f1DeprecatedPerCallToolCallbacks(t *testing.T) {
	type rec struct{ calls []string }
	mk := func(r *rec, name string) (func(context.Context, ai.OnToolCallStartEvent), func(context.Context, ai.OnToolCallFinishEvent)) {
		return func(context.Context, ai.OnToolCallStartEvent) { r.calls = append(r.calls, name+"-start") },
			func(context.Context, ai.OnToolCallFinishEvent) { r.calls = append(r.calls, name+"-end") }
	}
	run := func(settingsStable, settingsDeprecated, callStable, callDeprecated bool) []string {
		r := &rec{}
		var cfg AgentConfig
		var call AgentGenerateOptions
		if settingsStable {
			cfg.OnToolExecutionStart, cfg.OnToolExecutionEnd = mk(r, "settings")
		}
		if settingsDeprecated {
			cfg.OnToolCallStart, cfg.OnToolCallFinish = mk(r, "settings-dep")
		}
		if callStable {
			call.OnToolExecutionStart, call.OnToolExecutionEnd = mk(r, "call")
		}
		if callDeprecated {
			call.OnToolCallStart, call.OnToolCallFinish = mk(r, "call-dep")
		}
		m := mergeCallbacks(cfg, agentCallbacks{
			onToolCallStart:          resolveAgentToolExecutionStart(call),
			onToolCallFinish:         resolveAgentToolExecutionEnd(call),
			deprecatedToolCallStart:  call.OnToolCallStart,
			deprecatedToolCallFinish: call.OnToolCallFinish,
		})
		if m.onToolCallStart != nil {
			m.onToolCallStart(context.Background(), ai.OnToolCallStartEvent{})
		}
		if m.onToolCallFinish != nil {
			m.onToolCallFinish(context.Background(), ai.OnToolCallFinishEvent{})
		}
		return r.calls
	}
	cases := []struct {
		name string
		args [4]bool
		want []string
	}{
		{"settings stable drops call deprecated", [4]bool{true, false, false, true}, []string{"settings-start", "settings-end"}},
		{"settings deprecated alias drops call deprecated", [4]bool{false, true, false, true}, []string{"settings-dep-start", "settings-dep-end"}},
		{"call stable drops call deprecated", [4]bool{false, false, true, true}, []string{"call-start", "call-end"}},
		{"call deprecated alone still fires", [4]bool{false, false, false, true}, []string{"call-dep-start", "call-dep-end"}},
		{"both stable merge", [4]bool{true, false, true, false}, []string{"settings-start", "call-start", "settings-end", "call-end"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := run(c.args[0], c.args[1], c.args[2], c.args[3])
			// start callbacks run before end callbacks in run(); order the
			// expectation the same way.
			var starts, ends []string
			for _, s := range got {
				if len(s) > 6 && s[len(s)-6:] == "-start" {
					starts = append(starts, s)
				} else {
					ends = append(ends, s)
				}
			}
			got = append(starts, ends...)
			var wstarts, wends []string
			for _, s := range c.want {
				if len(s) > 6 && s[len(s)-6:] == "-start" {
					wstarts = append(wstarts, s)
				} else {
					wends = append(wends, s)
				}
			}
			want := append(wstarts, wends...)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("calls = %v, want %v", got, want)
			}
		})
	}
}
