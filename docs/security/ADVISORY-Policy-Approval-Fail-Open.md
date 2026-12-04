---
title: "Security Advisory: Policy Shadow and WrapMCPTools Ignored Some Approval Functions"
description: "Security advisory for the Go AI SDK: policy.Shadow and policy.WrapMCPTools did not call approval functions passed in some Go forms, so an enforced policy let the tool run. Affected versions, the fix in v0.6.0 and the workaround for v0.5.x."
---

# Security Advisory: Policy Shadow and WrapMCPTools Ignored Some Approval Functions

**Status:** Fixed in v0.6.0
**Severity:** High
**CVE:** None assigned
**Affected Versions:** v0.5.0, v0.5.1, v0.5.2, v0.5.3
**Fixed in:** v0.6.0

## Summary

`policy.Shadow` and `policy.WrapMCPTools` decide tool approvals from an approval value you pass them. In the affected versions they recognised only the named approval function types (`types.GenericToolApprovalFunc`, `types.SingleToolApprovalFunc`, `types.ToolApprovalFunc`) and untyped per-tool maps. An approval given in another Go form matched none of their cases and was never called. With `policy.ShadowOptions{Enforce: true}` the decision then became not-applicable and the tool ran, even when the function would have denied it. `policy.WrapMCPTools` gave such a tool its fallback approval instead.

## Affected forms

These approval values were ignored:

- an unnamed function literal, a declared function or a method value passed directly, without a conversion to a named type;
- a typed per-tool map, such as `map[string]types.GenericToolApprovalFunc` or a map of function literals;
- a static status inside such a typed map;
- a function that returned a status other than `approved`, `denied`, `user-approval` and `not-applicable`;
- an approval value of any other type;
- a per-tool decision object whose `type` is not a status string: a number, a boolean, a list, another named string type, or the typed constant `types.ToolApprovalStatusDenied` (a named type, not a plain string);
- a decision object with no `type` member, such as `{"status": "denied"}`, `{"Type": "denied"}` or `{"allow": false}`, or with an unknown `type`;
- a top-level static value passed to `policy.WrapMCPTools` (`"denied"`, a `types.ToolApprovalResult`, a `policy.PolicyDecision`): the value was ignored and every tool received the fallback status. With a fallback of `approved`, a static `denied` therefore approved every tool;
- a top-level static value passed to `policy.Shadow` that is an unknown status word (`"deny"`), a typed nil pointer or a value of another kind: it was read as no rule, so an enforced `Shadow` let the tool run;
- a typed per-tool map passed to `policy.WrapMCPTools`, such as `map[string]string` or `map[string]types.ToolApprovalStatus`: it was ignored and every tool received the fallback status;
- a per-tool entry of `policy.WrapMCPTools` that is a typed nil `*types.ToolApprovalResult` (`map[string]interface{}{"deploy": (*types.ToolApprovalResult)(nil)}`): it was passed on, `ai.GenerateText` read it as "not configured", and the tool ran with no approval whatever the fallback (`user-approval` or `denied`).

The OPA policy (`policy.OPAPolicy`, `policy.NewOPACapabilityMiddleware`) failed open in three more ways:

- an OPA answer with `"result": null` was read as "no opinion" (not-applicable);
- a malformed decision was partly trusted: `{"decision": "allow", "allow": false}` approved the call, and an unknown or non-string `decision` beside `"allow": true` approved it;
- a policy server that never answered held the call for ever, because there was no time limit. The call was never denied.

Each "not-applicable" result above lets an enforced `policy.Shadow` run the tool. The decision-object forms were measured end to end through `ai.GenerateText` on v0.5.3.

## Fix

In v0.6.0 both functions call every form: a function literal, declared function or method value is converted to its named type, and any map keyed by strings is a per-tool map. An unknown status denies the call with the reason `unknown tool approval status "<status>"`, and a value of an unsupported type denies it with `unsupported tool approval value of type <T>`. In audit mode (without `Enforce`) these denials are reported in the decision event like any other. A function that panics also denies. A typed nil per-tool entry in `policy.WrapMCPTools` is read as nil, so the tool gets the fallback status. In a per-tool map that `policy.WrapMCPTools` returns, a function or static status is passed on to `ai.GenerateText`, which fails the call with an error for an unknown status; the tool does not run in either case.

