package tsrec

import (
	"errors"
	"math"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

func floatArg(v interface{}) (float64, bool) { return isNum(v) }

func floats(v interface{}) ([]float64, bool) {
	l, ok := v.([]interface{})
	if !ok {
		return nil, false
	}
	out := make([]float64, len(l))
	for i, e := range l {
		f, ok := floatArg(e)
		if !ok {
			return nil, false
		}
		out[i] = f
	}
	return out, true
}

func reasoningLevel(v interface{}) *types.ReasoningLevel {
	if s, ok := v.(string); ok {
		l := types.ReasoningLevel(s)
		return &l
	}
	return nil
}

func init() {
	pureFiles = append(pureFiles,
		pureFile{Pkg: "ai", TestFile: "src/ui/last-assistant-message-is-complete-with-approval-responses.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"lastAssistantMessageIsCompleteWithApprovalResponses": lastAssistantAdapter(ai.LastAssistantMessageIsCompleteWithApprovalResponses),
		}}},
		pureFile{Pkg: "ai", TestFile: "src/util/cosine-similarity.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"cosineSimilarity": func(args []interface{}) (interface{}, error) {
				a, ok1 := floats(arg(args, 0))
				b, ok2 := floats(arg(args, 1))
				if !ok1 || !ok2 {
					return nil, untranslatable("vectors are not number lists")
				}
				return ai.CosineSimilarity(a, b)
			},
		}}},
		pureFile{Pkg: "provider-utils", TestFile: "src/secure-json-parse.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"secureJsonParse": func(args []interface{}) (interface{}, error) {
				s, ok := arg(args, 0).(string)
				if !ok {
					return nil, argErr("secureJsonParse", arg(args, 0))
				}
				v, ok := prompt.SecureJSONParse(s)
				if !ok {
					return nil, errors.New("secureJsonParse rejected the document")
				}
				return v, nil
			},
		}}},
		pureFile{Pkg: "provider-utils", TestFile: "src/map-reasoning-to-provider.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"isCustomReasoning": func(args []interface{}) (interface{}, error) {
				return providerutils.IsCustomReasoning(reasoningLevel(arg(args, 0))), nil
			},
			"mapReasoningToProviderEffort": func(args []interface{}) (interface{}, error) {
				o, ok := arg(args, 0).(map[string]interface{})
				if !ok {
					return nil, argErr("mapReasoningToProviderEffort", arg(args, 0))
				}
				m := map[types.ReasoningLevel]string{}
				em, _ := o["effortMap"].(map[string]interface{})
				for k, v := range em {
					s, _ := v.(string)
					m[types.ReasoningLevel(k)] = s
				}
				var warnings []types.Warning
				var poe *string
				if s, ok := o["providerOptionsEffort"].(string); ok {
					poe = &s
				}
				out, ok := providerutils.MapReasoningToProviderEffort(reasoningLevel(o["reasoning"]), m, poe, &warnings)
				if !ok {
					return Undefined{}, nil
				}
				return out, nil
			},
			"mapReasoningToProviderBudget": func(args []interface{}) (interface{}, error) {
				o, ok := arg(args, 0).(map[string]interface{})
				if !ok {
					return nil, argErr("mapReasoningToProviderBudget", arg(args, 0))
				}
				if err := onlyKeys(o, "reasoning", "maxOutputTokens", "maxReasoningBudget", "minReasoningBudget", "budgetPercentages", "warnings"); err != nil {
					return nil, err
				}
				var opts providerutils.ReasoningBudgetOptions
				if f, ok := floatArg(o["maxOutputTokens"]); ok {
					opts.MaxOutputTokens = int(f)
				}
				if f, ok := floatArg(o["maxReasoningBudget"]); ok {
					opts.MaxReasoningBudget = int(f)
				}
				if f, ok := floatArg(o["minReasoningBudget"]); ok {
					n := int(f)
					opts.MinReasoningBudget = &n
				}
				if bp, ok := o["budgetPercentages"].(map[string]interface{}); ok {
					opts.BudgetPercentages = map[types.ReasoningLevel]float64{}
					for k, v := range bp {
						f, _ := floatArg(v)
						opts.BudgetPercentages[types.ReasoningLevel(k)] = f
					}
				}
				var warnings []types.Warning
				lv := reasoningLevel(o["reasoning"])
				if lv == nil {
					return nil, untranslatable("reasoning is not a string")
				}
				n := providerutils.MapReasoningToProviderBudget(*lv, opts, &warnings)
				if math.IsNaN(float64(n)) {
					return nil, errors.New("NaN")
				}
				return float64(n), nil
			},
		}}},
		pureFile{Pkg: "ai", TestFile: "src/generate-text/tool-approval-signature.test.ts", Spec: PureSpec{
			Adapters: map[string]PureFn{
				"signToolApproval": func(args []interface{}) (interface{}, error) {
					o, ok := arg(args, 0).(map[string]interface{})
					if !ok {
						return nil, argErr("signToolApproval", arg(args, 0))
					}
					if err := onlyKeys(o, "secret", "approvalId", "toolCallId", "toolName", "input"); err != nil {
						return nil, err
					}
					secret, err := secretBytes(o["secret"])
					if err != nil {
						return nil, err
					}
					id, _ := o["approvalId"].(string)
					cid, _ := o["toolCallId"].(string)
					tn, _ := o["toolName"].(string)
					return ai.SignToolApproval(secret, id, cid, tn, jsonable(o["input"]))
				},
				"verifyToolApprovalSignature": func(args []interface{}) (interface{}, error) {
					o, ok := arg(args, 0).(map[string]interface{})
					if !ok {
						return nil, argErr("verifyToolApprovalSignature", arg(args, 0))
					}
					if err := onlyKeys(o, "secret", "signature", "approvalId", "toolCallId", "toolName", "input"); err != nil {
						return nil, err
					}
					secret, err := secretBytes(o["secret"])
					if err != nil {
						return nil, err
					}
					sig, _ := o["signature"].(string)
					id, _ := o["approvalId"].(string)
					cid, _ := o["toolCallId"].(string)
					tn, _ := o["toolName"].(string)
					return ai.VerifyToolApprovalSignature(secret, sig, id, cid, tn, jsonable(o["input"]))
				},
			},
			NeedsHook: map[string]string{
				"hashCanonical": "pkg/ai.hashCanonical (tool_approval_signature.go) is unexported",
				"toBase64url":   "TS test helper over node:crypto bytes; the Go base64url encoding is inline in pkg/ai.SignToolApproval (no function)",
			},
		}},
	)
}

func secretBytes(v interface{}) ([]byte, error) {
	switch s := v.(type) {
	case string:
		return []byte(s), nil
	case []byte:
		return s, nil
	}
	return nil, untranslatable("secret is %T", v)
}
