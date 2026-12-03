---
title: "Security Advisory: An Agent With ToolApprovalRequired and No ToolApprover Ran Every Tool"
description: "Security advisory for the Go AI SDK: agent.AgentConfig{ToolApprovalRequired: true} without a ToolApprover ran every tool unapproved. Affected versions, the fix in v0.6.0 and the workaround for v0.5.x."
---

# Security Advisory: An Agent With ToolApprovalRequired and No ToolApprover Ran Every Tool

**Status:** Fixed in v0.6.0
**Severity:** High
**CVE:** None assigned
**Affected Versions:** v0.5.0, v0.5.1, v0.5.2, v0.5.3
**Fixed in:** v0.6.0

## Summary

`agent.AgentConfig` has two settings for the approval of a tool call by a person or a function: `ToolApprovalRequired` and `ToolApprover`. In the affected versions the agent asked the approver only when both were set. With `ToolApprovalRequired: true` and no `ToolApprover`, nobody was asked and every tool ran. The setting that says "approval is required" did the opposite of what it says when the approver was left out.

## Fix

In v0.6.0 an agent with `ToolApprovalRequired: true` and no `ToolApprover` denies the tool call with the reason `tool "<name>": ToolApprovalRequired is set but ToolApprover is nil`. A tool whose own approval rules (`ToolApproval`, `NeedsApproval`) already decide the call is not affected. A `ToolApprover` that panics denies the call.

## Workaround for v0.5.x

Set both fields, or check the configuration when you build the agent:

```go
package main

import (
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func checkApproval(cfg agent.AgentConfig) error {
	if cfg.ToolApprovalRequired && cfg.ToolApprover == nil {
		return errors.New("ToolApprovalRequired needs a ToolApprover")
	}
	return nil
}

func main() {
	cfg := agent.AgentConfig{
		ToolApprovalRequired: true,
		ToolApprover:         func(call types.ToolCall) bool { return false },
	}
	if err := checkApproval(cfg); err != nil {
		panic(err)
	}
}
```

## Who is affected

Applications on v0.5.0 to v0.5.3 that set `ToolApprovalRequired: true` and do not set `ToolApprover`.

## References

- [Migration entry: An agent with ToolApprovalRequired and no ToolApprover denies the call](../08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-tool-approval-required-needs-approver)
- [Known differences: agent approval without an approver](../08-migration-guides/known-differences.mdx#agent-approval-required-no-approver)

## Contact

Report security issues through GitHub's private vulnerability reporting: https://github.com/digitallysavvy/go-ai/security/advisories/new
