---
title: "Security Advisory: A HarnessAgent Accepted Any Permission Mode String"
description: "Security advisory for the Go AI SDK: harness.NewAgent accepted any string as the permission mode, and an unrecognised mode ran with the adapter's default permissions. Affected versions, the fix in v0.6.0 and the workaround for v0.5.x."
---

# Security Advisory: A HarnessAgent Accepted Any Permission Mode String

**Status:** Fixed in v0.6.0
**Severity:** Medium
**CVE:** None assigned
**Affected Versions:** v0.5.0, v0.5.1, v0.5.2, v0.5.3
**Fixed in:** v0.6.0

## Summary

`harness.AgentSettings.PermissionMode` is one of `allow-reads`, `allow-edits` and `allow-all`. TypeScript types the value, so any other value is a compile error there. In Go the field is a string, and `harness.NewAgent` passed any string to the adapter. An adapter that maps the three known modes to its native permission setting found no mapping for a misspelt mode (`"deny"`, `"ALLOW-READS"`, `" allow-reads"`, `"allow-edit"`) and read that as "no restriction": the ACP adapters started the native session with the agent's own default permissions, which are often the permissive ones, and reported success. A mode restored from saved lifecycle state was passed on the same way.

## Fix

In v0.6.0 `harness.NewAgent` returns a `HarnessError` for a mode that is not `allow-reads`, `allow-edits` or `allow-all` (an empty mode is the default). Adapters that start a session directly through `DoStart` refuse an unknown mode as well, and the fx runtime asks for approval for every tool when it meets one. The fx runtime is new in v0.6.0 and has no v0.5.x release.

## Workaround for v0.5.x

Check the mode before you build the agent. Use the constants of the `harness` package:

```go
package main

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func checkMode(mode harness.PermissionMode) error {
	switch mode {
	case "", harness.PermissionModeAllowReads, harness.PermissionModeAllowEdits, harness.PermissionModeAllowAll:
		return nil
	}
	return fmt.Errorf("unknown permission mode %q", mode)
}

func main() {
	if err := checkMode(harness.PermissionModeAllowReads); err != nil {
		panic(err)
	}
}
```

## Who is affected

Applications on v0.5.0 to v0.5.3 that build the permission mode from configuration, user input or saved state and pass it to `harness.NewAgent` or an adapter without checking it.

## References

- [Migration entry: An invalid PermissionMode is an error](../08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-permission-mode-validated)
- [Known differences: harness permission mode](../08-migration-guides/known-differences.mdx#harness-permission-mode-typed)

## Contact

Report security issues through GitHub's private vulnerability reporting: https://github.com/digitallysavvy/go-ai/security/advisories/new
