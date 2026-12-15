package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func strSlice(v interface{}) []interface{} {
	out := []interface{}{}
	for _, s := range v.([]string) {
		out = append(out, s)
	}
	return out
}

func stringMap(v interface{}) (map[string]string, bool) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return nil, false
	}
	out := map[string]string{}
	for k, e := range m {
		s, ok := e.(string)
		if !ok {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}

func init() {
	addFile("ai", "src/util/data-url.test.ts", PureSpec{Adapters: map[string]PureFn{
		"getTextFromDataUrl": func(args []interface{}) (interface{}, error) {
			s, ok := arg(args, 0).(string)
			if !ok {
				return nil, argErr("getTextFromDataUrl", arg(args, 0))
			}
			t, err := ai.GetTextFromDataURL(s)
			if err != nil {
				return nil, tsNamedErr(err)
			}
			return t, nil
		},
	}})

	addFile("ai", "src/logger/deprecations.test.ts", PureSpec{Adapters: map[string]PureFn{
		"getDeprecationCode": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("getDeprecationCode", arg(args, 0))
			}
			if err := onlyKeys(o, "setting", "provider"); err != nil {
				return nil, err
			}
			set, _ := o["setting"].(string)
			prov, _ := o["provider"].(string)
			return ai.GetDeprecationCode(set, prov), nil
		},
	}})

	addFile("ai", "src/generate-text/sum-token-counts.test.ts", PureSpec{NeedsHook: map[string]string{
		"sumTokenCounts": "pkg/ai.sumTokenCounts (performance.go:27) is unexported (core area)",
	}})

	addFile("ai", "src/generate-text/tool-fingerprint.test.ts", PureSpec{Adapters: map[string]PureFn{
		"jsonSchema": func([]interface{}) (interface{}, error) { return nil, untranslatable("test-setup helper call") },
		"fingerprintTools": func(args []interface{}) (interface{}, error) {
			tm, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("fingerprintTools", arg(args, 0))
			}
			tools, err := recordedToolsToGo(tm)
			if err != nil {
				return nil, err
			}
			out, err := ai.FingerprintTools(tools)
			if err != nil {
				return nil, tsNamedErr(err)
			}
			m := map[string]interface{}{}
			for k, v := range out {
				m[k] = v
			}
			return m, nil
		},
		"detectToolDrift": func(args []interface{}) (interface{}, error) {
			cur, ok1 := stringMap(arg(args, 0))
			base, ok2 := stringMap(arg(args, 1))
			if !ok1 || !ok2 {
				return nil, argErr("detectToolDrift", arg(args, 0))
			}
			d := ai.DetectToolDrift(cur, base)
			return map[string]interface{}{"added": strSlice(d.Added), "removed": strSlice(d.Removed), "changed": strSlice(d.Changed)}, nil
		},
	}})

	addFile("ai", "src/util/create-id-map.test.ts", PureSpec{NoGo: map[string]string{
		"createIdMap": "TS null-prototype object guarding against prototype keys; Go maps have exact keys (closest: pkg/ai/collect_tool_approvals.go:79 comment); proposal na",
	}})
	addFile("ai", "src/telemetry/get-request-origin.test.ts", PureSpec{NoGo: map[string]string{
		"sanitizeRequestMetadata": "no Go function sanitizes a {body,url} request record; the origin rule is pkg/internal/urlnorm/origin.go:38 RequestOrigin, used inline at pkg/ai/stream.go:6710 streamRequestOrigin; proposal gap if request metadata is exposed",
	}})
	addFile("ai", "src/ui-message-stream/get-response-ui-message-id.test.ts", PureSpec{NeedsHook: map[string]string{
		"getResponseUIMessageId": "pkg/ai.responseUIMessageIDOK (ui_message_stream.go:1745) is unexported (core area)",
	}})
	addFile("ai", "src/types/usage.test.ts", PureSpec{Adapters: deferred("TS LanguageModelUsage (nested inputTokenDetails) vs flat Go types.Usage (usage.go:66 Usage.Add): the layouts differ, no exact rendering is wired", "createNullLanguageModelUsage", "addLanguageModelUsage")})
	addFile("ai", "src/generate-text/validate-tool-context.test.ts", PureSpec{NeedsHook: map[string]string{
		"validateToolContext": "pkg/ai.validateToolContext (tool_approval.go:405) is unexported (core area)",
	}})
	addFile("ai", "src/generate-text/resolve-tool-approval.test.ts", PureSpec{NeedsHook: map[string]string{
		"resolveToolApproval": "pkg/ai.resolveToolApproval (tool_approval.go:105) is unexported (core area)",
	}})
	addFile("ai", "src/prompt/cross-realm-content.node.test.ts", PureSpec{NoGo: map[string]string{
		"isUint8Array":  "cross-realm (node vm) typed-array check; Go has one []byte type; proposal na",
		"isArrayBuffer": "cross-realm (node vm) ArrayBuffer check; no Go counterpart; proposal na",
	}})
	addFile("ai", "internal/index.test.ts", PureSpec{NoGo: map[string]string{
		"prepareLanguageModelCallOptions": "no single Go function validates all call settings; closest pkg/agent/tool_concurrency.go:38 validateAgentMaxOutputTokens; proposal gap (see scale 2 ruling table)",
	}})
	addFile("ai", "src/generate-text/tool-call-concurrency.test.ts", PureSpec{
		NeedsHook: map[string]string{"prepareToolCallConcurrency": "pkg/ai.prepareToolCallConcurrency (tool_call_concurrency.go:16) is unexported (core area)"},
		NoGo:      map[string]string{"mapWithConcurrency": "no Go function maps a list with a concurrency limit; the tool loop does it inline in pkg/ai/generate.go; proposal na"},
	})
	addFile("ai", "src/generate-text/steering.test.ts", PureSpec{
		NeedsHook: map[string]string{"startSteeringRun": "pkg/ai.startSteeringRun (steering.go:268) is unexported (core area)"},
		Adapters:  deferred("steering objects hold callbacks and queues driven by the stream runtime", "createSteering"),
	})

	addFile("ai", "src/generate-text/output.test.ts", PureSpec{
		NoGo: map[string]string{"getErrorMessage": "getErrorMessage of @ai-sdk/provider; no Go counterpart (see scale 2 ruling table); proposal na"},
		Adapters: mergeAdapters(deferred("Output factories, zod schemas and the schema validators are TS objects with no Go form here", "object", "array", "choice", "json", "jsonSchema", "safeValidateTypes", "safeParseJSON"),
			map[string]PureFn{"parsePartialJson": func(args []interface{}) (interface{}, error) {
				var res jsonparser.ParseResult
				switch s := arg(args, 0).(type) {
				case string:
					res = jsonparser.ParsePartialJSON(s)
				case Undefined:
					return nil, untranslatable("undefined input: the Go entry takes a string")
				default:
					return nil, argErr("parsePartialJson", s)
				}
				m := map[string]interface{}{"state": string(res.State)}
				if res.Value != nil {
					m["value"] = FromGo(res.Value)
				}
				return m, nil
			}}),
	})

	why := "driven by spies, mocks, streams, telemetry channels or timers (the spy / mock / stream design job)"
	addFile("ai", "src/generate-text/citations.test.ts", PureSpec{Adapters: deferred(why, "createAsyncIterableStream", "validateUIMessages", "generateText", "streamText", "notify", "convertToModelMessages", "wrapLanguageModel", "simulateStreamingMiddleware", "collectToolApprovals", "createNullLanguageModelUsage", "openTelemetryChannelSpanContext")})
	addFile("ai", "src/middleware/extract-reasoning-middleware.test.ts", PureSpec{Adapters: deferred(why, "generateText", "createAsyncIterableStream", "notify", "extractReasoningMiddleware", "wrapLanguageModel", "streamText", "collectToolApprovals", "createNullLanguageModelUsage", "openTelemetryChannelSpanContext")})
	addFile("ai", "src/tool-search/tool-search.test.ts", PureSpec{Adapters: deferred(why, "generateText", "notify", "toolSearch", "createAsyncIterableStream", "streamLanguageModelCall", "streamText", "isStepCount", "collectToolApprovals", "createNullLanguageModelUsage", "openTelemetryChannelSpanContext")})
	addFile("ai", "src/ui/direct-chat-transport.test.ts", PureSpec{Adapters: deferred(why, "notify", "validateUIMessagesForAgent", "convertToModelMessages", "createDefaultStopCondition", "mergeCallbacks", "withUserAgentSuffix", "streamText", "openTelemetryChannelSpanContext", "generateText", "createAsyncIterableStream", "collectToolApprovals", "createNullLanguageModelUsage")})
	addFile("ai", "src/ui/http-chat-transport.test.ts", PureSpec{Adapters: deferred(why, "resolve", "normalizeHeaders")})
	addFile("ai", "src/ui/websocket-chat-transport.test.ts", PureSpec{Adapters: deferred(why, "resolve", "normalizeHeaders", "toWebSocketUrl", "getWebSocketConstructor", "generateId", "waitForWebSocketBufferDrain", "readWebSocketMessageText", "safeParseJSON", "safeValidateTypes", "delay", "safeValidateWebSocketChatTransportRequest")})
	addFile("ai", "src/telemetry/telemetry-registry.test.ts", PureSpec{Adapters: deferred("global registry state mutated by the test", "registerTelemetry", "getGlobalTelemetryIntegrations")})
}

var _ = types.Tool{}
