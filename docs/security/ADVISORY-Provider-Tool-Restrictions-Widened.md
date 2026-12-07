---
title: "Security Advisory: Provider Tool Restrictions Written in an Unknown Spelling Were Silently Dropped"
description: "Security advisory for the Go AI SDK: a restriction on a provider tool or MCP server (allowed tools, approval rules, allowed or blocked domains) written with a key the option did not know was dropped, so the tool ran unrestricted. Affected providers, the fix in v0.6.0 and the workaround for v0.5.x."
---

# Security Advisory: Provider Tool Restrictions Written in an Unknown Spelling Were Silently Dropped

**Status:** Fixed in v0.6.0
**Severity:** High
**CVE:** None assigned
**Affected Versions:** v0.5.0, v0.5.1, v0.5.2, v0.5.3
**Fixed in:** v0.6.0

## Summary

Provider tools (MCP servers, web search, web fetch, file search, computer use) take their settings as an object. TypeScript validates that object with a zod schema, and a zod object removes a key it does not know. The Go providers did the same: a restriction written with a key the option did not know (a wire spelling such as `allowed_tools`, a typo, a snake-case name where the option is camelCase) was removed without a message. The request went out without the restriction, so the model could call every tool of an MCP server, browse any domain or approve its own calls.

## Affected forms

| Provider | Option | What was dropped on v0.5.x |
| --- | --- | --- |
| OpenAI (Responses) | MCP `requireApproval`, `allowedTools` and the args of every provider tool (web search, file search, code interpreter, MCP, custom, tool search, shell) | A key the converter does not know: `{always: ...}` became `"never"`, `{tool_names: [...]}` became `{}`, `filters.allowed_domains`, `network_policy` and `require_approval` were removed |
| Anthropic | `mcpServers[].toolConfiguration` | `allowed_tools`, `disabledTools` and every other key but `allowedTools` and `enabled`: the server ran unrestricted |
| Anthropic | web search and web fetch args, `allowed_callers` and function-tool options | The wire spellings `allowed_domains`, `blocked_domains`, `max_uses` and `allowed_callers`; function-tool option keys other than `cacheControl`, `eagerInputStreaming`, `deferLoading` and `allowedCallers` |
| xAI | `mcp` args, `web_search`, `x_search`, `image_generation` and `file_search` args | `allowed_tools` and every other unknown key |
| Google (Interactions) | `mcp_server`, `computer_use`, `google_search`, `file_search`, `google_maps` and retrieval args | `excluded_predefined_functions`, `allowed_tools`, `timeRangeFilter` and every other unknown key |
| Open Responses | `providerOptions.openresponses.allowedTools` | A value that was not an object, a `toolNames` that was empty, not a list or held non-strings, and an unknown `mode`: no `tool_choice` restriction was sent. The same happened when `allowedTools` sat under a family key (`openai`, `openResponses`, `open-responses` or the provider name) that came after another key that held options: only the first key present was read, so the restriction was ignored |
| Every provider | `ToolChoice` of type `tool` that names a tool that is not in the tool list, or an empty name | The name was sent to the API, which usually answers with an error. On xAI Responses the request went out with no `tool_choice` at all, so the model could call any tool |
| Anthropic, DeepSeek (chat and Responses), Z.AI, Google Interactions, Bedrock, OpenAI Responses | Function tool `providerOptions` (`allowedCallers`), tool choice types, `taskBudget`, tool `namespace` of the wrong type | The option was ignored and the request went out without it |
| OpenAI Responses | Function tool `providerOptions.openai.allowedCallers`, `deferLoading`, `omitFromRequestTools` and `async` of the wrong kind (`allowedCallers` that is not a list of strings, or a value that is not a bool for the other three) | The value was skipped without a message. A tool whose `allowedCallers` was skipped went out without its caller restriction. This is present in v0.5.3 |

## Fix

In v0.6.0 a key the option does not know is an error before any request:

- OpenAI, Anthropic and xAI return a type validation error that names the key. Anthropic `toolConfiguration` accepts `allowedTools` and `enabled` only.
- Google Interactions drops the tool and adds an `unsupported` warning to the result, because the request cannot carry a tool whose arguments are not understood. Check `result.Warnings`.
- Open Responses returns an `InvalidArgumentError` for an `allowedTools` value that is not an object, has a key other than `toolNames` and `mode`, has no non-empty list of non-empty strings in `toolNames`, or has a `mode` other than `"auto"` and `"required"` (an absent or nil `mode` means `"auto"`). A missing or nil `allowedTools` still means no restriction. `allowedTools` is read from every recognised family key, the selected key first.
- A tool choice that names a tool that is not in the tool list (or an empty name) is an `InvalidArgumentError` on every provider, before any request. The match is exact and case-sensitive.
- A wrong-typed function tool option (Anthropic and OpenAI Responses `allowedCallers`, `deferLoading`, `omitFromRequestTools` and `async`), tool choice type, `taskBudget` or tool `namespace` is an error. On OpenAI Responses it is a `TypeValidationError` with the field `providerOptions.openai.<key>`; `null` still means not set. See the [migration entry](../08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#provider-tool-options-wrong-type-error).

## Workaround for v0.5.x

Write every restriction with the exact option spelling of the Go provider tool, and give a function tool's `allowedCallers` as a list of strings, and read the request body in a test to see the restriction on the wire. Prefer the typed constructors of the provider tool packages (for example `openaitool.MCP` and its `RequireApproval` and `AllowedTools` fields) to hand-written maps. Do not rely on an error: v0.5.x gives none. Put `allowedTools` of Open Responses under the same family key as your other options and name only tools that are in the tool list. For Google Interactions and Open Responses, also check that the tool or `tool_choice` you restricted appears in the recorded request.

## Who is affected

Applications on v0.5.0 to v0.5.3 that pass provider tool arguments as maps (`ProviderArgs`), or `mcpServers` and `allowedTools` options, and spell a restriction in a way the option does not know. Applications that use the documented camelCase spellings or the typed constructors are not affected.

## References

- [Migration entries for the provider tool arguments](../08-migration-guides/from-v0.5-to-v0.6.part-1-quick-scan.mdx#quick-scan-table)
- [Migration entries: tool choice names a missing tool, wrong-typed tool options](../08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#tool-choice-missing-tool-error)
- [Known differences: provider tool arguments with unknown keys](../08-migration-guides/known-differences.mdx#provider-tool-args-unknown-keys)

## Contact

Report security issues through GitHub's private vulnerability reporting: https://github.com/digitallysavvy/go-ai/security/advisories/new
