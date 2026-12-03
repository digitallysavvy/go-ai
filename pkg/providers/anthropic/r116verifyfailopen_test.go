package anthropic

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
)

// Contract: a provider tool's restriction (domain lists, max uses, allowed
// callers) given in ProviderArgs under ANY spelling reaches the wire at least
// as restrictive, or the call fails. A silently dropped restriction is a
// widening.
func TestR116verifyfailopenAnthropicProviderArgsRestrictions(t *testing.T) {
	ids := []string{"web_search_20250305", "web_search_20260209", "web_search_20260318", "web_fetch_20250910", "web_fetch_20260209", "web_fetch_20260318"}
	type spell struct{ key, wire string }
	restr := []struct {
		camel, snake, wire string
		val                interface{}
	}{
		{"allowedDomains", "allowed_domains", "allowed_domains", []interface{}{"a.example"}},
		{"blockedDomains", "blocked_domains", "blocked_domains", []interface{}{"b.example"}},
		{"maxUses", "max_uses", "max_uses", float64(1)},
	}
	for _, id := range ids {
		for _, r := range restr {
			for _, key := range []string{r.camel, r.snake, strings.ToUpper(r.camel[:1]) + r.camel[1:], strings.ReplaceAll(r.snake, "_", "-"), r.camel + "s", strings.ToLower(r.camel)} {
				name := fmt.Sprintf("%s/%s", id, key)
				t.Run(name, func(t *testing.T) {
					tool := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: "anthropic." + id, Name: "x", ProviderArgs: map[string]interface{}{key: r.val}}
					p := prepareTools(prepareToolsOptions{tools: []types.Tool{tool}})
					if p.err != nil {
						return
					}
					for _, w := range p.tools {
						if _, ok := w[r.wire]; ok {
							return
						}
					}
					if len(p.warnings) > 0 && len(p.tools) == 0 {
						return
					}
					b, _ := json.Marshal(p.tools)
					t.Errorf("restriction %s=%v silently dropped: wire %s", key, r.val, b)
				})
			}
		}
	}
}

// Differential: every constructor tool, rebuilt from its own ProviderArgs only
// (the serialized form), still restores: strict decoding must not reject the
// SDK's own spelling.
func TestR116verifyfailopenAnthropicConstructorArgsRoundTrip(t *testing.T) {
	n := 3
	b := true
	loc := &tools.WebSearchUserLocation{Type: "approximate", City: "c", Region: "r", Country: "US", Timezone: "UTC"}
	cites := &tools.WebFetchCitations{Enabled: true}
	cases := []types.Tool{
		tools.WebSearch20250305(tools.WebSearch20260209Config{MaxUses: &n, AllowedDomains: []string{"a"}, BlockedDomains: []string{"b"}, UserLocation: loc}),
		tools.WebSearch20260209(tools.WebSearch20260209Config{MaxUses: &n, AllowedDomains: []string{"a"}, BlockedDomains: []string{"b"}, UserLocation: loc}),
		tools.WebSearch20260318(tools.WebSearch20260318Config{MaxUses: &n, AllowedDomains: []string{"a"}, BlockedDomains: []string{"b"}, UserLocation: loc, ResponseInclusion: "none"}),
		tools.WebFetch20250910(tools.WebFetch20260209Config{MaxUses: &n, AllowedDomains: []string{"a"}, BlockedDomains: []string{"b"}, Citations: cites, MaxContentTokens: &n}),
		tools.WebFetch20260209(tools.WebFetch20260209Config{MaxUses: &n, AllowedDomains: []string{"a"}, BlockedDomains: []string{"b"}, Citations: cites, MaxContentTokens: &n}),
		tools.WebFetch20260318(tools.WebFetch20260318Config{MaxUses: &n, AllowedDomains: []string{"a"}, BlockedDomains: []string{"b"}, Citations: cites, MaxContentTokens: &n, UseCache: &b, ResponseInclusion: "none"}),
		tools.Computer20251124(tools.Computer20251124Args{DisplayWidthPx: 1, DisplayHeightPx: 2, DisplayNumber: &n, EnableZoom: true}),
		tools.Computer20250124(tools.Computer20241022Args{DisplayWidthPx: 1, DisplayHeightPx: 2, DisplayNumber: &n}),
		tools.TextEditor20250728(tools.TextEditor20250728Args{MaxCharacters: &n}),
		tools.Advisor20260301(tools.Advisor20260301Args{Model: "m", MaxUses: &n, MaxTokens: &n, Caching: &tools.Advisor20260301Caching{Type: "ephemeral", TTL: "5m"}}),
	}
	for _, c := range cases {
		args := c.ProviderArgs
		if len(args) == 0 {
			t.Errorf("%s: no ProviderArgs", c.Name)
			continue
		}
		stripped := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: ProviderToolID(c), Name: "x", ProviderArgs: args}
		if _, err := restoreProviderToolOptions(stripped); err != nil {
			t.Errorf("%s: own ProviderArgs rejected: %v (%v)", c.Name, err, args)
		}
	}
}

// Contract: a function tool's allowedCallers / deferLoading in the anthropic
// provider-options map reaches the wire, or the call fails.
func TestR116verifyfailopenAnthropicToolOptionSpellings(t *testing.T) {
	for _, key := range []string{"allowedCallers", "allowed_callers", "AllowedCallers", "allowedCaller", "allowed-callers"} {
		tool := types.Tool{Type: types.ToolTypeFunction, Name: "f", Description: "d", Parameters: map[string]interface{}{"type": "object"},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{key: []interface{}{"direct"}}}}
		p := prepareTools(prepareToolsOptions{tools: []types.Tool{tool}})
		if p.err != nil {
			continue
		}
		if _, ok := p.tools[0]["allowed_callers"]; !ok {
			t.Errorf("%s: allowedCallers silently dropped: %v", key, p.tools[0])
		}
	}
}

func TestR116verifyfailopenAnthropicAllowedCallersTypes(t *testing.T) {
	for name, v := range map[string]interface{}{"string": "direct", "number": float64(1), "mixed": []interface{}{"direct", float64(1)}, "object": map[string]interface{}{"a": 1}} {
		tool := types.Tool{Type: types.ToolTypeFunction, Name: "f", Parameters: map[string]interface{}{"type": "object"},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"allowedCallers": v}}}
		if p := prepareTools(prepareToolsOptions{tools: []types.Tool{tool}}); p.err == nil {
			t.Errorf("allowedCallers %s accepted: %v", name, p.tools)
		}
	}
	for _, v := range []interface{}{[]interface{}{"direct"}, []interface{}{}, []string{"direct"}} {
		tool := types.Tool{Type: types.ToolTypeFunction, Name: "f", Parameters: map[string]interface{}{"type": "object"},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"allowedCallers": v, "deferLoading": true, "eagerInputStreaming": true, "cacheControl": map[string]interface{}{"type": "ephemeral"}}}}
		p := prepareTools(prepareToolsOptions{tools: []types.Tool{tool}})
		if p.err != nil || p.tools[0]["allowed_callers"] == nil {
			t.Errorf("documented spelling %v rejected or dropped: %v %v", v, p.err, p.tools)
		}
	}
}
