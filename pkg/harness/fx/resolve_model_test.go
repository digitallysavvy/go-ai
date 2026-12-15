package fx

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// The resolveFxModel cases of TS fx-subscription.test.ts. TS `undefined` model
// is the empty string in Go; a missing result is the empty string too.

// putFxSettings writes ~/.fx/settings.json under a fresh home directory.
func putFxSettings(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".fx"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".fx", "settings.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

// TS: packages/harness-fx/src/fx-subscription.test.ts :: resolveFxModel > prefers the explicit model
func TestResolveFxModelPrefersExplicitModel(t *testing.T) {
	home := putFxSettings(t, `{"models":{"grok":"saved-grok"}}`)
	if got := resolveFxModel("grok", "explicit", home); got != "explicit" {
		t.Fatalf("got %q, want explicit", got)
	}
}

// TS: packages/harness-fx/src/fx-subscription.test.ts :: resolveFxModel > leaves the AI Gateway model to libfx
func TestResolveFxModelLeavesGatewayModelToLibfx(t *testing.T) {
	// The TS case has no settings file at all; a saved gateway model must
	// not be read either (models.gateway is ignored for the gateway).
	home := t.TempDir()
	if got := resolveFxModel("gateway", "", home); got != "" {
		t.Fatalf("got %q, want none", got)
	}
	home = putFxSettings(t, `{"models":{"gateway":"saved-gateway"},"gateway_model":"legacy"}`)
	if got := resolveFxModel("gateway", "", home); got != "" {
		t.Fatalf("gateway with saved settings: got %q, want none", got)
	}
}

// TS: packages/harness-fx/src/fx-subscription.test.ts :: resolveFxModel > uses the model saved for the subscription provider
func TestResolveFxModelUsesSavedSubscriptionModel(t *testing.T) {
	home := putFxSettings(t, `{"codex_model":"legacy-codex","grok_model":"legacy-grok","models":{"gateway":"saved-gateway","codex":"saved-codex"}}`)
	if got := resolveFxModel("codex", "", home); got != "saved-codex" {
		t.Fatalf("codex: got %q, want saved-codex", got)
	}
	if got := resolveFxModel("grok", "", home); got != "legacy-grok" {
		t.Fatalf("grok: got %q, want legacy-grok", got)
	}
}

// TS: packages/harness-fx/src/fx-subscription.test.ts :: resolveFxModel > returns undefined when no subscription model is set or saved
func TestResolveFxModelNoneSetOrSaved(t *testing.T) {
	home := putFxSettings(t, `{"models":{"gateway":"saved-gateway"}}`)
	if got := resolveFxModel("grok", "", home); got != "" {
		t.Fatalf("got %q, want none", got)
	}
}

// Beyond the TS cases: the saved-model fallback reads exactly what the TS
// function reads (`models?.[p] ?? settings?.[p_model]`, then a string that is
// not blank after trim), and an absent or malformed file is never an error.
func TestResolveFxModelSavedValueRules(t *testing.T) {
	tests := []struct {
		name, file, want string
		noFile           bool
	}{
		{name: "no file", noFile: true},
		{name: "empty file", file: ``},
		{name: "not json", file: `{not json`},
		{name: "array", file: `["codex"]`},
		{name: "string", file: `"saved"`},
		{name: "null", file: `null`},
		{name: "__proto__ key rejects the document", file: `{"__proto__":{"x":1},"models":{"codex":"saved"}}`},
		{name: "models not an object uses legacy", file: `{"models":"x","codex_model":"legacy"}`, want: "legacy"},
		{name: "models array uses legacy", file: `{"models":["a"],"codex_model":"legacy"}`, want: "legacy"},
		{name: "models.codex null falls to legacy", file: `{"models":{"codex":null},"codex_model":"legacy"}`, want: "legacy"},
		{name: "models.codex absent falls to legacy", file: `{"models":{"grok":"g"},"codex_model":"legacy"}`, want: "legacy"},
		{name: "models wins over legacy", file: `{"models":{"codex":"new"},"codex_model":"legacy"}`, want: "new"},
		{name: "blank models.codex does not fall to legacy", file: `{"models":{"codex":"  "},"codex_model":"legacy"}`},
		{name: "empty models.codex does not fall to legacy", file: `{"models":{"codex":""},"codex_model":"legacy"}`},
		{name: "non-string models.codex does not fall to legacy", file: `{"models":{"codex":7},"codex_model":"legacy"}`},
		{name: "non-string legacy", file: `{"codex_model":true}`},
		{name: "value is returned untrimmed", file: `{"models":{"codex":" spaced "}}`, want: " spaced "},
		{name: "other provider ignored", file: `{"models":{"grok":"g"},"grok_model":"g2"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			if !tt.noFile {
				home = putFxSettings(t, tt.file)
			}
			if got := resolveFxModel("codex", "", home); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
	t.Run("settings.json is a directory", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".fx", "settings.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		if got := resolveFxModel("codex", "", home); got != "" {
			t.Fatalf("got %q, want none", got)
		}
	})
}

// A session on a subscription resolves the saved model at the point the
// runtime options are built (TS fx-session.ts: resolveFxModel before
// createFxRuntime), an explicit turn model wins, and a missing file leaves
// the model to libfx.
func TestLibfxSessionResolvesSavedSubscriptionModel(t *testing.T) {
	run := func(t *testing.T, provider, file, turnModel string, noFile bool) string {
		t.Helper()
		h, m := newMockHarness(t, Settings{Auth: harness.AuthMode(harness.AuthModeDirect)})
		if noFile {
			h.homeDir = t.TempDir()
		} else {
			h.homeDir = putFxSettings(t, file)
		}
		stubSubscription(h, provider, staticSubscription(provider))
		s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "saved-model"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.DoDestroy(context.Background()) //nolint:errcheck
		if err := doTurn(t, s, harness.PromptTurnOptions{TurnSettings: harness.TurnSettings{Model: turnModel}, Prompt: harness.TextPrompt("test")}); err != nil {
			t.Fatal(err)
		}
		opts := m.opts()
		if len(opts) != 1 {
			t.Fatalf("runtimes %d", len(opts))
		}
		return opts[0].Model
	}
	const file = `{"models":{"codex":"saved-codex"},"grok_model":"legacy-grok"}`
	if got := run(t, "codex", file, "", false); got != "saved-codex" {
		t.Errorf("codex saved: %q", got)
	}
	if got := run(t, "grok", file, "", false); got != "legacy-grok" {
		t.Errorf("grok legacy: %q", got)
	}
	if got := run(t, "codex", file, "explicit", false); got != "explicit" {
		t.Errorf("explicit: %q", got)
	}
	if got := run(t, "codex", "", "", true); got != "" {
		t.Errorf("no file: %q", got)
	}
	if got := run(t, "codex", "{broken", "", false); got != "" {
		t.Errorf("malformed file: %q", got)
	}
}

// A Gateway session never reads the saved subscription model.
func TestLibfxGatewaySessionIgnoresSavedModel(t *testing.T) {
	h, m := newMockHarness(t, Settings{})
	h.homeDir = putFxSettings(t, `{"models":{"codex":"saved-codex","gateway":"g"},"codex_model":"x"}`)
	s, err := h.DoStart(context.Background(), startOpts(newFakeSandbox(), "gateway-model"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DoDestroy(context.Background()) //nolint:errcheck
	if err := doTurn(t, s, harness.PromptTurnOptions{Prompt: harness.TextPrompt("test")}); err != nil {
		t.Fatal(err)
	}
	if got := m.opts()[0].Model; got != "" {
		t.Fatalf("gateway model %q", got)
	}
}
