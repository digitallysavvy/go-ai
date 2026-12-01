package opencode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS 8728f4d47d (harness-pi): a caller-supplied credential or header value is
// data. Pi's resolver ran "!cmd" values as shell commands and interpolated
// $VAR / ${VAR}; Go has no such resolver, so these values must reach the
// adapter's environment byte for byte, even when the host environment holds
// a variable of that name.
var r112harnportLiterals = []string{
	"!printf command-ran",
	"$HARNESS_R112_SECRET",
	"tenant-${HARNESS_R112_SECRET}",
	"$!literal-$$HARNESS_R112_SECRET",
	"$(printf command-ran)",
	"`printf command-ran`",
	"~/secret",
	"%HARNESS_R112_SECRET%",
	"{env:HARNESS_R112_SECRET}",
	"{file:/etc/passwd}",
}

func TestR112harnportOpenCodeEnvironmentValuesAreLiteral(t *testing.T) {
	t.Setenv("HARNESS_R112_SECRET", "expanded-secret")
	for _, v := range r112harnportLiterals {
		env := resolveEnv(harness.AuthEnvironment(map[string]string{
			"OPENAI_API_KEY": v, "OPENAI_BASE_URL": v, "OPENAI_ORGANIZATION": v, "OPENAI_PROJECT": v,
		}), "openai/gpt-5", "", nil)
		for _, k := range []string{"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENAI_ORGANIZATION", "OPENAI_PROJECT"} {
			if env[k] != v {
				t.Errorf("%s = %q, want the literal %q", k, env[k], v)
			}
		}
		env = resolveEnv(harness.AuthEnvironment(map[string]string{
			"ANTHROPIC_API_KEY": v, "ANTHROPIC_AUTH_TOKEN": v, "ANTHROPIC_BASE_URL": v,
		}), "anthropic/claude-sonnet-4-5", "", nil)
		for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL"} {
			if env[k] != v {
				t.Errorf("%s = %q, want the literal %q", k, env[k], v)
			}
		}
	}
}
