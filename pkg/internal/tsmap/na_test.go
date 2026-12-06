package tsmap

import (
	"strings"
	"testing"
)

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"DNS protection on by default":                           "dns-protection-on-by-default",
		"Features that are TypeScript-only (not ported)":         "features-that-are-typescript-only-not-ported",
		"Telemetry redaction scope {#telemetry-redaction-scope}": "telemetry-redaction-scope",
		"WorkflowAgent durable-runtime internals":                "workflowagent-durable-runtime-internals",
	}
	for h, want := range cases {
		if got := Slug(h); got != want {
			t.Errorf("Slug(%q) = %q, want %q", h, got, want)
		}
	}
}

func TestPathNotApplicable(t *testing.T) {
	yes := []string{
		"packages/harness-claude-code/src/bridge/foo.test.ts",
		"packages/harness-acp/src/v1/bridge/x.test.ts",
		"packages/provider-utils/src/to-json-schema/zod3-to-json-schema/a.test.ts",
		"packages/ai/src/model/as-provider-v4.test.ts",
		"packages/ai/src/ui/chat.test.ts",
		"packages/luma/src/lazy-schemas.test.ts",
	}
	no := []string{
		"packages/harness/src/bridge/channel.test.ts",               // host-side, ported
		"packages/harness-acp/src/v1/bridge/profile-values.test.ts", // re-implemented on the host
		"packages/harness-acp/src/v1/bridge/protocol-configuration.test.ts",
		"packages/ai/src/model/resolve-model.test.ts",
		"packages/ai/src/ui/validate-ui-messages.test.ts",
		"packages/ai/src/realtime/x.test.ts", // undocumented: stays missing
		"packages/ai/src/telemetry/tracing-channel.test.ts",
		"packages/sandbox-just-bash/src/x.test.ts",
		"packages/policy-opa/src/opa/opa-policy.integration.test.ts",
	}
	for _, p := range yes {
		r := PathNotApplicable(p)
		if r == "" {
			t.Errorf("%s: no reason", p)
			continue
		}
		if err := ValidateReason("../../..", r); err != nil {
			t.Errorf("%s: reason %q is invalid: %v", p, r, err)
		}
	}
	for _, p := range no {
		if r := PathNotApplicable(p); r != "" {
			t.Errorf("%s must not be not-applicable: %q", p, r)
		}
	}
}

func TestOldReasonsGetCodesAndDoubtfulOnesAreDropped(t *testing.T) {
	keep := []OldRow{
		{Path: "packages/workflow/src/a.test.ts", Status: "n/a", Col3: `known difference "WorkflowAgent durable-runtime internals": no durable workflow runtime in Go`},
		{Path: "packages/mcp/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "browser-only WebMCP transport, no Go twin (triage 38646e744b) [port1 refresh, TS a457990a33]"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "JS method receiver of a class-instance provider; Go method values carry their receiver"},
		{Path: "packages/workflow/src/b.integration.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "needs the TS Workflow DevKit / live-service runtime [port1 refresh, TS a457990a33]"},
	}
	drop := []OldRow{
		{Path: "packages/policy-opa/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "needs the TS Workflow DevKit / live-service runtime [port1 refresh, TS a457990a33]"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "no Go twin: Go validates decoded JSON in one pass (port-stream 718824cd59)"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a (renamed describe: the same case existed as `streamTranscribe > x`)"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "Node diagnostics_channel tracing publisher (no Go twin)"},
		{Path: "packages/sandbox-just-bash/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "no just-bash sandbox twin in Go (port-tools: N/A)"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a (known difference, was partial)"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "something nobody classified"},
	}
	for _, o := range keep {
		r := naFromOld(o)
		if r == "" {
			t.Errorf("%+v: dropped", o)
			continue
		}
		if err := ValidateReason("../../..", r); err != nil {
			t.Errorf("%+v: reason %q: %v", o, r, err)
		}
	}
	for _, o := range drop {
		if r := naFromOld(o); r != "" {
			t.Errorf("%+v must be re-decided, got %q", o, r)
		}
	}
	if err := ValidateReason("../../..", "js-runtime AbortSignal"); err == nil || !strings.Contains(err.Error(), "free text") {
		t.Errorf("a short text must be rejected: %v", err)
	}
}