The further forms are handled like this in v0.6.0:

- A decision object is read through its `type` member. A typed status constant is accepted. A decision object that has members but no `type`, has a member other than `type` and `reason`, has a `type` that is not a string (or a `types.ToolApprovalStatus`), an unknown status word or the empty string, or has a `reason` that is not a string denies the call with a reason. An empty object, or a `type` of `nil`, means no rule.
- A top-level static value (`"denied"`, a `types.ToolApprovalResult`, a non-nil pointer to one, a `policy.PolicyDecision` with a known type) applies to every call in `Shadow` and to every tool in `WrapMCPTools`, exactly as `Shadow` reads it. An unknown or empty string, a named string type, a typed nil pointer and every other kind deny every call or tool. `WrapMCPTools` also honours the entry of each tool listed in a typed per-tool map.
- An OPA answer with no `result`, a null or non-object `result`, or an object with neither `decision` nor `allow` denies. Only `{"decision": "not-applicable"}` means no opinion. An approving `decision` that contradicts `"allow": false` denies, and so does an unknown or non-string `decision`, even beside `"allow": true`.
- Each OPA evaluation has a time limit (`OPAPolicyOptions.Timeout` and `CapabilityMiddlewareOptions.Timeout`, default `policy.DefaultPolicyTimeout`, 10 seconds). A timeout denies. A negative value turns the limit off.

## Workaround for v0.5.x

Convert the approval function to its named type before you pass it, use an untyped per-tool map, and return only the four documented status strings:

```go
package main

import (
	"github.com/digitallysavvy/go-ai/pkg/policy"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func main() {
	deny := func(o types.ToolApprovalOptions) types.ToolApprovalResult {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied}
	}
	// One function for every tool: convert it to the named type.
	_ = policy.Shadow(types.GenericToolApprovalFunc(deny), policy.ShadowOptions{Enforce: true})
	// Per tool: an untyped map whose values are named function types.
	_ = policy.Shadow(map[string]interface{}{"deploy": types.GenericToolApprovalFunc(deny)}, policy.ShadowOptions{Enforce: true})
}
```

The same applies to the approval value passed to `policy.WrapMCPTools`. For the further forms on v0.5.x:

- Never put a typed nil pointer in a per-tool map of `policy.WrapMCPTools`: write the status you want for the tool (`"approved"`, `"denied"` or `"user-approval"`).
- Write a per-tool decision as the plain string `"denied"` or as `types.ToolApprovalResult{Status: ...}`, never as an object with a typed constant, a different member name or no `type`.
- Pass `policy.WrapMCPTools` a per-tool map of functions (`map[string]interface{}` with named function types) or one approval function. Never pass a static value or a typed per-tool map: they are ignored.
- Return an explicit `{"decision": "deny"}` or `{"decision": "not-applicable"}` from every Rego rule, and never return `allow` together with a `decision`. Run the OPA server so that it answers inside your own time limit, and wrap the approval function with your own timeout that denies.

## Who is affected

Applications on v0.5.0 to v0.5.3 that pass an approval to `policy.Shadow` with `Enforce: true`, to `policy.WrapMCPTools` or to the OPA policy, in one of the forms listed above. Applications that already pass named function types, untyped per-tool maps and the documented status strings are not affected.

## References

- [Migration entry: WrapMCPTools gives a typed nil per-tool approval the fallback](../08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#wrap-mcp-tools-typed-nil-entry)
- [Migration entry: Shadow and WrapMCPTools call every approval form](../08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#policy-approval-values-fail-closed)
- [Known differences: policy approvals](../08-migration-guides/known-differences.mdx#policy-unknown-approval-denies)

## Contact

Report security issues through GitHub's private vulnerability reporting: https://github.com/digitallysavvy/go-ai/security/advisories/new
