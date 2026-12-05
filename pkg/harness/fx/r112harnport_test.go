package fx

import "testing"

// TS 8728f4d47d class: MCP server header values are data; the parsed
// configuration keeps them byte for byte (no "!cmd", $VAR or ${VAR} handling).
func TestR112harnportMCPHeaderValuesAreLiteral(t *testing.T) {
	t.Setenv("HARNESS_R112_SECRET", "expanded-secret")
	for _, v := range []string{
		"!printf command-ran", "$HARNESS_R112_SECRET", "tenant-${HARNESS_R112_SECRET}", "$!literal-$$HARNESS_R112_SECRET",
		"$(printf command-ran)", "{env:HARNESS_R112_SECRET}",
	} {
		cfg, err := parseFxMCPServerConfig("docs", map[string]any{
			"type": "http", "url": "https://mcp.example.com/mcp", "headers": map[string]any{"X-Tenant": v},
		})
		if err != nil {
			t.Fatal(err)
		}
		if cfg == nil || cfg.Headers["X-Tenant"] != v {
			t.Errorf("header %q parsed as %+v", v, cfg)
		}
	}
}
