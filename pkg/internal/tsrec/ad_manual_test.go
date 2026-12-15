package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/mcp"
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/tui"
)

// manualAdapters holds the hand-written adapters of the non-ai families, by
// TS test file (relative to the package) then unit name. ad_zz_bulk_test.go
// builds one table per file from it and classifies every other recorded unit.
var manualAdapters = map[string]map[string]PureFn{}

func manual(pkg, file string, m map[string]PureFn) { manualAdapters[pkg+"|"+file] = m }

func normalizeOPA() map[string]PureFn {
	return map[string]PureFn{
		"normalizeOpaDecision": func(args []interface{}) (interface{}, error) {
			var in interface{} = arg(args, 0)
			if _, u := in.(Undefined); u {
				in = nil
			}
			d := policy.NormalizeOPADecision(jsonable(in))
			m := map[string]interface{}{"type": string(d.Type)}
			if d.Reason != "" {
				m["reason"] = d.Reason
			}
			return m, nil
		},
	}
}

func init() {
	manual("policy-opa", "src/opa/normalize-opa-decision.test.ts", normalizeOPA())
	manual("policy-opa", "src/opa/opa-policy.test.ts", normalizeOPA())
	manual("policy-opa", "src/wrap-mcp-tools.test.ts", normalizeOPA())

	manual("gateway", "src/gateway-realtime-auth.test.ts", map[string]PureFn{
		"getGatewayRealtimeProtocols": func(args []interface{}) (interface{}, error) {
			tok, ok := arg(args, 0).(string)
			if !ok {
				return nil, argErr("getGatewayRealtimeProtocols", arg(args, 0))
			}
			team := ""
			if o, ok := arg(args, 1).(map[string]interface{}); ok {
				if err := onlyKeys(o, "teamIdOrSlug"); err != nil {
					return nil, err
				}
				team, _ = o["teamIdOrSlug"].(string)
			}
			out := []interface{}{}
			for _, p := range gateway.GetGatewayRealtimeProtocols(tok, team) {
				out = append(out, p)
			}
			return out, nil
		},
		"getGatewayRealtimeTeamIdOrSlug": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, untranslatable("the Go entry takes a string; a null or undefined header has no Go form")
			}
			if t := gateway.GetGatewayRealtimeTeamIDOrSlug(s); t != "" {
				return t, nil
			}
			return Undefined{}, nil
		},
		"getGatewayRealtimeAuthToken": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, untranslatable("the Go entry takes a string; a null or undefined header has no Go form")
			}
			if t := gateway.GetGatewayRealtimeAuthToken(s); t != "" {
				return t, nil
			}
			return Undefined{}, nil
		},
	})

	manual("anthropic", "src/supports-native-structured-output-schema.test.ts", map[string]PureFn{
		"supportsNativeStructuredOutputSchema": func(args []interface{}) (interface{}, error) {
			return anthropic.SupportsNativeStructuredOutputSchema(jsonable(arg(args, 0))), nil
		},
	})

	manual("tui", "src/tui/markdown.test.ts", map[string]PureFn{
		"renderMarkdown": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, argErr("renderMarkdown", arg(args, 0))
			}
			return tui.RenderMarkdown(s), nil
		},
	})

	manual("mcp", "src/tool/mcp-http-headers.test.ts", map[string]PureFn{
		"encodeMCPHeaderValue": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, argErr("encodeMCPHeaderValue", arg(args, 0))
			}
			return mcp.EncodeMCPHeaderValue(s), nil
		},
		"getMCPToolHeaderBindings": func(args []interface{}) (interface{}, error) {
			b, err := mcp.GetMCPToolHeaderBindings(jsonable(arg(args, 0)))
			if err != nil {
				return map[string]interface{}{"success": false, "error": err.Error()}, nil
			}
			list := []interface{}{}
			for _, x := range b {
				path := []interface{}{}
				for _, p := range x.Path {
					path = append(path, p)
				}
				list = append(list, map[string]interface{}{"headerName": x.HeaderName, "path": path, "valueType": string(x.ValueType)})
			}
			return map[string]interface{}{"success": true, "bindings": list}, nil
		},
	})
}
