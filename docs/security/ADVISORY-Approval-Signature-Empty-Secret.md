---
title: "Security Advisory: Tool Approvals Signed With an Empty or Whitespace Secret Could Be Forged"
description: "Security advisory for the Go AI SDK: an empty or whitespace-only ExperimentalToolApprovalSecret signed and verified tool approvals with an empty or guessable HMAC key. Affected versions, the fix in v0.6.0 and the workaround for v0.5.x."
---

# Security Advisory: Tool Approvals Signed With an Empty or Whitespace Secret Could Be Forged

**Status:** Fixed in v0.6.0
**Severity:** High
**CVE:** None assigned
**Affected Versions:** v0.5.0, v0.5.1, v0.5.2, v0.5.3
**Fixed in:** v0.6.0

## Summary

`ai.GenerateText` and `ai.StreamText` sign the approval requests they issue with an HMAC-SHA256 key, `ExperimentalToolApprovalSecret`, so that a client cannot replay an approval it made up. In the affected versions a secret that was set but empty (`[]byte{}`) signed and verified with a zero-length HMAC key, and a secret of whitespace only was used as a key as it was. Anyone can compute a signature under a zero-length key, so a client could forge the approval of any tool call. TypeScript rejects a zero-length key, so its `experimental_toolApprovalSecret` cannot be empty.

## Affected configurations

- `ExperimentalToolApprovalSecret: []byte{}`, or a secret read from an unset environment variable or an empty file into a non-nil slice.
- `ExperimentalToolApprovalSecret: []byte("   ")` and other whitespace-only values (a guessable key).

A nil secret turns signing off and is not affected by this advisory.

## Fix

In v0.6.0 an empty (non-nil) secret or a whitespace-only secret never signs and never verifies. `ai.SignToolApproval` and `ai.VerifyToolApprovalSignature` return the error `tool approval secret must not be empty or whitespace only`. The approval request carries no signature, and resuming an approval fails with an `InvalidToolApprovalSignatureError` (reason `missing signature`). A call with an empty secret therefore cannot be resumed. A whitespace-only secret fails the call at its start, before any model request, with `ExperimentalToolApprovalSecret: tool approval secret must not be empty or whitespace only`, in `GenerateText`, `StreamText` and the agents. Signatures made under a valid secret are byte-identical in v0.5.3 and v0.6.0.

## Workaround for v0.5.x

Check the secret before you pass it. Use at least 32 random bytes and refuse to start when the secret is empty or whitespace only:

```go
package main

import (
	"bytes"
	"crypto/rand"
	"errors"
)

func approvalSecret(configured []byte) ([]byte, error) {
	if len(bytes.TrimSpace(configured)) < 32 {
		return nil, errors.New("tool approval secret must be at least 32 bytes")
	}
	return configured, nil
}

func newSecret() ([]byte, error) {
	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	return secret, err
}

func main() {
	secret, err := newSecret()
	if err != nil {
		panic(err)
	}
	if _, err := approvalSecret(secret); err != nil {
		panic(err)
	}
}
```

## Who is affected

Applications on v0.5.0 to v0.5.3 that set `ExperimentalToolApprovalSecret` to an empty or whitespace-only value, usually because the secret came from configuration that was not set.

## References

- [Migration entry: An empty or whitespace approval secret is an error](../08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-secret-empty-or-blank)
- [Known differences: tool approval secret](../08-migration-guides/known-differences.mdx#approval-secret-not-empty)

## Contact

Report security issues through GitHub's private vulnerability reporting: https://github.com/digitallysavvy/go-ai/security/advisories/new
