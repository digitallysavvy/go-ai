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
- an approval value of any other type.

## Fix

In v0.6.0 both functions call every form: a function literal, declared function or method value is converted to its named type, and any map keyed by strings is a per-tool map. An unknown status denies the call with the reason `unknown tool approval status "<status>"`, and a value of an unsupported type denies it with `unsupported tool approval value of type <T>`. In audit mode (without `Enforce`) these denials are reported in the decision event like any other.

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

The same applies to the approval value passed to `policy.WrapMCPTools`.

## Who is affected

Applications on v0.5.0 to v0.5.3 that pass an approval to `policy.Shadow` with `Enforce: true`, or to `policy.WrapMCPTools`, in one of the forms listed above. Applications that already pass named function types, untyped per-tool maps and the documented status strings are not affected.

## References

- [Migration entry: Shadow and WrapMCPTools call every approval form](../08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#policy-approval-values-fail-closed)
- [Known differences: policy approvals](../08-migration-guides/known-differences.mdx#policy-unknown-approval-denies)

## Contact

Report security issues through GitHub's private vulnerability reporting: https://github.com/digitallysavvy/go-ai/security/advisories/new
