package policy

import "github.com/digitallysavvy/go-ai/pkg/provider/types"

// NormalizeOPADecision normalizes OPA decision payloads into the SDK approval
// status object form. It is a whitelist: only these shapes mean something, and
// every other value is denied (fail closed, one default):
//
//   - {"decision": "allow"|"deny"|"requires-approval"|"not-applicable", "reason"?}
//     (the only way to say "no opinion" is the explicit "not-applicable")
//   - legacy {"allow": bool, "reason"?} (when "decision" is absent or null)
//
// Extra members are ignored (TS does the same). A "decision" that is present
// but not one of the four words, a "decision" that approves while "allow" is
// false, and an answer with neither member are denied. nil (no result: the
// queried path is undefined, a mistyped path or an unloaded policy) is denied
// too: an enforced policy that says nothing must not let the call run. TS
// treats it as not-applicable; Go fails closed (security).
func NormalizeOPADecision(result any) PolicyDecision {
	if result == nil {
		return PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "policy returned no result"}
	}
	var decision any
	var hasDecision bool
	switch m := result.(type) {
	case map[string]any:
		decision, hasDecision = m["decision"]
	case map[string]string:
		var s string
		s, hasDecision = m["decision"]
		decision = s
	case map[string]bool:
		// only the legacy {"allow": bool} shape
	default:
		return unrecognizedOPADecision()
	}
	reason, _ := recordString(result, "reason")
	allow, hasAllow := recordBool(result, "allow")
	if hasDecision && decision != nil {
		word, ok := decision.(string)
		if !ok {
			return unrecognizedOPADecision()
		}
		switch word {
		case "allow":
			if hasAllow && !allow {
				return unrecognizedOPADecision()
			}
			return PolicyDecision{Type: types.ToolApprovalStatusApproved, Reason: reason}
		case "deny":
			return PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: reason}
		case "requires-approval":
			return PolicyDecision{Type: types.ToolApprovalStatusUserApproval, Reason: reason}
		case "not-applicable":
			return PolicyDecision{Type: types.ToolApprovalStatusNotApplicable}
		default:
			return unrecognizedOPADecision()
		}
	}
	if hasAllow {
		if allow {
			return PolicyDecision{Type: types.ToolApprovalStatusApproved, Reason: reason}
		}
		return PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: reason}
	}
	return unrecognizedOPADecision()
}

func unrecognizedOPADecision() PolicyDecision {
	return PolicyDecision{Type: types.ToolApprovalStatusDenied, Reason: "unrecognized OPA policy decision"}
}
