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

func TestPathNotApplicableIsOnlyTheVendoredBridges(t *testing.T) {
	yes := "packages/harness-claude-code/src/bridge/foo.test.ts"
	r := PathNotApplicable(yes)
	if r == "" {
		t.Fatal("a vendored bridge file has no reason")
	}
	if err := ValidateRow("../../..", Row{Path: yes, ChainTitle: "x", Ref: r}); err != nil {
		t.Errorf("the bridge reason does not validate against the real docs: %v", err)
	}
	for _, p := range []string{
		"packages/harness/src/bridge/channel.test.ts",
		"packages/harness-acp/src/v1/bridge/profile-values.test.ts",
		"packages/harness-acp/src/v1/bridge/protocol-configuration.test.ts",
		"packages/provider-utils/src/to-json-schema/zod3-to-json-schema/a.test.ts",
		"packages/ai/src/model/as-provider-v4.test.ts",
		"packages/ai/src/ui/chat.test.ts",
		"packages/luma/src/lazy-schemas.test.ts",
		"packages/ai/src/realtime/x.test.ts",
		"packages/ai/src/telemetry/tracing-channel.test.ts",
		"packages/sandbox-just-bash/src/x.test.ts",
	} {
		if r := PathNotApplicable(p); r != "" {
			t.Errorf("%s must stay missing (no docs anchor says it is not applicable): %q", p, r)
		}
	}
}

func TestAnchorsAreCheckedAgainstTheRealDocs(t *testing.T) {
	// every anchor the rules may cite exists in the docs and says what the rule needs
	for arg := range anchorRules {
		if _, err := anchorText("../../..", arg); err != nil {
			t.Errorf("%s: %v", arg, err)
		}
	}
	good := Row{Path: "packages/ai/src/x.test.ts", ChainTitle: "downloads > uses the DNS pinned transport", Ref: "documented-difference:dns-protection-on-by-default the default download transport validates DNS"}
	if err := ValidateRow("../../..", good); err != nil {
		t.Errorf("a related case was rejected: %v", err)
	}
	unrelated := good
	unrelated.ChainTitle = "generateText > should return text"
	unrelated.Ref = "documented-difference:dns-protection-on-by-default this has nothing to say about it really"
	if err := ValidateRow("../../..", unrelated); err == nil {
		t.Error("N5: a valid anchor on an unrelated case passed")
	}
	// a durable-runtime row must name one of the three changes the anchor lists
	row := Row{Path: "packages/workflow/src/model-call-timeouts.test.ts", ChainTitle: "createModelCallTimeouts > aborts the returned signal", Ref: "documented-difference:workflowagent-durable-runtime-internals behaviour covered by core timeouts"}
	if err := ValidateRow("../../..", row); err == nil {
		t.Error("the durable-runtime anchor was accepted for a case it does not name")
	}
	row.ChainTitle = "serializeToolSet > caches the JSON schema per schema cache entry"
	if err := ValidateRow("../../..", row); err != nil {
		t.Errorf("the schema cache case was rejected: %v", err)
	}
}

func TestOldReasonsGetCodesAndDoubtfulOnesAreDropped(t *testing.T) {
	keep := []OldRow{
		{Path: "packages/workflow/src/a.test.ts", Title: "serializeToolSet > uses the schema cache", Status: "n/a", Col3: `known difference "WorkflowAgent durable-runtime internals": the per-schema JSON Schema cache is performance only`},
		{Path: "packages/ai/src/a.test.ts", Title: "x", Status: "n/a", Col3: "JS method receiver of a class-instance provider; Go method values carry their receiver"},
		{Path: "packages/ai/src/a.test.ts", Title: "downloads", Status: "n/a", Col3: `known difference "DNS protection on by default", S2`},
	}
	drop := []OldRow{
		{Path: "packages/workflow/src/a.test.ts", Status: "n/a", Col3: `known difference "WorkflowAgent durable-runtime internals": no durable workflow runtime in Go`},
		{Path: "packages/mcp/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "browser-only WebMCP transport, no Go twin (triage 38646e744b)"},
		{Path: "packages/policy-opa/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "needs the TS Workflow DevKit / live-service runtime"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "port wave 1", Rest: "no Go twin: Go validates decoded JSON in one pass"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a (renamed describe: the same case existed as `streamTranscribe > x`)"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "lazy zod schema construction is a JS module-initialisation optimisation"},
		{Path: "packages/ai/src/a.test.ts", Status: "n/a", Col3: "something nobody classified"},
	}
	for _, o := range keep {
		r := naFromOld(o)
		if r == "" {
			t.Errorf("%+v: dropped", o)
			continue
		}
		if err := ValidateRow("../../..", Row{Path: o.Path, ChainTitle: o.Title, Ref: r}); err != nil {
			t.Errorf("%+v: reason %q: %v", o, r, err)
		}
	}
	for _, o := range drop {
		r := naFromOld(o)
		if r == "" {
			continue
		}
		if err := ValidateRow("../../..", Row{Path: o.Path, ChainTitle: o.Title, Ref: r}); err == nil {
			t.Errorf("%+v must be re-decided, but the reason %q validates", o, r)
		}
	}
	if err := ValidateRow("../../..", Row{Ref: "js-runtime AbortSignal"}); err == nil || !strings.Contains(err.Error(), "free text") {
		t.Errorf("a short text must be rejected: %v", err)
	}
}
