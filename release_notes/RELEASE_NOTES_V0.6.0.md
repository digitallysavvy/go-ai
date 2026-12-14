# Go AI SDK v0.6.0 Release Notes

Release date: set at tag time.

## Overview

v0.6.0 tracks TypeScript AI SDK parity target **`ai@7.0.187` (cb13b44329)** and is pinned to that TS release (up from
`ai@7.0.127` in v0.5.x; later TypeScript changes go to v0.6.1). It is built on v0.5.3 and includes every fix
shipped there.

v0.6.0 also fixes defects that v0.5.x has, among them the security issues in
the advisories and panics in your code that ended the process. v0.5.x does not
receive these fixes; upgrade to v0.6.0.

Most v0.5.x code compiles and runs unchanged. A few option types changed to
pointers so that "unset" and "explicitly off" can be told apart, as in TS,
and a set of behavior changes now match TS where Go used to differ. Both are
listed below under [Breaking changes](#breaking-changes-with-migration).

The upgrade guide, with before/after code, is
[`docs/08-migration-guides/from-v0.5-to-v0.6.mdx`](../docs/08-migration-guides/from-v0.5-to-v0.6.mdx).

## Installation

```bash
go get github.com/digitallysavvy/go-ai@v0.6.0
```

---

## Highlights

- `ai.GenerateVideoWithMetadata` preserves the provider's video metadata and original base64 even when decoding fails. Check `GeneratedVideoFile.Bytes()` before saving. [Video metadata](../docs/03-ai-sdk-core/38-video-generation.mdx#inspect-video-metadata-before-saving)

- **Experimental steering.** `ai.NewSteering()` and the `ExperimentalSteering`
  option on `GenerateText`, `StreamText` and the agent let you inject messages
  into a running tool loop between steps. Injected messages are reported on
  `StepResult.ExperimentalSteeringMessages`.
- **Typed tools.** `ai.NewTool[In, Out]`, `ai.MustNewTool`,
  `ai.NewStreamingTool` and `ai.MustNewStreamingTool` build a `types.Tool`
  whose `execute` receives its input decoded into a Go type. The schema is
  `ai.SchemaFor[In]()`; `ai.WithToolSchema` replaces it. See
  [Typed tools](../docs/03-ai-sdk-core/15-tools-and-tool-calling.mdx#typed-tools).
- **`SchemaFor` rewritten.** `ai.SchemaFor[T]()` now describes the type as
  `encoding/json` reads it: embedded structs, `time.Time`, arrays, maps,
  pointers, recursion, `validate` and description tags. See
  [SchemaFor](../docs/03-ai-sdk-core/10-generating-structured-data.mdx#schemafor-helper).
- **Stream iterators.** `result.TextDeltas(ctx)` and `result.AllChunks(ctx)`
  (and the single-consumer twins), `ai.AllElements`, `ai.StreamChunks` and
  `ai.StreamTextDeltas` return `iter.Seq2` values to range over, with the
  error as the second value. See
  [Iterating with range-over-func](../docs/02-foundations/05-streaming.mdx#iterating-with-range-over-func).
- **`ai.StepEndCallback`.** One event-shaped step-end callback,
  `func(ctx, ai.OnStepFinishEvent)`, assigns to `GenerateText`, `StreamText`,
  the agent, the workflow agent and the harness. `e.StepResult()` and
  `ai.StepEndFromStepResult` convert between the two shapes;
  `AgentConfig.OnStepEnd` and `OnStepFinish` are deprecated. See
  [Step-end callbacks](../docs/03-ai-sdk-core/65-event-callbacks.mdx#step-end-callbacks).
- **Telemetry events carry the TS step result.** A custom integration's
  `OnStepEnd` gets the whole step (model, content, sources, raw finish
  reason, reasoning text, tool splits, warnings, request, response) and
  `OnEnd` gets the final step's fields plus `StoppedBy`, `ResponseMessages`,
  `Steps` and `FinalStep`. See
  [Telemetry integration events](../docs/07-reference/ai/callback-events.mdx#telemetry-integration-events).
- **`OnStepError`.** `GenerateText`, `StreamText` and the agent report a step
  that started but failed before producing a result. The agent also gains
  `ErrorHandler` and `AbortHandler`.
- **Streaming speech.** `ai.ExperimentalStreamSpeech` takes `Text` or a text
  stream (`NewChannelSpeechTextStream`) and returns an audio stream (or a full
  event stream) with usage, warnings and provider metadata. The AI Gateway
  and ElevenLabs implement it over WebSocket. Models opt in through the
  optional `provider.SpeechStreamer` interface; `SpeechModel` is unchanged.
  See [`stream-speech`](../docs/07-reference/ai/stream-speech.mdx).
- **`pkg/toolbash` and `pkg/toolwebfetch`.** A bash tool that runs over a
  sandbox session (bounded streamed output, process-group kill on timeout),
  and a web fetch tool with SSRF checks on every redirect, DNS pinning,
  size-limited reads and HTML-to-Markdown conversion. See
  [`tool-bash`](../docs/07-reference/ai/tool-bash.mdx) and
  [`tool-web-fetch`](../docs/07-reference/ai/tool-web-fetch.mdx).
- **MCP events and webhooks.** `MCPClientConfig.ExperimentalEvents`,
  `(*MCPClient).ExperimentalEvents()` (event catalog plus webhook
  subscriptions backed by an `MCPEventStore`),
  `ExperimentalManagedEvents()`, and `ExperimentalCreateMCPEventWebhook`, an
  `http.Handler` that verifies Standard Webhooks v1 signatures. Example:
  [`examples/mcp/events`](../examples/mcp/events).
- **fx on libfx (opt-in).** `fx.Settings{Runtime: fx.RuntimeLibfx}` runs the
  TS `@ai-sdk/harness-fx` core in process on wazero. It authenticates with
  the AI Gateway or a Codex/Grok subscription found on the host, connects
  HTTP and SSE MCP servers, and keeps the Gateway key on the host. The
  sandbox `fx acp` runtime stays the default. The pinned `fx-core.wasm` is
  downloaded on first use and checked against its hash.
- **Decide additions.** A `box` question type (`provider.DecisionBox`),
  `MaxOutputTokens`, `Reasoning` and a typed `DecisionProvider` on
  `DecideOptions` (the v0.5 `Provider` field stays, deprecated), `QuestionOrder` and
  `CriteriaOrder` to keep question order (Go maps do not), and a Perplexity
  decision model.
- **HeyGen provider.** `pkg/providers/heygen` adds text-, image- and
  reference-to-video. Examples are in
  [`examples/providers/heygen`](../examples/providers/heygen).
- **New models.** Claude Haiku 5.5 (Anthropic, Bedrock, Vertex Anthropic,
  Gateway), Gemini `gemini-4-argon` with automatic long-decode continuation,
  `gemini-nano-banana-2.1`, MiniMax M3.1, Moonshot `kimi-k3.1-pro`, Mistral
  Voxtral 3 speech/transcription and GLM 5.3 reasoning (`zai-glm-5-3`), xAI `grok-imagine-image-2.0`,
  BFL flux-3, Azure MAI-Image, and a regenerated AI Gateway catalog (removed
  IDs stay as deprecated constants).
- **32-bit platforms.** The SDK builds and vets on linux/386 and linux/arm,
  and CI checks both. The gateway package had failed to build on 32-bit
  since v0.5.2.
- **Faster code mode startup.** QuickJS is compiled once per process into a
  shared wazero runtime; each run still gets its own instance, memory and
  host bindings. A trivial run takes about 2.4 ms instead of 4.3 ms (Apple
  M1). wazero is now v1.12.0.

Also new:

- `ai.StreamTextLowMemory`: a single-consumer `StreamText` with a bounded
  buffer and backpressure.
- Tools in a step run concurrently by default, as in TS (see
  [Behavior changes](#behavior-changes)). Set `ToolCallConcurrency: &one` (`one := 1`) for
  sequential execution.
- Image prompt input for the Claude Code, Codex, OpenCode, Deep Agents, ACP
  and GitHub Copilot harness adapters.
- `types.FinishReasonInterrupted`, `ToolResultContent.IsError`,
  `GenerateResult.StructuredOutputText`, `ToolCall.InputEncoding`.
- **`ToolErrorContent.Err` holds the typed tool error** (TS `tool-error` `error` is the thrown value).
- **`StepResult.ReasoningFiles()` returns the step's reasoning file parts** (TS `StepResult.reasoning` holds reasoning-file parts).
- **`OnStepFinishEvent.ExperimentalSteeringMessages`** carries the step's steering messages (TS `onStepEnd` StepResult).
- **`openaitool.ToolSearchOptions.Parameters`** holds the client-mode search schema (TS `args.parameters`).
- **`workflow.SerializeToolSetWithOptions`** passes the tools context and sandbox to each tool's `DescriptionFunc` (TS `serializeToolSet(tools, {toolsContext, experimental_sandbox})`).
- **`anthropic.ProviderToolID`, `anthropic.PrepareProviderTools` and `anthropic.PreparedProviderTools`** select Anthropic provider tools by id and run the Anthropic tool preparation for a host API such as Bedrock (TS `tool.id`, `prepareAnthropicTools`).
- **`responses.FunctionToolDef`, `responses.ShellToolDefEnvironment` and `responses.ShellNetworkPolicy` `MarshalJSON` methods** send an empty, non-nil `AllowedCallers`, `FileIDs`, `Skills`, `AllowedDomains` or `DomainSecrets` list as `[]`; nil is still omitted (TS forwards these lists as given).
- **`types.Tool.ValidateInput`**: a tool can validate its parsed input with its own function in place of the JSON Schema in `Parameters` (TS `jsonSchema(schema, {validate})`); a failure makes the call invalid, with the TS `TypeValidationError` wording in the tool error. GenerateText, StreamText, the legacy loop, the repair path, approval revalidation and `ValidateUIMessages` use it. Tools rebuilt by `workflow.ResolveSerializableTools` carry the Ajv-worded validator TS attaches.
- **`anthropic/tools.BashSandboxOutput`** is the default result of `Bash20250124()` / `Bash20241022()` when they run through the call's `providerutils.SandboxSession` (TS `sandbox.run()` result, `{exitCode, stdout, stderr}`).
- **`deepseek.Config.UncheckedStrictToolCalls`** skips the DeepSeek strict tool call checks, as TS leaves `supportsStrictToolCalls` unset; Azure DeepSeek models set it (TS `createDeepSeekModel`).
- **`types.ToolResult.InvalidToolCall`** (`json:"-"`) marks the tool error the SDK synthesizes for an invalid client tool call; StreamText gives that tool-error part the call's title (TS `streamLanguageModelCall`).
- **`types.EmbeddingUsage.Reported`** (`json:"-"`): set by an embedding provider when the response carried a usage object; telemetry then records a reported 0 (TS `usage.tokens: 0`).
- **`telemetry.DiagnosticEventOnStepError`** (`"onStepError"`): the diagnostic message `FireOnStepError` publishes (TS `onStepError`).
- **`types.ToolApprovalRequestContent.InputSchemaInputSet`** (`json:"-"`): marks a nil `InputSchemaInput` as a present JSON null (TS `hasOwnProperty`), set by `ConvertToModelMessages` and honored by approval revalidation.
- **`streaming.StreamingToolCallTracker.Failed`** reports that a delta raised the error TS throws from `processDelta` (a nameless or mistyped new call); callers end the stream there. **`BufferNamelessIndexedCalls`** makes indexed nameless deltas wait for their name, as TS openai-compatible `pendingToolCalls`.
- **`streaming.ToolCallDelta.IDPresent` / `MetadataPresent`** mark a wire delta that carried an `id` / `extra_content`, even empty, so the OpenAI-compatible tracker keeps the first non-null one as TS `pendingToolCalls`.
- **`schema.StructValidator` JSON Schema**: `JSONSchema()` / `MarshalJSON` of a struct schema generate the struct's JSON Schema by reflection (TS `zodSchema(z.object(...))` shape; `jsonschema:"description=..."` and `jsonschema:"required"` tags); `schema.OrderedParameters` returns it as an `*OrderedSchema`.
- **`openai.Config.MetadataExtractor`** (`openai.MetadataExtractor`, `openai.StreamMetadataExtractor`): TS openai-compatible `metadataExtractor`, for `OpenAICompatible` chat models; generate reads the parsed body, the stream extractor sees every parsed event and builds the finish metadata.
- **`prompt.DecodeUTF8Text`** (`pkg/providerutils/prompt`): TS `new TextDecoder().decode(bytes)` for text bytes (leading BOM dropped, one U+FFFD per maximal invalid subpart); used for text file parts across providers and the web fetch tool.
- **`prompt.ValidateToolChoiceType`** (`pkg/providerutils/prompt`): the TS `prepareTools` exhaustive check for a custom provider: with tools, a tool choice type other than auto/none/required/tool is an `UnsupportedFunctionalityError` `tool choice type: <type>`.
- **`ai.CreateUIMessageChunksResponseWithContext(ctx, chunks, init)`**: `CreateUIMessageChunksResponse` whose body fails with `context.Cause(ctx)` and whose writer stops when `ctx` ends, also while nobody reads or closes the body. Closing the body stops the writer in both functions. A cancelled `ctx` also ends the `ConsumeSSEStream` branch of the `WithContext` function (its reader gets the queued bytes, then the cause); `CreateUIMessageChunksResponse` keeps feeding that branch until the source ends.
- **`bridge.Delivery`** (`bridge.NewDelivery`): adapter plumbing; one turn's ordered hand-off to the caller's `Emit`. No part starts after the turn is released, an `Emit` may cancel and wait for `Done` without deadlock, and a panic or `runtime.Goexit` of `Emit` is reported through the channel's error route while the parts behind it are still delivered.
- **`prompt.ToolChoiceNamesTool`, `prompt.CanonicalToolChoice`** (`pkg/providerutils/prompt`): the name rule `prompt.ValidateToolChoiceType` applies to a named tool choice (the tool's name, its id, either without the provider prefix, the Anthropic wire name of its id), and the choice rewritten to the `Name` of the tool it selects.
- **`types.FileData.OriginalURL`** (JSON `originalUrl`): the caller's URL string when its WHATWG serialization differs (TS `data.originalUrl`); Google/Vertex send it for `gs:` URLs.
- **`ai.TimeoutError.Timeout` / `ErrorName()`**: the configured duration that elapsed (the error then reads like the TS abort reason) and the TS error name `TimeoutError`.
- **`prompt.InvalidURLError`** (`pkg/providerutils/prompt`): TS `new URL()`'s `TypeError: Invalid URL` for a URL file part that does not parse.
- **`prompt.DeprecatedContentWarnings`, `prompt.ImageContentPartDeprecation`** (`pkg/providerutils/prompt`): the TS `deprecated` warnings for a message's `image` content parts.
- **`providerutils.MapReasoningToProviderEffort` rounding, `IsCustomReasoning`, `MapReasoningToProviderBudget` / `ReasoningBudgetOptions`**: the TS `map-reasoning-to-provider` helpers (TS 61a315e333): a provider-option effort wins, otherwise the nearest lower supported level (higher only when none is lower, never `none`); budgets use the TS percentages (prep).
- **`providerutils.APIKeyFunc`, `ResolveAPIKey` / `ResolveAPIKeyOptions`, `RequestAuthHeaderFunc`**: per-request credentials (TS 7716e189ee `Resolvable<string>` API keys): a func is called with each request's context, its error is returned unchanged, setting it together with the static key is an `InvalidArgumentError`; providers adopt it field by field (prep).
- **`(*ai.Steering).Queue`, `QueueMessage`**: a follow-up message delivered once the model finishes its current task (TS cf2796985a `steering.queue()`), for GenerateText, StreamText and ToolLoopAgent.
- **`telemetry.OpenTelemetryOptions.MeterProvider`, `telemetry.InferenceDurationMetricName`, `telemetry.GenAIMeterName`**: the `gen_ai.client.inference.duration` histogram (TS 59465581b0).
- **`prompt.SecureJSONParse`, `prompt.JSONStringToolInput`, `prompt.SerializeToolCallArguments`** (`pkg/providerutils/prompt`): TS secureJsonParse and the provider tool-argument serializers (TS 4ae6986cd8).
- **`prompt.StringifyToolCallInput`, `prompt.StringToolCallInput`** (`pkg/providerutils/prompt`): the TS `JSON.stringify(part.input)` and `typeof input === 'string' ? input : JSON.stringify(input)` tool-call input serializers (TS 4ae6986cd8).
- **`providerutils.ResolveOpenAICompatibleReasoningEffort`, `OpenAICompatibleReasoningEffortOption`**: the OpenAI-compatible `reasoningEffort` resolution with null (TS 5006d83c4e).
- **`providerutils.SandboxStatter`, `SandboxDirectoryLister`, `SandboxFileDeleter`, `WritableSandboxProcess`, `SandboxFileStat`, `SandboxDirectoryEntry`, `SandboxPathType*`, `SandboxProcessOptions.Stdin`**: optional sandbox file operations and writable stdin (TS 5c247e9b85 / 95348b32c6); the local and Vercel sandboxes implement them (Vercel rejects stdin).
- **`providerutils.JSToLower` / `JSToUpper`**: JavaScript `toLowerCase` / `toUpperCase` (SpecialCasing, Final_Sigma, Unicode 17 pairs; checked against Node over every code point); **`providerutils.JSRegexpSpaceChars` / `JSRegexpSpace` / `JSRegexpDot`**: the JS regexp `\s` and `.` for RE2 ports; **`providerutils.FetchHeaderValue` / `FetchHeaderText` / `IsomorphicDecode` / `FetchURL` / `FetchURLFromHeader`**: TS fetch `headers.get` and `new URL(...)` reads.
- **`types.FileContentBlock.DeprecationWarning`**, **`types.ToolApprovalResponseContent.ReasonSet` / `HasReason`**, **`types.ToolResultOutput.ReasonSet` / `HasReason` / `ReasonOr`**: legacy tool-result content warnings and an empty approval reason kept as given (TS `reason ?? default`).
- **Request URL metadata** (TS 934100cad4): `provider.StreamRequestURL`, `types.GenerateResult.RequestURL`, `types.StepRequest.URL` and `ai.GenerateStepRequest.URL` (the HTTP origin only), `ai.LanguageModelCallEndEvent.Request` / `ai.LanguageModelCallRequest`, `telemetry.LanguageModelCallEndEvent.RequestURL`, and OpenTelemetry `server.address` / `server.port` on chat spans; OpenAI Chat (and Azure / Bedrock Mantle through it) reports its URL.
- **Mistral realtime transcription** (`DoStream`, PCM input, `targetStreamingDelayMs` / `speakerReferences` / `turnDetection`, `ModelVoxtralMiniTranscribeRealtime3` / `...30`; TS b26902ea1a) and the server half of the voice agent (`(*mistral.Provider).ExperimentalRealtime()` with `CreateSession` / `CloseSession`, `mistral.BuildRealtimeSessionConfig`; TS 0912e0b1b9). Gateway: opt-in Vercel OIDC token refresh in memory (`gateway.Config.OIDCTokenFunc`, `gateway.VercelOIDCTokenFunc`, `ContextWithVercelOIDCToken`, `VercelOIDCTokenError`) and `GatewayProviderOptions.ExperimentalStreamingImageDecoding` (TS 89aff56165).
- **`claudecode.Settings.TurnStartTimeout`**, `bridge.HelloCapabilities.IdempotentStart`, `bridge.StartBase.StartID`, `(*bridge.Channel).SendWithOptions` / `bridge.SendOptions` (TS 3bf70f83bc); `vercel.Sandbox.SpawnCommandWithStdin`, `vercel.RemoteProcess.Stdin` (`@vercel/sandbox` 3.9.0 writeStdin / closeStdin); `harnessutil.Subscriptions`; `bridges.ContentHash`, `bridges.AdapterManifest.ContentHash`.
- **`vercel.OIDCRefresh`** on `CreateSessionOptions`, `ResumeSessionOptions` and `LegacySettings`: opt-in Vercel OIDC token refresh matching `@vercel/sandbox` 3.9.0 `getCredentials` / `ensureValidToken` (5 minute buffer, in memory, shares the resolver with `gateway.VercelOIDCTokenFunc` through `pkg/internal/verceloidc`); **`vercel.APIClient.ExtendSessionTimeout`** (`POST .../extend-timeout`, used by `Sandbox.Update`).
- **`providerutils.JSString` / `JSTruthy`**: JavaScript `String(value)` and truthiness for values decoded from JSON (used where TS reads unvalidated `z.any()` values: Open Responses, AI Gateway, You.com, the Vercel token claims).
- **`youcom.CreateYouClient`** (`youcom.YouClientConfig{APIKey *string, Tools, Profile}`; a nil `APIKey` falls back to `YDC_API_KEY`): connects to the hosted You.com MCP server (`https://api.you.com/mcp`), matching `@youdotcom-oss/ai-sdk-plugin` 3.x `createYouClient`; resolve its tools with `mcp.GetMCPToolsForAgent`.
- **`ai.SetDefaultProvider`** (TS `globalThis.AI_SDK_DEFAULT_PROVIDER`): the provider used for string decision model IDs and batches without a provider, and **`ai.UnsupportedModelVersionError`**, returned when a decision model is not specification `v4`.
- **`UIMessageStreamResponseInit.StreamErrors`**: pass the chunk stream's error channel so `PipeUIMessageChunksToResponse` / `CreateUIMessageChunksResponse` end a failed stream without `data: [DONE]`, as TS.
- **`provider.StreamResponseHeaders`** (`ResponseHeaders() map[string]string`, TS `doStream` `response.headers`), **`providererrors.NewArgumentError`** (the bare-message `@ai-sdk/provider` `InvalidArgumentError`) and **`provider.DecisionQuestionsJSON`** (the JSON form of typed decision criteria).
- Decide telemetry events carry TS's fields: `DecideStartEvent.MaxOutputTokens` / `Reasoning` / `ProviderOptions`, `DecideEndEvent.Usage` / `Warnings` / `Rounding` / `ProviderMetadata` / `Response`, `DecisionModelCallEndEvent.Warnings` / `Rounding` / `Response`.
- **`VERCEL_OIDC_TOKEN_FILE`** in `pkg/harness/sandbox/vercel` (`@vercel/oidc` 4.0.0, pinned by `@vercel/sandbox` 3.9.0); `pkg/internal/verceloidc` follows 4.0.0 for the sandbox and 3.2.0 for the AI Gateway.
- **`ai.ShellSandbox` `Stat` / `ListDirectory` / `DeleteFile`** (the optional `providerutils.SandboxStatter` / `SandboxDirectoryLister` / `SandboxFileDeleter`, also on `bridgetest.Sandbox`), **`acp.ToolCall.HasName`**, **`websocket.ErrInvalidUTF8Text`**.
- **`Config.APIKeyFunc`** for openai, azure, xai, deepseek, alibaba, moonshot, openresponses, huggingface, gmicloud, together, fireworks, zai, cerebras and deepinfra (TS 7716e189ee), called per request with the request's context; **`openai.Config.HeadersFuncCtx`, `deepseek.Config.HeadersFuncCtx`** for NoAPIKey wrappers.
- **`openai.ModelGPT61Terra`, `LanguageModelCapabilities.SupportsChatFunctionToolsWithReasoning`, `openai.SupportsStreamingTranscription`, `openai.StreamingTranscriptionWarnings`, `TranscriptionStreamOpenAIOptionsValue.HasLanguages` / `HasKeywords`, `DecisionModelOptions.PromptCacheKey`**.
- **`anthropic.SupportsNativeStructuredOutputSchema`**, **`anthropic.Config.AuthTokenFunc`** (TS 63bf860638) and **`anthropic.Config.APIKeyFunc`** (for wrappers such as MiniMax); **`Config.APIKeyFunc`** for groq, mistral, cohere, perplexity, google, googlevertex (express), bedrock, bedrock mantle and gateway, **`bedrock/anthropic.Config.BearerTokenFunc`**.
- **`perplexity.PerplexityMetadata.SearchQueries`**; gateway **`tools.NewDeepSeekSearch` / `NewDeepSeekFetch`** (`Tools.DeepSeekSearch` / `DeepSeekFetch`) and the regenerated gateway model IDs (4 removed ids kept as deprecated constants).
- **`elevenlabs.SpeechModelOptions.WithTimestamps`, `TranscriptionModelOptions.SourceURL`, `MusicWordTimestamp`, `SpeechAlignment`, `SpeechVoiceSegment`**; **`Config.APIKeyFunc`** for elevenlabs, heygen, topaz, voyage, prodia, quiverai and minimax; the new **`pkg/providers/parallel`** decision provider (TS `@ai-sdk/parallel`).
- **`claudecode.Settings.{MaxBudgetUSD, StrictMCPConfig, QuestionTimeoutMs, ExcludeDynamicSections, ToolHints, SkillOverrides}`**, `claudecode.ToolHint`, `claudecode.SkillOverride` (+ constants), the new `claudecode.StartFrame` fields; **`harness.SandboxCreator`, `CreateSessionOptions.SandboxCreator`**.
- **`acp.Settings.ResolveHostToolCall`, `acp.ResolveHostToolCallFunc`, `ResolvedHostToolCall`, `ResolveHostToolCallOptions`, `LegacyResolveHostToolCall`, `HostToolCallResolutionRequestFrame`, `TypeHostToolCallResolutionRequest`**; `cursor.ResolveHostToolCall`, `githubcopilot.ResolveHostToolCall`, `grokbuild.ResolveHostToolCall`; **`vercel.PolicyRule.Response`, `vercel.PolicySessionInspector`, `(*vercel.Sandbox).CurrentSessionNetworkPolicyMetadata`, `(*vercel.Session).Stat` / `ListDirectory` / `DeleteFile`**.
- **Steering messages in streams** (TS 1a1da8d68c): `provider.ChunkTypeSteeringMessage` parts (`ID`, `SteeringMessage`, `StepNumber`) before the step that received them, the `steering-message` UI chunk and **`ai.SteeringMessageUIPart`**; default steering ids are `steer-` + 24 characters. **`provider.ChunkTypePing`** flows through StreamText and SmoothStream (Anthropic `IncludePings`, AI Gateway pings) and has no UI chunk (TS 9754014925).
- **Transcription word timings** (TS 41465fd1b6): `TranscribeOptions.TimestampGranularities`, `TranscribeResult.Words` / `ai.TranscriptionWord`, filled by OpenAI, Azure, xAI, Gateway and Vertex Gemini; **`provider.TranscriptionURLModel`** used by `ai.Transcribe` (Groq `DoTranscribeFromURL`, TS 36802d48af); **Deepgram live transcription** (`DoStream`, `deepgram.StreamingOptions`, TS 5b89b2560c).
- **Realtime server connections** (TS 892af4dab7): `RealtimeSessionOptions.Intent` (`ai.RealtimeSessionIntentConversation` / `Transcription`) with the optional `provider.RealtimeServerConnectionProvider` / `RealtimeIntentCodec` on OpenAI, OpenAI Live, xAI, Google and the AI Gateway, realtime usage events, and Google `NewServerEventParser`.
- **`GenerateVideoResult.UploadedVideos`** and xAI `XAIVideoProviderOptions.Output` (`XAIVideoOutput.UploadURL`) upload delivery (TS 2e44144812).
- **`telemetry.FilterEvent`**, `bridge.StreamPartFrame.StartID`, `claudecode.Settings.HostDisconnectTimeout` / `AdditionalDirectories`, `HostDisconnectTimeout` (codex, opencode, deepagents, acp) and `HostDisconnectTimeoutMS` (cursor, githubcopilot, grokbuild), `harnessutil.HostDisconnectTimeoutFlag`, **`acp.Settings.PrepareSandbox`** / `acp.PrepareSandboxOptions`, `grokbuild.PrepareSandbox`, OpenCode `auth: "direct"`.
- **Anthropic**: `ModelOptions.IncludePings`, message threads (`ModelOptions.Thread` / `anthropic.ThreadOption`, `Config.SupportsMessageThreads`, `BetaHeaderMessageThreads`; Vertex, Bedrock and MiniMax reject them), inline `toolChanges` tools by value (`prompt.AnthropicInlineTools`, `AnthropicPromptOptions.ConvertInlineTool`, `prompt.AnthropicBetaInlineTools`, `prompt.NewAnthropicCacheControlValidatorWithBreakpoints`), `FilesAPI.GetFileMetadata` / `DownloadFile` / `DeleteFile`, `serviceTier` `standard` / `priority`, and `googlevertex/anthropic.Options.SupportsNativeStructuredOutput`.
- **OpenAI and Azure**: GPT Image 2.6 IDs and options (`Complexity`, `SafetyIdentifier`, gif `FrameCount` / `FrameDurationMs`, edit `Markup`, edit `Moderation`), code interpreter `MemoryLimit` / `NetworkPolicy`, MCP `TunnelID`, `prompt.ToOpenAIMessagesWithWarnings` / `ToOpenAIMessagesOptions.MessageNameKey`, `openai.ValidateSpeechProviderOptions`, `azure.NewCustomTool` / `ApplyPatch` / `Shell`, and Together / Fireworks / Hugging Face model ID constants.
- **Other providers**: `gateway.GenerationInfo.MarketCost` / `SurchargeCost` / `GatewayCost` and regenerated Gateway model IDs (removed IDs kept as deprecated constants), Cerebras `queueThreshold` header and `serviceTier` metadata, Gladia `Config.PollTimeout` / `PollInterval`, v2 options (`LanguageConfig`, `PiiRedactionConfig`, ...) and `ModelSolaria1` / `ModelSolaria3`, Cartesia speech (`volume`, `emotion`, pronunciation dictionary, `locale`, `normalization`) and Ink 2 keyterms / turn thresholds, Baseten model ID constants, and `providerutils.IsCrossOriginRedirectHop`.
- **Telemetry: GenAI message formatting helpers are exported** (TS 382d0b8eaf): `telemetry.FormatInputMessages`, `FormatModelMessages` (`FormatModelMessagesOptions`), `FormatOutputMessages` (`FormatOutputMessagesOptions`), `FormatObjectOutputMessages`, `FormatSystemInstructions` / `FormatSystemMessages` and the `SemConvPart`, `SemConvInputMessage`, `SemConvOutputMessage`, `SemConvSystemInstruction` types build the OTel GenAI `gen_ai.*.messages` / `gen_ai.system_instructions` shapes outside the built-in integration.
- **`ObjectOnStepFinishEvent.MsToFirstChunk`**: StreamObject's time from the start of the stream to its first chunk (TS `msToFirstChunk`); nil for GenerateObject. `WithSteerID("")` is an id like any other, as in TS.
- **`anthropicaws.Config.GenerateID`** (TS `createAnthropicAws` `generateId`, source ids), **`openai.Config.CompatErrorStructure`** (an OpenAI-compatible wrapper's TS error structure), **`providererrors.NewSchemaProviderError`** / **`providererrors.ErrorSchema`** (TS createJsonErrorResponseHandler with an error schema) and **`InvalidArgumentError.Value`** (the TS error's `value`).
- **Claude Fable 5.2** (TS 84208104a4): `anthropic.ClaudeFable5_2`, Bedrock `ModelAnthropicClaudeFable5_2` / `ModelUSAnthropicClaudeFable5_2` / `ModelGlobalAnthropicClaudeFable5_2`, Vertex Anthropic `ClaudeFable5_2`, Gateway `anthropic/claude-fable-5.2` (+ `-batch`), with the Fable 5.1 capabilities (128k output, adaptive thinking only, xhigh / max effort, no sampling parameters, no forced tool use).
- **OpenAI-compatible `PrepareRequest` / `ConvertResponse`** (TS c9c6402cbd): on `openai.LanguageModel` (the OpenAI-compatible chat model of the wrappers), Fireworks, Together, GMI Cloud and Cerebras chat models: the body and warnings `DoGenerate` would send, without a network call, and the generate result of a Chat Completions body. `providerutils.OpenAICompatibleErrorData` / `PickSchemaKeys`.
- **Gateway**: takoSearch `VariableCost`, `MaxVariableCostUSD`, `NoMaxVariableCost`, `ExtraBody` (TS 0e869b40fa); typed `GatewayProviderOptions.Headquarters` (TS 44db2252f0); `meta/muse-ember` (TS 6d65092d9e). `anthropicaws.Config.APIKeyFunc` (TS `apiKey: Resolvable<string>`), `cohere.Config.GenerateID`, `mistral.Config.GenerateID`, `anthropic.Config.ResolveConfigHeaders` (per-call config headers for wrapper providers), `topaz.Error`, `providerutils.FormDataFilePartHeader` / `CreateFormDataFile` / `WriteFormDataField`, `InvalidToolApprovalSignatureError.ErrorName()`.
- **Harness bridges resynced to TS cb13b44329** (`ai@7.0.187`): acp 1.0.139, claude-code 1.0.203, codex 1.0.201, deepagents 1.0.199, github-copilot 1.0.96, grok-build 1.0.138, opencode 1.0.202. The earlier interim bridge pins (ai@7.0.162 to ai@7.0.170) are included.
- **SubQ provider** (TS `@ai-sdk/subquadratic` 3.0.0, `5af5999435`): `pkg/providers/subquadratic` with Savant chat models (OpenAI-compatible Chat Completions, strict JSON schema, encrypted reasoning traces as `ProviderMetadata["subquadratic"]["encryptedContent"]` that are sent back as `reasoning_content`, reasoning effort map, temperature and tool choice adapters) and Snap decision models (`POST {baseURL}/systemone`, image state as inline base64 only, confidence and legends in provider metadata). New optional `openai.Config.MapReasoning` hook (TS `mapReasoning`). See [the SubQ page](../docs/05-providers/57-subquadratic.mdx).
- **TS ai@7.0.187 port**: stable `ai.StreamTranscription` / `ai.StreamSpeechTranslation` (the experimental names are deprecated) and a `Cause` on `NoTranscriptGeneratedError` / `NoTranslationGeneratedError`; `StreamText` stream retries back off (2 s, 4 s, 8 s ..., or the `retry-after-ms` / `retry-after` delay); xAI image `responseFormat` and `storageOptions` with `url`, `fileOutput` and `storageError` metadata; Anthropic adaptive thinking in place of a thinking budget on Opus 4.7, Opus 4.8, Opus 5 and Sonnet 5; Gemini server-side tool results keep their own IDs; Alibaba resolution tiers in any letter case; regenerated Gateway model IDs; `WorkflowAgent.IncludeMessagesInToolExecution`; ACP `Settings.CustomExtensionMethods` and Cursor subagents (`cursor/task`).
- **Provider options with a func or chan member**: the member is left out and the other options apply, as `JSON.stringify` does (it failed the call, or some providers ignored every option). Tool inputs, tool results and message content with a func or chan still fail the call.
- **Tencent Cloud provider** (TS 1c7a311d53): `pkg/providers/tencent` with TokenHub chat, TokenHub Kling video and VOD AIGC video signed with Tencent Cloud API 3.0.
- **Parallel provider**: `pkg/providers/parallel` exposes web-grounded decision models only (Liquid and ScaleDown, the other new decision providers, are listed under the TS ai@7.0.181 port).
- **DeepSeek Responses API** (TS f9d43bdaa7): `deepseek.Provider.ResponsesModel`, `deepseek.NewResponsesLanguageModel`, `deepseek.ResponsesLanguageModel`, the `deepseek.WebSearch` tool (`WebSearchToolID`, `Provider.Tools()` / `DeepSeekTools`).
- **OpenAI Responses positioned format updates and cache diagnostics** (TS 5a645e92d2): `textFormat`, the system-message `textFormatUpdate`, `promptCacheOptions.comparisonResponseId`, `providerMetadata.openai.promptCacheDiagnostics`; `responses.ParseTextFormat` / `NormalizeTextFormat`; `openai.ModelGPTTranscribe`, `ModelGPTLiveTranscribe`, `ModelGPTRealtimeWhisper`.
- **Google**: native Gemini decisions (`google.ModelGeminiDecision1`, TS f70336158e), streamed File Search / RAG document sources, header service tier, `gemini-4-carbon` (Google, Vertex, Gateway) and the new Gateway model IDs (claude-fable-5.2-fast, deepseek-v4.1-flash-1017-ultrafast, humansand/ampersand-v0.1, nace-ai drex, parallel-decisions-fast).
- **MiniMax H3 image generation and editing** (TS c4c8523cc3): `minimax.ImageModel` / `Image`, `Config.ImageBaseURL`. Vercel Sandbox git and tarball sources.
- **Core and harness API**: `ai.DownloadOptions.Transport`, `types.FileContentBlock.LegacyContentType()`, `langchain.LangGraphConnectionError` / `LangGraphHTTPError`, `(*providererrors.ProviderError).ResponseHeader(name)`, `harness.AgentSettings.CallOptionsSchema`, `claudecode.Settings.AutoMode` (TS 5c3842f9d0), MCP `RegisterOAuthClientWithOptions` / `TrustedOrigin`, `ElicitationRequest.Extra` / `ElicitResult.Extra`, `providerutils.NormalizeProviderOptionsObject`, JSON tags on `alibaba.AlibabaVideoModelOptions` / `AlibabaVideoMediaItem`.
- **Core API**: `providerutils.ZodURLValue`, the zod `z.url()` output of an option value; `telemetry.TelemetryToolCallStartEvent.ArgsText`, the tool call's raw input text; `internal/jsdate` (Go-internal) is the shared `Date.parse` port behind `harnessutil.ParseJSDate`.
- **Streamed array output is parsed incrementally** (TS 91a67c2f56): `StreamText` ArrayOutput and `StreamObject` array mode validate each element once instead of reparsing the whole text per chunk.
- **TS ai@7.0.181 port** (TS `2ebc78b654..a457990a33`): Liquid (`pkg/providers/liquid`) and ScaleDown (`pkg/providers/scaledown`) decision providers; Baseten `DecisionModel`, AssemblyAI `assemblyai-stt-3-7` and `assemblyai-tts-1` (`SpeechModel`), HeyGen decision models, Perplexity grounded decisions; `google.MCPServerTool` (Interactions remote MCP servers, header values redacted in telemetry); `gateway` `GatewayAccessPolicyDeniedError` and regenerated model IDs; Gemini 4 Hydrogen / Neon reasoning levels, Google file inspection options and live transcription VAD; OpenAI per-model capability table, Responses `inputTransformations` and registered `additionalTools`; Azure MAI-Image-2.7 with `background`; xAI per-model reasoning table; `GenerateTextOptions.OnWarning` / `StreamTextOptions.OnWarning`, `StoppedBy` on results and end events (`provider.StreamChunk.StoppedBy` declared), steering end reasons and `WithSteerInterrupt`, `DecideOptions.ExperimentalDownload`; the experimental extraction model spec (`provider.ExtractionModel`, `providerutils.ExtractionLanguageModel`, `testutil.MockExtractionModel`); `UIMessageStreamResultOptions.RedactToolErrors`; `mcp.CreateMCPTools`; `SandboxProcessOptions.MaxOutputLength`; `vercel.CreateSessionOptions.TemplateName`; ACP `Settings.WriteProtectedPaths` and `harnessutil.IsSandboxWriteProtectedPath`; `bridge.ChannelOptions.KeepAlive` and `claudecode.Settings.KeepAlive`; `ai.RealtimeConnectionsProvider` / `RealtimeConversationProvider`; `WorkflowAgent.ToolApproval` / `ToolOrder`. Bridges pinned at ai@7.0.181: acp 1.0.133, claude-code 1.0.197, codex 1.0.195, deepagents 1.0.193, github-copilot 1.0.90, grok-build 1.0.132, opencode 1.0.196, cursor 1.0.108.
- OpenAI Responses: `promptCacheOptions` 12h TTL and prewarm, shell tool
  `timeoutMs`/`maxOutputLength`, `additionalTools` and
  `omitFromRequestTools`. Azure `ToolSearch` and per-deployment model
  settings. Mistral Conversations API. Groq browser search.
- MCP: per-request timeouts (`mcp.WithRequestOptions`),
  `InitializationOptions`, and an opt-in stdio `Shell` mode.
- Cohere `EmbeddingType` and Embed v5 dimensions. ElevenLabs music, sound
  effects and dialogue.

---

## Security

Most of these fixes were also released in v0.5.3. If you are on v0.5.2 or
earlier, upgrade to either.

- **Harness protected paths compare filesystem identity** (TS 0f4f233358). A case or Unicode variant of a protected path (`.CLAUDE/settings.json`, an NFD spelling) was writable without approval where the protected name did not exist yet, in the Go sandbox guard and in the vendored acp / claudecode / opencode / deepagents bridges. Both now compare existing components by device and inode and missing names conservatively; a failed identity check requires approval. The bundled guards were run under node against the old bundles (bypassed) and the new ones (protected); no adapter was run end to end as a live process, GitHub Copilot / Grok Build / Cursor are covered through the acp bundle, and Windows and case-sensitive volumes were not run. Not in v0.5.2 (no write protection there).
- **Dependency refresh**: OpenTelemetry 1.47.0 (telemetry output unchanged), x/net/sys/text, chi 5.5.0 (includes GHSA-j6qf-3m9c-vwj3 fix, example-only) and fiber/v2 2.52.16 (CORS hardening, example-only; fiber/v2 is now deprecated upstream).
- **Harness bridges authenticate with a per-session public key** (TS c849d37dac). The sandbox received a shared bridge token (`BRIDGE_CHANNEL_TOKEN`, `agent_bridge_token`), so code in the sandbox could act as the host. Every bridge adapter (claude-code, acp, cursor, github-copilot, grok-build, codex, opencode, deepagents) now generates an Ed25519 key pair per spawn, gives the sandbox only `BRIDGE_AUTH_PUBLIC_KEY`, and signs the bridge challenge with the host-only private key; `MintBridgeToken` is ignored (see [Breaking changes](#breaking-changes-with-migration)).
- **Code mode approvals fail closed**. Code mode ran a host tool without approval when `ToolApproval` was an unnamed func literal or a `ToolApprovalStatus` / string, even `"denied"`; it now resolves them as `GenerateText` does, and `Tool.ValidateInput` runs before `Execute`.
- **Cyclic tool outputs, deeply nested JSON and map-valued validation errors no longer crash the process**: `ToJSONValue` detects cycles, `jsonorder.Parse` and the Gemini ordered decoder stop past 10000 nesting levels, and `WrapValidationError` no longer panics on map or slice values.
- **Cross-origin redirects drop `Cookie` and `Proxy-Authorization`** (undici fetch), in the shared provider client and the MCP and Vercel Sandbox clients, beside `Authorization`. The Google realtime client-secret error no longer includes the `?key=` URL.
- **Downloads stay DNS-pinned by default** (TS 2ebc78b654): TS made connect-time DNS protection opt-in; Go keeps it on and adds `ai.DownloadOptions.Transport` as the opt-in counterpart (see Known differences).
- **Credential headers stay out of telemetry in any case**: `telemetry.GetBaseAttributes` skipped `Authorization`, `x-api-key` and `api-key` only in that spelling, so a lower-case `authorization` header became a span attribute. It now matches them case-insensitively.
- **Telemetry recording flags are honored by every integration and diagnostic subscriber** (TS 8da48db187). With `RecordInputs` / `RecordOutputs` false, custom integrations, `SubscribeDiagnostic` handlers and the object callback events on the diagnostic channel still received prompts, outputs, tool arguments, raw errors, provider metadata and bodies. They now get a filtered copy, and OpenAI MCP / code interpreter / shell credentials are redacted from telemetry tool definitions (TS 7bb309d132).
- **MCP OAuth binds tokens to the server and rejects downgrades** (TS ae13fcea03, dc0f7f243d, f608c056a2): `resource` is always sent, an unbound refresh token is cleared before a new client registration can lend it a binding, and discovery rejects https to http redirects.
- **Validated downloads reject HTTPS to HTTP redirects** (TS f608c056a2), trusted-origin hops included.
- **Credential transports stay on their origin**: Vertex MaaS (TS 977231e913), Vertex OAuth and express, AI Gateway, Vertex Anthropic, Bedrock Anthropic, Bedrock Mantle, Anthropic on AWS, the Azure Entra token transport, the Vercel Sandbox API client and the MCP transports no longer send credentials to a cross-origin redirect hop.
- **Harness bridges resynced to ai@7.0.165**: Deep Agents and OpenCode ask before file access outside the work directory, claude-code ignores project `.claude/` settings and hooks, Cursor and Grok Build ignore repository configs, hooks and MCP servers, and Grok Build reads go through ACP approval.
- **Anthropic computer toolset member calls are checked** (TS a161c0a665): the API's member is the action, and unknown, disabled or undeclared members fail closed, also in batch results.
- **OpenCode GitLab credential brokering is limited to the chat token exchange** (TS 138d66eb78). The real `GITLAB_TOKEN` was injected into every sandbox request to the GitLab host that carried the placeholder bearer, so sandboxed code could call any GitLab API with the user's token. It is now injected only into `POST <instance>/api/v4/ai/third_party_agents/direct_access` with the exact placeholder header.
- **Approval continuations rebuild the tool's metadata from the server tool** (TS 857ca45151). `ToolMetadata`, `Dynamic` and `Title` of an approved call came from client-supplied history, so a forged history could change what a `ToolApproval` policy, input refiner or the tool saw (for example a read-only flag a policy auto-approves on). They now come from the current server tool before signature checks, refinement and the policy.
- **Topaz input-video uploads reject redirects** (TS c66402d340). net/http resent the whole video body to a 307/308 target.
- **fx guarded writes close the symlink-swap window**. In the fx libfx runtime under `allow-edits`, a sandbox process could swap a path component for a symlink between the write-protection check and the write and redirect an auto-approved edit into `.fx` or `.agents/skills`. A path with a symlink component now needs approval, and an edit approved by the mode is written through one pinned directory (checked again, entered without following symlinks, a temp file created exclusively and written through its descriptor, then renamed over the target). The content travels in the sandbox command (it is never staged through the host file API), and the capability probe writes only through names it pinned. Files the rename cannot replace faithfully (hard-linked, read-only, special or another user's files, files in unwritable directories) and content over 67,500 bytes ask for approval, and the approved write is in place; setuid / setgid / sticky bits are not carried over, and a write whose check could not be made fails. The guard assumes honest sandbox tools. It needs bash with GNU coreutils or uutils coreutils (uutils 0.10.0 is checked on CI); with macOS / BSD tools or BusyBox every edit asks for approval. The ACP bridge adapters (cursor, grokbuild, githubcopilot, fx sandbox ACP) check and write inside the bridge and keep the window, as TS does. See [Write-protected paths](../docs/10-build-a-chat-app/03-coding-agents-harness.mdx#write-protected-paths). Not in v0.5.2 (no write protection there).
- **Telemetry credential redaction fails closed**. A provider tool config with a func member, a tool definition that cannot be encoded, or a request / response body that is not one JSON object (JSON Lines, a BOM, trailing text) reached integrations and diagnostic subscribers with its credentials. Such values are now redacted: text bodies are read by structure (JSON values, JSON Lines, concatenated values, server-sent event payloads, double-encoded JSON strings, lists of bodies), and a text that starts like JSON but does not decode is replaced by `"[redacted]"`. Redaction covers provider tool credentials and Gateway BYOK values only (see [known differences](../docs/08-migration-guides/known-differences.mdx#telemetry-redaction-scope)).
- **Telemetry redacts credential header values** (a deliberate difference from TS). Event `Headers`, provider error headers, spans (`ai.request.headers.*`) and diagnostic payloads keep each header name and carry `"[redacted]"` for authorization, cookie, API key and other credential headers (`telemetry.IsCredentialHeader`); rate-limit and count headers stay visible. The decide and extract End events no longer carry their embedded Start event's credential headers and Gateway BYOK values. See [known differences](../docs/08-migration-guides/known-differences.mdx#telemetry-credential-headers).
- **A panicking approval or policy function denies the tool call**. A panic in `ToolApproval`, `NeedsApproval`, a `policy.Shadow` / `WrapMCPTools` function, `PolicyClient.Evaluate`, a code mode approval function or the agent `ToolApprover` re-panicked out of `GenerateText` and crashed the process from `StreamText`; the call is now denied with the panic value in the reason. An approval or policy function that ends its goroutine (`runtime.Goexit`) is denied the same way, except in code mode (the tool call fails) and the agent `ToolApprover` (the goroutine that called `Execute` ends). The SDK runs a function you supply for `ToolApproval` or `NeedsApproval` on a goroutine it starts for that call.
- **`policy.Shadow` and `policy.WrapMCPTools` call every approval form** (affects v0.5.0 to v0.5.3). An approval passed as an unnamed function literal, a declared function or a method value, a typed per-tool map (or a static status in one), a function returning an unknown status, or a value of an unsupported type was never called: with `Enforce` the tool ran, and `WrapMCPTools` gave the fallback. Every form is now called; unknown statuses and unsupported values deny with a reason. On v0.5.x, wrap the function as `types.GenericToolApprovalFunc(f)` (per tool: `map[string]interface{}{"tool": types.GenericToolApprovalFunc(f)}`) and return only the four documented statuses. See the [advisory](../docs/security/ADVISORY-Policy-Approval-Fail-Open.md).
- **Vercel sandbox policy mutations no longer drop native response (deny) rules** (TS 44a4261e52), and an API-shaped custom session policy is no longer read as allow-all.
- **Harness bridges resynced to ai@7.0.162**: Claude Code file tools outside the work directory need approval and skill files are trusted only under the new `readableSkillRoots` start-frame field; ACP file approvals are scoped to the workspace; OpenCode ignores a repository's `opencode.json` / `.opencode/` settings.
- **Code mode: the TypeScript stripper is bounded.** It runs on model-written
  code before the sandbox starts, outside its timeout. Deep nesting, long
  `a<b,` lists and long runs of unterminated regex candidates could keep a
  core busy for tens of seconds per snippet. The work is now bounded, and
  source nested deeper than 256 levels is passed to the engine unstripped.
- **Code mode: sandboxed scripts no longer see Go stack traces** or host
  source paths when a host function panics or a WASM call fails. A panic in
  a host tool is a tool failure instead of a process crash.
- **Legacy `ToolLoopAgent` loop fails closed on approvals.** `Execute` and
  `GenerateAgent` ran a tool when its approval resolved to an unknown status
  (a typo such as `"aproved"`) or `ToolApproval` held an unsupported type.
  Both now fail the run with an error, as in `GenerateText` (see "Tool
  approval and tool-context errors fail the call").
- **Gladia no longer sends the API key to a foreign `result_url`.** The poll
  URL comes from the server's response; credentials now go only to the
  configured API origin.
- **Wrapper providers no longer send another provider's API key.** With no
  key of their own, Baseten, Cerebras, DeepInfra, Fireworks, Together,
  Vercel, Vertex MaaS and the Azure delegates fell back to `OPENAI_API_KEY`,
  and Azure DeepSeek to `DEEPSEEK_API_KEY`. Each now reads only its own key
  (see [Breaking changes](#breaking-changes-with-migration)).
- **Download SSRF blocklist.** `.internal` hostnames are blocked before DNS
  resolution, hostnames are mapped through IDNA (UTS #46) first so fullwidth
  forms such as `ｌｏｃａｌｈｏｓｔ` cannot bypass the checks, and a trailing
  dot (`localhost.`) no longer bypasses them.
- **MCP OAuth.** Metadata URLs with `javascript:`, `data:` or `vbscript:`
  schemes are rejected. The protected-resource check compares normalized
  paths, so `https://host/api/../admin` no longer counts as being under
  `https://host/api`. Pre-registered confidential clients must be bound to
  an issuer (see [Breaking changes](#breaking-changes-with-migration)).
- **Multipart uploads strip CR/LF from part header values**, so a file name
  cannot inject header lines (OpenAI and xAI file uploads, OpenAI batch).
  Low severity.
- **Vertex Gemini Live transcription** dials the host derived from the
  location, not `BaseURL`, and validates the location before sending the
  bearer token. Low severity.
- **Bedrock event stream** rejects a declared frame length over 16 MiB
  instead of buffering it.
- **Harness credentials.** ACP (and fx) authentication files are written
  with mode 0600 and must be relative paths without `..`. Local sandbox
  session directories are owner-only, and the new `Options.HostEnv`
  allowlist limits the inherited environment. Harness JSON parsing rejects
  `__proto__` and `constructor.prototype` keys.
- **Response-derived IDs** (ByteDance, KlingAI, fal transcription, Luma,
  Rev.ai) are encoded as single URL path segments, so an ID cannot change
  the request path. BFL no longer forwards custom headers to its image
  delivery hosts, and OpenAI-compatible image downloads send credentials
  only to a same-origin URL.
- Tool approval signatures: an empty (non-nil) or whitespace-only `ExperimentalToolApprovalSecret` signed and verified with an empty or guessable HMAC key, so a client could forge the approval of any tool call. `SignToolApproval` and `VerifyToolApprovalSignature` now return an error for such a secret, the approval request carries no signature and resuming it fails with an invalid-signature error. Affected: v0.5.0 to v0.5.3. See [the advisory](../docs/security/ADVISORY-Approval-Signature-Empty-Secret.md).
- `agent.AgentConfig{ToolApprovalRequired: true}` without a `ToolApprover` ran every tool. The call is now denied. Affected: v0.5.0 to v0.5.3. See [the advisory](../docs/security/ADVISORY-Agent-Tool-Approval-Required-Without-Approver.md).
- Downloads refuse a zoned IPv6 literal and a hostname whose DNS answer holds no readable address instead of skipping the address check.
- OpenAI provider tools: an unknown key in the args of a provider tool or in the MCP `requireApproval` and `allowedTools` shapes is a type validation error. It was dropped, so a restriction written as `{always: ...}`, `{tool_names: [...]}` or `filters.allowed_domains` left the tool unrestricted. See [the advisory](../docs/security/ADVISORY-Provider-Tool-Restrictions-Widened.md).
- Anthropic: an unknown key in `mcpServers[].toolConfiguration`, in the args of web search, web fetch, computer, text editor and advisor tools, or in the `providerOptions.anthropic` of a function tool is an error. It was dropped, so an `allowed_tools` or `allowed_domains` restriction left the server or tool unrestricted.
- xAI: an unknown key in the args of the `mcp`, `web_search`, `x_search`, `image_generation` and `file_search` tools is a type validation error; it was dropped, so an `allowed_tools` restriction left the MCP server unrestricted.
- Google Interactions: a tool (`mcp_server`, `computer_use`, `google_search`, `file_search`, `google_maps`, retrieval) with an argument key it does not know is dropped with an `unsupported` warning. The key was dropped, so the tool ran unrestricted.
- Open Responses `allowedTools` is validated: a value that is not an object, an unknown key, an empty or non-string `toolNames` and an unknown `mode` are an `InvalidArgumentError`; they sent no `tool_choice` restriction, so the model could call every tool.
- MCP OAuth: an authorization response without `iss` is refused when the authorization server advertises `authorization_response_iss_parameter_supported` (RFC 9207), and OAuth metadata URLs (authorization servers, authorization, token and registration endpoints, `jwks_uri`) must be http or https.
- `harness.NewAgent` refuses a `PermissionMode` that is not `allow-reads`, `allow-edits` or `allow-all`; any string was accepted, and an adapter without a mapping (ACP) ran with its default permissions. Every adapter's `DoStart` (ACP, Claude Code, Codex, OpenCode, Deep Agents and fx, which is new in v0.6.0) refuses an unknown mode. See [the advisory](../docs/security/ADVISORY-Harness-Permission-Mode-Unvalidated.md).
- Policy decision objects: a per-tool decision object with a non-string or unknown `type`, or with no `type` (`{"status": "denied"}`, `{"allow": false}`), ran the tool under an enforced `policy.Shadow`; it now denies. An OPA answer with an unknown `decision` beside `"allow": true`, or `{"decision": "allow", "allow": false}`, was approved; it now denies. See [the advisory](../docs/security/ADVISORY-Policy-Approval-Fail-Open.md).
- `policy.WrapMCPTools` ignored a top-level static or decision value and gave every tool the fallback, so a static `denied` with the fallback `approved` approved every tool. It now applies the value to every tool, as `Shadow` reads it; unsupported top-level values deny.
- OPA evaluations are bounded: `OPAPolicyOptions.Timeout` and `CapabilityMiddlewareOptions.Timeout` (default 10 seconds, negative turns the bound off) deny on timeout, and `MaxLateEvaluations` (default 64, expiring after 20 times the timeout or one minute) denies new calls at once while a client that ignores its context holds that many late evaluations. A hung server used to hold the call for ever.
- Telemetry redaction reads the unexported fields of Go values held in `Tools`, `Request`, `Response`, `FinalResponse` and `Body`, the promoted fields of an embedded unexported struct and a `Body` of any Go type, and replaces a call's `gateway` provider options when they cannot be read. It redacts on a copy and no longer writes through a caller's embedded pointer. A holder whose unexported part contains itself or is past the size limit is unreadable: a tool list becomes `"[redacted]"`, metadata its zero value. [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-redaction-go-values)
- `policy.WrapMCPTools` gave a typed nil `*types.ToolApprovalResult` per-tool entry no approval (the tool ran whatever the fallback); it gets the fallback. Present in v0.5.0 to v0.5.3. See [the advisory](../docs/security/ADVISORY-Policy-Approval-Fail-Open.md).
- Open Responses ignored `allowedTools` under a family key that came after another key with options, and a tool choice that named a missing tool was sent as it was (xAI Responses sent no tool choice). The restriction now applies or the call fails. Present in v0.5.0 to v0.5.3. See [the advisory](../docs/security/ADVISORY-Provider-Tool-Restrictions-Widened.md).

---

## Breaking changes, with migration

Every change that can need an edit is listed below, one line each, with a
link to its entry in the
[v0.5 to v0.6 migration guide](../docs/08-migration-guides/from-v0.5-to-v0.6.mdx). Each guide entry says what
changed, how to tell whether you are affected, what to do, and its kind:
`compile error`, `silent behavior change`, `wire/protocol change` or
`error text only`. The guide has seven pages: its entry page has a checklist
for coding agents and links to a quick-scan table of patterns to search for
and to the pages that hold the entries. Entries marked
(v0.5.3) also shipped in v0.5.3.

### Compile-time changes

- **GenerateObject and StreamObject MaxRetries is a pointer** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#object-maxretries-pointer)
- **Telemetry RecordInputs and RecordOutputs are pointers, and unset records** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#telemetry-record-pointers)
- **Evaluate end-event struct literals use the Decide field names** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#evaluate-event-literals)
- **Unkeyed acp.TextContentBlock literals** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#acp-text-content-block)
- **Unkeyed types.ToolApprovalOptions literals** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tool-approval-options-literals)
- **Some structs are no longer comparable** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#non-comparable-structs)
- **KlingAI multi-shot index and element ID are float64** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#klingai-float64-fields)
- **WorkflowStreamOptions.ExperimentalTransform is removed** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#workflow-stream-experimental-transform-removed)
- **Moonshot model family helpers are removed** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#moonshot-model-family-helpers)
- **ResolveEmbeddingDimensions returns an interface value and a flag** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#resolve-embedding-dimensions-signature)
- **The Detail fields of OpenAI Responses image parts are interface values** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#openai-responses-image-detail-interface)

### Behavior changes that can break callers

- **Duplicate tool names are rejected.** The duplicate-name check exempts names shared only by tools of type `provider`. Text batches still require matching provider-facing definitions within and across requests, and reject mismatches on `requests`. [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#unique-tool-names)
- **Streaming tool-call deltas now distinguish a missing type from a supplied empty type.** Custom providers should use keyed `ToolCallDelta` literals. [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#tool-call-tracker-deltas)
- **MCP request timeouts return `*mcp.MCPClientError` wrapping `*mcp.TimeoutError`.** An agent or workflow sends the timeout to the model as a tool error. [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-request-timeout-tool-error)

#### Core text and streaming

- **StreamTextResult.Text() is the final step's text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-text-final-step)
- **Output is the text when no Output option is set** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#output-default-text)
- **PartialOutput is the step's text when no Output option is set** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#partial-output-default-text)
- **OnFinishEvent aggregates across steps** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#on-finish-aggregates)
- **Step content tool results keep the raw tool output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#step-content-tool-result-raw-output)
- **Usage.TotalTokens is input + output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#total-tokens)
- **ReasoningText joins parts with no separator** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#reasoning-text)
- **StreamText OnError sees error parts only** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-onerror)
- **A StreamText PrepareStep model applies to one step** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-preparestep-model)
- **StreamText fires OnLanguageModelCallStart once per attempt** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-call-start-per-attempt)
- **StreamText OnChunk sees every error part before OnError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-onchunk-error-parts)
- **StreamText OnError runs for the error parts the stream delivers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-onerror-transformed-parts)
- **A retried StreamText step drops the failed attempt's raw finish reason** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-retry-raw-finish-reason)
- **A stream retry with a transform keeps only the recovered attempt** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-retry-transform-content)
- **A later StreamText step that fails to start ends the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-continuation-failure-end)
- **StreamText keeps the request body only when asked** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-request-body)
- **The StreamText full stream drops the Go-only markers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-full-stream-markers)
- **Truncated streams finish with interrupted** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#truncated-streams-interrupted)
- **Close stops every stream, also before the first Next** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-close-stops-next)
- **A caller cancellation is not a TimeoutError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#caller-cancel-not-timeout)
- **A cancel during tool-call repair returns the abort reason** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#repair-abort-reason)
- **The per-step timeout starts before PrepareStep** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#step-timeout-before-preparestep)
- **MaxTokens below 1 is rejected** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#max-tokens-min)
- **Start events report a Prompt string as a user message** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#start-event-messages)
- **Deprecated tool execution callbacks run only when the new one is unset** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tool-execution-callback-aliases)
- **A PrepareStep that sets only System changes the step instructions** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#preparestep-system-override)
- **PrepareStep messages may contain system messages (GenerateText, ToolLoopAgent.Generate, WorkflowAgent; not StreamText)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#preparestep-system-messages)
- **ExperimentalStreamTranscribe reports the cancel reason after Close** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-transcribe-cancel-reason)
- **Stop conditions run only when the loop would continue** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stop-conditions-only-when-continue)
- **Generated IDs use the TS formats** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#generated-id-formats)
- **JSON is not HTML-escaped** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#json-not-html-escaped)
- **The final SSE event needs its blank line** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#sse-final-event)
- **Rerank `OnEnd` gets its own ranking** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#rerank-onend-ranking-copy)
- **EmbedMany returns the first batch failure in time** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#embedmany-first-failure)
- **Response headers fall back to GenerateResult.ResponseHeaders** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#response-headers-fallback)
- **StreamObject logs warnings only after a finish part** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamobject-warning-logging)
- **StreamObject provider metadata comes from the finish part** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamobject-finish-provider-metadata)
- **StreamText steps carry their warnings** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-step-warnings)
- **A cancellation during tool execution aborts the StreamText step** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-abort-during-tools)
- **StreamText ExperimentalContext follows a PrepareStep runtime context** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-experimental-context-prepared)
- **Embed rejects only a missing embedding, with InvalidResponseDataError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#embed-no-embeddings-invalid-response)
- **A StreamText step's response headers are its own** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-step-headers-per-step)
- **Timeout.PerChunk starts with the first output chunk; FirstChunk bounds the wait for it** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-per-chunk-after-first-output)
- **ExperimentalStreamTranslate reports an unknown part type with the TS text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-translate-unsupported-part-text)
- **TimeoutError reads like the TS abort reason ("Chunk timeout of 50ms exceeded", "The operation was aborted due to timeout")** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#timeout-error-text)
- **The abort part and UI abort chunk reason use the TS text ("AbortError: This operation was aborted", "TimeoutError: ...")** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#abort-part-reason)
- **StreamText reports a step or total timeout as TimeoutError during stream retries, downloads, tool input callbacks, parsing and approvals** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-timeout-classification)
- **A tool that returns after its timeout keeps its result (TS only aborts the signal)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tool-timeout-result)
- **StreamText with an Output merges the first text block's deltas until the parsed partial changes, and a delta without metadata repeats the block's latest provider metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-output-text-deltas)
- **The SmoothStream prefix error names the match and the buffer, as TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#smooth-stream-prefix-error)
- **jsonparser.FixJSON repairs a partial array start such as `[-` to `[]`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#fix-json-array-start)
- **StreamText streams each tool result when its execution settles (concurrent results can arrive out of model-call order)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-live-tool-results)
- **StreamText step `ToolResults` follow the step content order (streamed provider results before local ones)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamtext-tool-results-content-order)
- **StreamText can report resumed approved tool results as they become available** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-resume-completion-order)
- **StreamText forwards the tool-call part before an approval failure and the step's parts through finish-step before a ToModelOutput failure, as TS does** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-failure-part-order)
- **A SmoothStream chunk detector failure ends the StreamText run with the error instead of an error part, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#smooth-stream-detector-error-ends-run)
- **StreamObject reports the provider stream's request body** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamobject-request-body)
- **A failing ToModelOutput no longer skips the remaining limited tool calls** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tomodeloutput-error-concurrency)
- **Middleware-wrapped streams keep the provider request body and URL** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#middleware-request-metadata)
- **Timeout contexts end with the TS TimeoutError cause (context.Cause), also for StreamText chunk and first-chunk timeouts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#timeout-abort-reason)
- **StreamText OutputErr() reports the TS no-output rejection for a failed run** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-output-err-no-output)
- **StreamTextResult.PipeTextStreamToResponse writes status 200 and the text/plain content type first** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-pipe-text-head)
- **Reasoning-file parts marshal in the TS message shape (data string, no fileData)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#reasoning-file-message-json)
- **StreamObject stream failure calls only OnError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#streamobject-stream-failure-callbacks)
- **Transcribe ignores a generic downloaded content type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#transcribe-audio-media-type)
- **Transcribe sends URLs to providers that take them** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#transcribe-native-url)
- **Uploaded videos are counted, not converted** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#video-uploaded-outcome)
- **GenerateText lists invalid tool call errors before executed results** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#generate-text-invalid-tool-errors-first)
- **StreamObject publishes a null partial** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-object-null-partial)
- **Tool choice is checked only when the model call finishes** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-tool-choice-no-finish)
- **Empty text block IDs are unique across steps** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-empty-part-id)
- **CosineSimilarity length error text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#cosine-similarity-error-text)
- **GenerateVideo drives start/status-only video models itself** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#video-start-status-only-models)
- **Downloads have no client timeout; set a context deadline** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#download-no-timeout)
- **OutputErr reports a stream failure or abort** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-output-err-failure)
- **Cancelling during a step's end callbacks aborts the run** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-abort-at-step-end)
- **Provider-executed MCP calls no longer get a client tool-not-found result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#provider-executed-mcp-no-client-error)
- **GenerateText has no 1000-step ceiling** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#generate-text-no-step-ceiling)
- **GenerateObject and StreamObject call IDs start with aiobj-** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#object-call-id-aiobj)
- **StreamObject calls OnError for preparation failures** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-object-onerror-prep)
- **Generated file URLs use ExperimentalDownload** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#generated-file-experimental-download)
- **Sandbox description no longer added to the system prompt** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#sandbox-description-not-in-prompt)
- **DefaultSettingsMiddleware and PrepareStep merge typed provider options** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#default-settings-typed-options-merge)
- **DefaultSettingsMiddleware results share no top-level map with the settings** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#default-settings-results-own-maps)
- **A panic or runtime.Goexit in a model, stream, transport or function you implement is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#caller-code-panics-and-goexit-become-errors)
- **The full stream carries only the TS stream parts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#full-stream-omits-lifecycle-markers)
- **A text stream response body ends with the stream's error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#text-stream-response-body-error)
- **tool-input-start carries the tool title and metadata** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tool-input-start-title)
- **Deltas after a block ends are flagged, not recorded** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#orphan-block-delta-error)
- **StreamText output errors carry the final step's usage and response** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-output-final-step-context)
- **Zero timeouts use the TS error text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#zero-timeout-text)
- **Decision question and option keys follow JS key order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#decision-js-key-order)
- **testutil.MockTextStream.Read follows io.Reader** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#mock-text-stream-read)
- **Element streams follow the TS output stage** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#element-stream-first-block)
- **Element streams read their own stream cursor** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#element-stream-own-cursor)
- **Streaming transcription responses carry no body** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-transcribe-response-body)
- **Streaming audio results wait for the FullStream reader** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-audio-fullstream-demand)
- **Transcribe reports undecodable base64 audio with the TS text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#transcribe-base64-error-text)
- **Video image data strings with an http(s) URL are sent as URLs** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#video-datastring-url)
- **Cancellations with a cause return the cause** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#cancellations-return-cause)
- **Numbers beyond the double range read as Infinity and are written as null** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#out-of-range-numbers)
- **Output number limits and LangGraph step, index and id details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#output-number-limits-langgraph-step-index-id)
- **Tool error values, LangGraph event data and object metadata keys** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tool-error-values-langgraph-event-data-object)
- **Tool-call replay, approval metadata and LangGraph interrupts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#tool-call-replay-approval-metadata-langgraph)
- **Step warnings include the prompt warnings** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#step-prompt-warnings)
- **Approval messages, warning text and stream content port details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#gen-port1-details)
- **Self-referencing pointer types end instead of hanging** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#self-pointer-types)
- **`schema.ApplyDefaults` keeps JSON leaves and returns unchanged values as given** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#schema-apply-defaults-json-form)
- **`schema.Validate` reports a schema that nests itself without end** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#schema-validate-deep-self-nesting)
- **Values nested more than 10,000 levels are an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#depth-limit-10000)
- **WebSocket streams close without waiting for a blocked write; Err() is nil after your own Close** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#websocket-close-blocked-write)
- **Invalid alternate endpoint errors in Alibaba, AssemblyAI, MiniMax and Baseten identify the configured field.** Baseten chat and embedding factories return invalid `ModelURL` errors before model use. [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#configured-endpoint-error-field)
- **Recovering JSON encoders contain faults while inspecting marshaler errors.** An arbitrary custom cause can be replaced with its error text. [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#recovering-json-marshaler-errors)
- **A panicking MarshalJSON is an error, not a crash** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#marshaler-panic-error)
- **StreamText stream retries wait with exponential backoff** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-retries-backoff)
- **Streaming transcription and translation errors carry the provider error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-transcription-error-cause)
- **A panicking caller callback no longer ends the process** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#caller-callback-panics-contained)
- **runtime.Goexit in a tool or callback fails the stream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#goexit-in-tool-fails-the-run)
- **A panic in a parallel tool call is re-raised on the caller** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#parallel-tool-panic-reraised-on-caller)
- **After an error, these streams and helpers stop serving data** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-error-ends-the-stream)
- **The size limit for values that share containers now sees boxed values and embedded pointers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#shared-values-size-limit-boxed-values)

- **Copies, merges and walks of values that share containers are bounded** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#shared-containers-copies-bounded)

#### Prompts and validation

- **Prompt validation matches TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#prompt-validation)
- **GenerateObject and StreamObject reject system messages in Messages** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#object-system-messages)
- **Invalid instructions are an InvalidPromptError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#invalid-instructions)
- **Tool calls without results fail the prompt** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#missing-tool-results)
- **The JSON Schema validator enforces more keywords** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#json-schema-validator)
- **Struct-tag schemas validate the decoded value** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#struct-schema-validates-decoded-value)
- **Struct-tag schemas send their fields to the model** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#struct-schema-json-schema)
- **URL file parts are WHATWG-normalized (as TS url.toString()); an unparseable URL fails with "Invalid URL"; FileData.OriginalURL added** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#url-file-part-normalized)
- **Reasoning-file data URLs take their media type; unsupported reasoning-file variants use the TS error text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#reasoning-file-data-url-media-type)
- **types.ImageContent prompt parts log the TS "image" content part deprecation warning** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#image-part-deprecation-warning)
- **ExperimentalDecide reports non-finite numbers and cycles with the TS texts and no longer overflows the stack on a cyclic value** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#decide-serializable-json)
- **Decide passes empty provider options as an empty map** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#decide-empty-provider-options)
- **Base64 string file data (`FileData.DataString`) gets its detected image media type, and data that is not base64 fails the call, as TS detectMediaType** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#file-data-string-media-type)
- **Legacy tool-result content types (`file-data`, `file-url`, `image-url`, ...) log the TS deprecation warning and drop the `filename` / `mediaType` TS drops** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-tool-result-content-deprecation)
- **`GetTextFromDataURL` returns the TS atob string when no charset is declared and decodes a charset like TS `TextDecoder`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#data-url-text-ts)
- **Empty text parts with provider metadata stay in response messages** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#empty-text-provider-metadata)
- **Empty text parts are removed from prompts before the model call** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#prompt-empty-text-parts)
- **Validated downloads reject HTTPS to HTTP redirects** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#download-https-downgrade)
- **Data URLs without a ;base64 marker are accepted** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#data-url-without-base64-marker)
- **ExperimentalDownload is called on every prompt conversion** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#download-called-with-empty-plan)
- **File media types are passed on as given** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#file-media-type-unvalidated)
- **A data URL in the data file variant reports the TS text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#data-variant-data-url-text)
- **Legacy image-data and file-data tool results keep their media type** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-tool-result-media-type)
- **A nil provider option override replaces the base value** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-options-null-override)
- **Workflow schema serialization: panicking marshalers are an error, json:"-" fields are not a cycle** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-marshal-schema-errors)
- **ConvertToModelMessages fails on a UI tool input that cannot be encoded** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#convert-ui-tool-input-unencodable)
- **Downloads refuse a zoned IPv6 address and an unreadable DNS answer** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#download-url-validator-zoned-ipv6-dns)
- **Downloads judge an IPv6 address that embeds an IPv4 address by that IPv4 address** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#download-url-embedded-ipv4)

#### Tools

- **Tools in a step run concurrently** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tools-concurrent)
- **An unset ToolChoice reaches the model as auto** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-choice-auto)
- **ToolChoice none is enforced** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-choice-none)
- **A StreamText tool choice violation ends with finish** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-choice-violation-finish)
- **A provider-executed tool call is never run locally** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-executed-not-local)
- **Provider tool results stay in the assistant message** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-tool-results-assistant)
- **ToolResults holds no bookkeeping entries** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-results-bookkeeping)
- **Provider tool calls are validated against the tool's Parameters** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-tool-input-validation)
- **Tools with an OrderedSchema or a bare JSONSchemaValidator are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-input-ordered-schema-validation)
- **Provider tool output schemas match TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-tool-output-schemas)
- **Provider error results are tool errors** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-tool-error-results)
- **Streamed provider tool results carry the tool's metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#stream-provider-result-tool-metadata)
- **Response messages replay tool errors and outputs like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#response-tool-error-replay)
- **ToolResults holds only successful calls** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-results-exclude-failures)
- **Tool approval and tool-context errors fail the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-errors-fail-call)
- **The agent loop fails on a top-level static ToolApproval** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-static-tool-approval-error)
- **PrepareStep ActiveTools and ProviderOptions are applied** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#preparestep-active-tools)
- **Some provider tools are client-executed** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#client-executed-provider-tools)
- **Tool output NaN and Infinity become null in typed containers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-output-non-finite-typed)
- **A tool that returns an error value is a tool result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-error-value-result)
- **Invalid tool call errors carry no provider metadata** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#invalid-tool-call-no-provider-metadata)
- **GenerateText invalid tool call errors carry no tool metadata** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#generate-invalid-tool-error-no-tool-metadata)
- **StreamText invalid tool call errors carry the tool's title** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#stream-invalid-tool-error-title)
- **An invalid tool call's error follows the call in the stream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#stream-invalid-tool-error-position)
- **ToolCallRepairError messages show the cause as TS does** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-call-repair-error-message)
- **InvalidToolInputError shows its cause as TS does** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#invalid-tool-input-error-cause)
- **GenerateText resolves a deferred provider call from any tool-result or tool-error part** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#deferred-result-any-result-part)
- **RepairToolCall InputSchema of a tool without Parameters is the TS empty object schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#repair-input-schema-empty-object)
- **A tool without Parameters is sent the TS empty object schema (additionalProperties: false)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-without-parameters-schema)
- **Schema-valued and bare validator tool Parameters reach moonshot, Open Responses and OpenAI Responses as JSON Schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#schema-value-tool-parameters)
- **An invalid tool call's tool error reads `AI_NoSuchToolError: ...` / `AI_InvalidToolInputError: ...` as TS, and an unknown tool's empty input stays empty** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#invalid-tool-call-error-text)
- **Web fetch reports an invalid redirect Location as a `network_error` result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#web-fetch-invalid-redirect)
- **Invalid tool calls take `Title` and `ToolMetadata` from the tool only, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#invalid-tool-call-title-metadata)
- **Sandbox text file encodings are Node Buffer encodings (`latin1`, `base64`, `hex`, ...), not WHATWG labels** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#sandbox-text-node-encodings)
- **Executed tool results have no title** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#executed-tool-result-title)
- **A provider tool error without a value keeps its error undefined** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-tool-error-no-value)
- **Model tool calls take title and metadata from the tool** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#model-tool-call-tool-metadata)
- **Anthropic provider tools drop undeclared input keys** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#provider-tool-input-strip-undeclared)
- **toolwebfetch and toolbash count UTF-16 code units** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#utf16-lengths)
- **MCP, Vercel, Topaz, DeepInfra, OpenCode, Codex and Prodia details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#mcp-vercel-topaz-deepinfra-opencode-codex-prodia)
- **Anthropic advisor tool input is strict** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#advisor-input-strict)
- **An unset tool-caller entry leaves the tool unaffected** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-callers-unset-entry)
- **MCP, MiniMax, Topaz, Vercel Sandbox and DeepInfra details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#mcp-minimax-topaz-vercel-sandbox-deepinfra)
- **Struct schemas are closed; every SchemaFor parse path drops undeclared keys** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#schemafor-closed-objects)
- **SchemaFor describes the type as encoding/json reads it** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#schemafor-encoding-json)
- **Pointer fields are optional and nullable** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#schemafor-pointer-fields)
- **Validate rules and descriptions reach the schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#schemafor-validate-tags)
- **Typed tools use SchemaFor** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#typed-tools-schemafor)

- **A tool result or ordered schema with too many shared values is not normalised** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-result-shared-values-too-large)
- **Typed provider options that cannot be encoded fail the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#routed-tool-typed-options-unencodable)

#### Agents and approvals

- **A panicking ToolLoopAgent callback does not skip the other one** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-callback-panic-isolation)
- **Kept approval responses reach the model without providerExecuted** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-response-prompt-shape)
- **Legacy ToolLoopAgent approval IDs are generated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-approval-ids)
- **Legacy ToolLoopAgent tool results list provider results** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-tool-results-provider)
- **Legacy ToolLoopAgent tool messages carry the output's JSON value** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-tool-output-json-value)
- **Legacy ToolLoopAgent request messages leave out the instructions** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-request-messages)
- **The legacy ToolLoopAgent rejects a negative MaxRetries** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-negative-maxretries)
- **A legacy ToolLoopAgent step timeout is context.DeadlineExceeded** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-step-timeout-deadline)
- **The legacy ToolLoopAgent step timeout covers tool execution** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-step-timeout-tools)
- **An empty ActiveTools leaves no tools active in the legacy loop** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-empty-active-tools)
- **The legacy ToolLoopAgent follows the PrepareCall tools, tool callers and output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-preparecall-tools-output)
- **Legacy ToolLoopAgent steps carry the call ID** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#legacy-step-call-id)
- **The agent loop leaves provider-executed calls of unknown tools to the provider** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-provider-dynamic-unknown-tool)
- **AI Gateway authentication errors are wrapped** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#gateway-auth-error)
- **WorkflowAgent approval IDs are approval-toolCallId** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-approval-ids)
- **Resumed approval results carry their model output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-resumed-output)
- **WorkflowAgent PrepareStep overrides carry over to later steps** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-preparestep-carryover)
- **A failed WorkflowAgent Stream run fires OnEnd** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-failed-onend)
- **WorkflowAgent Stream usage sums the steps like core** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-usage)
- **The WorkflowAgent Stream root span ends with the run** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-root-span-end)
- **WorkflowAgent.Stream has no default step limit** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-no-step-limit)
- **The WorkflowAgent root span is ai.workflowAgent.stream for Generate too** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-root-span)
- **WorkflowAgent answers a provider tool call that got no result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-missing-provider-result)
- **WorkflowRunMultiplexer ends on a finish chunk** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-multiplexer-finish)
- **WorkflowRunMultiplexer readers get every event, in order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-multiplexer-live-reader-every-event)
- **WorkflowAgent resumed-tool telemetry carries the tool context** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-resumed-tool-telemetry-context)
- **WorkflowAgent `PrepareCall` sees the agent's generation settings** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-preparecall-agent-settings)
- **Resolved provider tools are provider-executed only when marked** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-resolve-provider-executed)
- **WorkflowAgent Stream leaves reasoning files out of the conversation** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-reasoning-files)
- **SerializeToolSet resolves DescriptionFunc** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-serialize-description-func)
- **Resolved dynamic tools carry no title, metadata or strict** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-resolve-dynamic-tools)
- **WorkflowAgent stream opens one telemetry root** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-single-telemetry-root)
- **WorkflowAgent hook fields left nil keep their value** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-prepare-hook-nil-fields)
- **Rebuilt workflow tools validate their input like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-resolved-tool-input-errors)
- **Workflow input validation ends a $ref loop that consumes nothing** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-ref-loop-no-error)
- **WorkflowAgent client tool results carry no provider metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-client-tool-result-metadata)
- **WorkflowAgent stream runs tool input callbacks after the model step** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-tool-input-callbacks)
- **WorkflowAgent tools see the conversation prompt** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-tool-messages-conversation-prompt)
- **WorkflowAgent empty provider results carry no provider metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-empty-provider-result-metadata)
- **Tool-approval requests carry the pre-schema input** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-input-schema-input-raw)
- **Approval revalidation runs for tools without Parameters** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-revalidation-without-parameters)
- **The legacy loop stops waiting for a deferred provider tool on its error result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-deferred-provider-error-result)
- **WorkflowAgent tool input callbacks get the conversation prompt** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-input-callbacks-conversation-prompt)
- **The legacy loop's invalid tool call errors carry no tool metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-invalid-tool-error-no-tool-metadata)
- **Approved calls of struct-schema tools are revalidated as they were parsed** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-struct-schema-revalidation)
- **Approval continuations take ToolMetadata, Dynamic and Title from the server tool, not from message history** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-continuation-server-tool-metadata)
- **An empty tool approval reason is kept and sent as `""` instead of the provider's default denial text, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#empty-approval-reason)
- **ExperimentalDecide checks the model's specification version** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#decide-model-version)
- **ToolLoopAgent checks the prompt after the call options and PrepareCall** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-prompt-after-prepare-call)
- **The agent loop lists invalid tool call errors first** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-invalid-tool-errors-first)
- **The agent loop keeps the user-approval reason** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-user-approval-reason)
- **The agent loop parses JSON output from the provider's structured output text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-structured-output-text)
- **WorkflowAgent approval resume error text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-approval-error-text)
- **WorkflowAgent returns step errors without the step prefix** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-agent-errors-unwrapped)
- **WorkflowAgent resumes approvals of tools whose approval is a function literal** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-resume-literal-approval)
- **LangSmithDeploymentTransport follows the TS LangGraph client** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#langsmith-transport-ts-client)
- **Struct-literal WorkflowAgent stream has no 20-step default** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-literal-stream-steps)
- **WorkflowAgent stream skips OnStepEnd for a paused step (not for automatic approvals or invalid calls)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-stream-paused-step-end)
- **WorkflowAgent OnAbort gets full step results** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-onabort-full-steps)
- **Approval requests of automatically denied tool calls are not signed** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#automatic-denial-unsigned)
- **Approval replays ignore in-place edits by validators** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-replay-in-place-edits)
- **WorkflowAgent PrepareStep overrides apply to one step** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-preparestep-one-step)
- **WorkflowAgent timeouts are validated before the first model call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-timeout-validation)
- **WorkflowAgent port details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-port1-details)
- **WorkflowAgent PrepareStep instructions and approval resumes follow streamText** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-preparestep-instructions)
- **WorkflowAgent approval-resume callbacks and finish reason: approval-resume tool callbacks without system messages, stream finish reason `other`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflowagent-approval-resume-callbacks-finish)
- **An aborted WorkflowAgent UI stream ends with finish-step and finish** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-abort-ui-finish)
- **A panicking approval or policy function denies the tool call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-function-panic-denies)
- **A tool does not run when the call's context ended while the approval function answered** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-answer-after-context-done)
- **A deprecated per-call tool callback is ignored when a stable one is set** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-deprecated-per-call-tool-callbacks)
- **Tool approval requests keep their tool call across a JSON round trip** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-approval-request-json-round-trip)
- **`ValidateSerializableToolInput` validates the JSON form of the input** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#workflow-serializable-input-json-form)
- **Messages, harness history and approval responses decode from JSON** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#message-json-decode)
- **An empty or whitespace approval secret is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#approval-secret-empty-or-blank)
- **An agent with ToolApprovalRequired and no ToolApprover denies the call (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#agent-tool-approval-required-needs-approver)
- **A nil, typed nil or empty per-call override keeps the agent value** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#per-call-override-unset-keeps-agent-value)

#### UI message streams

- **UI message streams fail on an out-of-sequence chunk** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-out-of-sequence)
- **An out-of-range KeepAliveMs is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#keep-alive-range)
- **UI message state follows TS for four chunk edge cases** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-message-state-edge-cases)
- **ToUIMessageStream OnEnd reports the finish chunk's reason** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-on-end-finish-reason)
- **One error chunk for a StreamText run that ends with an error part** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-single-error-chunk)
- **UI message streams end like the source stream; an empty finish reason is left out of `finish`** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-finish-and-abort-chunks)
- **UI file chunks carry the file's provider metadata** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-file-provider-metadata)
- **ToUIMessageStream maps start-led part sequences one to one** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-start-part-one-to-one)
- **UI custom, approval and single-part chunks follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-custom-chunk-metadata)
- **Approved tool calls send one approval pair in UI streams** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-auto-approval-no-duplicate)
- **A failing ConsumeSSEStream no longer breaks CreateUIMessageChunksResponse** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-consume-sse-error-body)
- **UI message streams keep empty text deltas with provider metadata** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-empty-text-delta-metadata)
- **UI start chunks carry the response message id as TS does** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-start-message-id)
- **UI message metadata keeps an object over a number or boolean** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-metadata-merge-scalar)
- **A caller header replaces the UI stream default header** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-stream-response-header-override)
- **ConsumeSSEStream no longer holds up the response** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-consume-sse-not-awaited)
- **Pipe helpers do not wait for ConsumeSSEStream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-pipe-consume-sse-not-awaited)
- **ValidateUIMessages rejects a data part without data** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-validate-data-part-requires-data)
- **ConsumeSSEStream keeps its copy after a client disconnect** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-consume-sse-outlives-disconnect)
- **A failed UI conversion ends the SSE stream without [DONE]** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-failed-stream-no-done)
- **A null inputSchemaInput or tool input is kept** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-null-input-kept)
- **ReadUIMessageStream frames events and decodes UTF-8 like the TS chat transport; an unterminated last event is dropped** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#read-ui-message-stream-sse)
- **UI tool parts decoded without input stay without it, an empty denial reason is kept, and ReadUIMessages writes no snapshot for unknown chunks** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-tool-part-absent-input)
- **`WorkflowChatTransport` skips only an exact `[DONE]` and parses every other SSE data line** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#workflow-transport-sse-data)
- **UI message stream SSE events keep the TS key order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-sse-key-order)
- **UI tool-input-start writes dynamic: false for a tool outside the tool set** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-tool-input-start-dynamic-false)
- **UI message metadata merges non-object values like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-metadata-merge-mergeobjects)
- **Agent UI stream helpers end a failed run without [DONE]** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#agent-ui-helpers-stream-errors)
- **Empty text deltas from transforms reach the UI stream** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-stream-empty-text-delta)
- **UI stream callback order and provider tool errors** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-stream-metadata-before-onerror)
- **WorkflowChatTransport reconnect error text for a malformed frame** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#workflow-chat-transport-parse-error-text)
- **UI MessageMetadata part types match TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-message-metadata-tool-error)
- **Invalid tool calls produce one UI error chunk and one OnError call** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-invalid-tool-call-once)
- **ValidateUIMessages part type, state and invalid-value errors match TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#validate-ui-messages-selector)
- **UI message stream: non-object frames and non-finite metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-message-stream-non-object-frames-non-finite)
- **StreamText provider metadata with `__proto__` keys** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#streamtext-provider-metadata-proto-keys)
- **External streams: empty deltas, tool metadata and OnError panics** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#external-streams-empty-deltas-tool-metadata)
- **UI streams carry the model's tool error text** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-tool-error-text)

#### Telemetry and events

- **An empty Telemetry.Integrations turns telemetry off for the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#empty-integrations)
- **Telemetry spans come from the ai and gen_ai tracers** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#tracer-names)
- **EnrichSpan and runtime context attributes follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#enrich-span-attributes)
- **Evaluate telemetry and event names are decide names** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#decide-telemetry-names)
- **A cancelled GenerateText reports OnError to telemetry** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#generate-cancel-telemetry)
- **Step-start events report the call's tools and the output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#step-start-call-tools)
- **Telemetry OnStepError fires for every failed step** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-step-error)
- **Telemetry step-end, end, tool-end, error and abort run after the callbacks** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-callback-order)
- **Telemetry step end runs every OnStepEnd before the deprecated OnStepFinish** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-step-finish-fanout)
- **Rerank telemetry `ai.ranking` uses TS keys** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-ranking-keys)
- **GenAI embeddings span operation name is `embeddings`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-embeddings-operation-name)
- **generateSpeech records an empty text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-speech-empty-text)
- **ai.prompt.toolChoice and ai.schema honor RecordInputs** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#otel-input-gated-toolchoice-schema)
- **An unset finish reason is not recorded on spans** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#otel-unset-finish-reason)
- **OpenTelemetry span names keep the space for an empty model ID** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#otel-empty-model-id-span-names)
- **OpenTelemetry ends open spans in TS order on abort or error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#otel-abort-error-span-end-order)
- **The legacy embed root span records InputTokens usage** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#embed-root-usage-tokens-input-tokens)
- **A provider-reported 0 embedding token count is recorded** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#embedding-usage-zero-reported)
- **FireOnStepError publishes an onStepError diagnostic message** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#diagnostic-on-step-error)
- **Tool input is validated with every input schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-3-prompts-tools-agents.mdx#tool-input-every-schema-validated)
- **Legacy doEmbed span `ai.usage.tokens` is an integer** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#legacy-embed-usage-tokens-int)
- **A cancelled UI ctx stops message processing** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#ui-cancel-stops-processing)
- **ExperimentalStreamTranslate reports the TS cancel reasons** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#stream-translate-cancel-reason)
- **Step spans record the auto tool choice** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-step-tool-choice-auto)
- **WorkflowAgent step spans omit the step prompt and tools** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#workflow-step-span-no-prompt)
- **Telemetry ai.prompt.tools and gen_ai.tool.definitions record the tools in the TS shapes and key order (inputSchema, not parameters)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-prompt-tools-shape)
- **The WorkflowAgent GenAI root span is `invoke_agent`, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#workflow-agent-operation-name)
- **Chat spans record server.address / server.port from the provider's request origin** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#otel-server-address)
- **Provider usage and runtime context attributes keep one value per name (later key wins)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#otel-usage-key-collision)
- **An empty InputExamples list is kept as [] in tool telemetry and serialized workflow tools** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#tool-definitions-empty-input-examples)
- **User OnStart runs before the telemetry root start** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-start-after-onstart)
- **WorkflowAgent root telemetry follows the TS durable report** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#workflow-root-telemetry-durable)
- **Recording flags filter what integrations and diagnostic subscribers see** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-recording-flags-filter)
- **Telemetry tool definitions redact provider credentials** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-tool-definition-redaction)
- **GenAI output messages keep an empty tool call ID and media type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#genai-output-empty-ids)
- **Telemetry copies redact provider tool credentials** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-credential-redaction)
- **Telemetry redacts credential header values** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-credential-header-values)
- **Telemetry: integral numbers are int attributes** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-int-attributes)
- **OnError without an error still marks the span as an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-onerror-nil-status)
- **Span exception.type is the TS error name** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#span-exception-type)
- **http.response.status_code only for the error itself or RetryError.LastError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#span-status-code-unwrap)
- **Legacy ai.prompt.messages is the V4 prompt** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#legacy-prompt-messages-v4)
- **Legacy root ai.prompt keeps a string prompt as the user message** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#legacy-root-prompt-string)
- **Legacy ai.response.object keeps the model key order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#legacy-response-object-order)
- **No ai.toolCall.durationMs on legacy tool spans** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#legacy-tool-span-duration)
- **No ai.settings attributes on legacy speech and transcription spans** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#legacy-audio-settings)
- **GetBaseAttributes skips credential headers in any case** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-base-attributes-credential-headers)
- **Telemetry tool-call inputs keep the model's key order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-tool-input-key-order)
- **Speech and transcription end events carry the model's provider metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#audio-end-event-provider-metadata)
- **gen_ai.output.messages keeps the order the model produced** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#gen-ai-messages-order)
- **Telemetry port details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-port1-details)
- **Telemetry: tool-error text, legacy files and WorkflowAgent end model: GenAI tool-error text, legacy response files data, root end event sources and WorkflowAgent final-step model** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-tool-error-text-legacy-files)
- **Step contexts in root end and abort telemetry events are restricted** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-step-contexts-restricted)

- **Telemetry attribute walks stop after 65,536 values** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-attribute-walk-limit)
- **Telemetry redaction reads every field of the Go values it walks** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#telemetry-redaction-go-values)

#### Errors

- **Errors are returned without Go prefixes** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#errors-unprefixed)
- **Error messages quote names as TS does** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#error-name-quoting)
- **An unknown decision model ID is a NoSuchModelError** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#decide-unknown-model)
- **Registry resolution errors follow the TS registry** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#registry-resolution-errors)
- **Non-JSON error bodies use the HTTP status text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#non-json-error-body)
- **Unparsable structured output has a JSONParseError cause** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#object-parse-json-parse-error)
- **Output validation failures have a TypeValidationError cause** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#output-type-validation-cause)
- **An empty provider error message is reported as is, not replaced by a fallback text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#empty-provider-error-message)
- **Response header maps keep the last Set-Cookie line, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#set-cookie-last-line)
- **Provider-package argument errors have no parameter prefix** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#invalid-argument-bare-message)
- **Error bodies with `__proto__` keys give the status text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#error-body-secure-parse)
- **Provider errors follow each provider's TS error schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#error-schema-message-data)
- **VideoGenerationError text is the provider message** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#video-generation-error-text)
- **Missing settings return LoadSettingError** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#load-setting-error-typed)
- **Error and warning texts quote values like TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#error-warning-texts-quote-values)
- **ProviderError.Data is the TS error schema output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#provider-error-data-schema)
- **Open Responses error message follows its schema** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#openresponses-error-schema)
- **Generated-image download errors are not wrapped** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#image-download-errors)
- **KlingAI and ByteDance AISDKError texts** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#video-aisdk-error-text)
- **Schema provider error headers are lower case** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#schema-error-response-headers)
- **DownloadError text prefers the cause** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#download-error-cause)
- **Aborted calls return the abort error, not a status-0 ProviderError** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#transport-errors-unchanged)
- **Stream provider error payloads without a string message are kept** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#stream-provider-error-normalization)
- **Transport timeouts are the retryable Cannot connect to API error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#transport-timeouts-retryable)
- **Retry-After headers are read like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#retry-after-js-parsing)
- **The non-retryable RetryError message keeps quotes as is** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#retry-non-retryable-message-quotes)
- **Provider responses are decoded with exact keys** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#provider-response-keys-case-exact)
- **A cancel during a retry backoff returns the context error** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#retry-abort-during-backoff)
- **JSON payloads with `__proto__` keys fail like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#json-proto-payloads-fail)
- **One JSONParseError with the SyntaxError cause text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#json-parse-error-single)
- **Successful 204 / 205 responses fail as in TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#null-body-204-205)
- **ProviderError.IsRetryable is false for an error without a status code** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#provider-error-status-zero-not-retryable)
- **IsRateLimitError reports HTTP 429 provider errors** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#is-rate-limit-error-status-429)
- **More HTTP failures are typed ProviderErrors** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-4-ui-telemetry-errors.mdx#more-http-failures-typed-providererrors)

#### Providers

- **Provider IDs follow TS config.provider** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#provider-ids)
- **A typed nil schema is no schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#typed-nil-schema-no-schema)
- **Responses and stream chunks are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#response-validation)
- **Invalid provider options fail the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#provider-options-validation)
- **Anthropic, Bedrock and Google content is in response order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#result-content-order)
- **Empty stop sequences are sent** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#empty-stop-sequences)
- **Provider tools reach the AI Gateway as provider tools** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#gateway-provider-tools)
- **AI Gateway tools have no title** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#gateway-tool-title)
- **Gateway tool outputs without a value** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#gateway-tool-output-null)
- **Anthropic provider tools are matched by id** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-provider-tool-id)
- **Anthropic bash tools run through the sandbox session** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-bash-sandbox-session)
- **Anthropic provider tools on Bedrock** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-anthropic-provider-tools)
- **OpenAI Responses promptCacheOptions is validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-prompt-cache-options)
- **OpenAI chat streams fail the call on an error before output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-chat-stream-error)
- **OpenAI provider tools are dropped by the Chat Completions model** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-chat-drops-provider-tools)
- **OpenAI tool_search calls are named after the tool** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-tool-search-tool-name)
- **OpenAI shell calls in a hosted container are provider-executed** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-shell-container-provider-executed)
- **OpenAI provider tool config is validated before the request** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-tool-args-validation)
- **openaitool.ToolSearch keeps the search schema in its options** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-tool-search-parameters)
- **Expanded OpenAI parallel tool calls keep the model's key order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-parallel-call-input-order)
- **OpenAI Responses function and shell tool wire details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-responses-function-shell-tool-wire)
- **OpenAI Responses stream reads to the end of the stream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-responses-stream-reads-end-stream)
- **xAI provider tool config is validated before the request** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-tool-args-validation)
- **xAI Responses function tools without a description omit the key** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-function-tool-description)
- **Wrapper providers read only their own API key** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#wrapper-api-keys)
- **Failed generated-media downloads return ProviderError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#media-download-errors)
- **KlingAI VideoModel() accepts any model ID** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#klingai-video-model)
- **Perplexity embedding provider options are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-embedding-options)
- **Anthropic reasoning parts with an empty signature are replayed** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-empty-reasoning-signature)
- **Bedrock budgetTokens warning for non-Anthropic models** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-budget-tokens-warning)
- **OpenAI Responses replays encrypted reasoning from provider options** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-reasoning-encrypted-content-provider-options)
- **Responses streams skip [DONE]; created_at 0 is a timestamp** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#responses-stream-done-created-at)
- **Chat, completion and OpenAI-compatible streams read past [DONE]** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#sse-read-past-done)
- **created: 0 is the epoch, and first-chunk response metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#chat-created-zero-epoch)
- **Anthropic reasoning provider options are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-reasoning-options-validated)
- **Empty serviceTier and echo fields are reported** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#empty-service-tier-reported)
- **The first xAI provider tool with an id names its output** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-provider-tool-name-first)
- **Azure DeepSeek models send strict tools** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#azure-deepseek-strict-tools)
- **Alibaba resolves a top-level or wildcard image media type** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#alibaba-image-media-type-sniffed)
- **Non-stream responses accept fractional numbers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#json-response-fractional-numbers)
- **An empty finish_reason is a finish reason in deepseek, alibaba and moonshot streams** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#stream-empty-finish-reason)
- **Google provider metadata keeps only the keys TS declares** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-metadata-declared-keys)
- **OpenAI chat and completion streams report the response headers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-stream-response-headers)
- **xAI batch results always carry response metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-batch-response-metadata-always)
- **DeepSeek fails on an unknown tool choice type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#deepseek-unknown-tool-choice)
- **Alibaba sends a text prompt as a user message** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#alibaba-text-prompt-messages)
- **Cohere generate content lists text parts in wire order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cohere-generate-text-parts-in-order)
- **Cohere stream chunks are parsed like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cohere-stream-chunk-parsing)
- **Cohere sends empty stop sequences** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cohere-empty-stop-sequences)
- **openresponses custom tool inputs keep HTML characters literal** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openresponses-custom-tool-input-literal)
- **Perplexity stream ids format numbers like JavaScript** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-stream-ids-js-numbers)
- **Google decodes unpadded and URL-safe base64 payloads** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-base64-forgiving-decode)
- **gmicloud, ollama and alibaba report unknown usage for a response without usage** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-missing-usage-null)
- **OpenAI-compatible generate results keep the TS reasoning and content order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-generate-content-order)
- **A Cohere file part is an image only for the image top-level media type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cohere-image-top-level-media-type)
- **Mistral: an empty choices array is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#mistral-empty-choices-error)
- **Amazon Bedrock: embedding token counts follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-embedding-token-count)
- **Google Vertex: one embedding response per call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#vertex-embedding-one-response)
- **Google Live transcription and translation streams** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-live-close-and-silence)
- **Base64 string file payloads are forwarded as given** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#file-data-string-forwarded)
- **Speech request.body keeps the TS key order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#speech-request-body-key-order)
- **Alibaba, Moonshot and OpenAI completion: an empty choices array is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#chat-empty-choices-typeerror)
- **A streamed tool call without a function name ends the stream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#chat-stream-missing-tool-name-no-finish)
- **OpenAI computer tool input follows TS mapComputerAction** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-computer-input-order)
- **OpenAI-compatible completion results drop an empty text part** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-completion-empty-text)
- **OpenAI-compatible streams keep tool call thought signatures** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-stream-tool-thought-signature)
- **Cerebras reports the request body it sends** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cerebras-request-body-extras)
- **A base64 string file payload is sniffed from its prefix only; a bad prefix is a base64 error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#file-data-string-prefix-sniff)
- **Anthropic: an undetected application file part fails with the TS error** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-application-subtype-error)
- **Anthropic: an empty SSE data event is a stream error part** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-stream-empty-data-error)
- **Google Interactions keeps an empty signature** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-interactions-empty-signature)
- **OpenAI Responses: an empty computer_call actions list stays empty** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#responses-computer-empty-actions)
- **OpenAI and xAI file uploads follow the TS form and metadata** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-files-upload-parity)
- **OpenAI skills report an empty default_version** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#skill-empty-default-version)
- **Ollama reports the deprecated openai-compatible key warning** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#ollama-compat-key-warning)
- **OpenAI-compatible completion streams follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-completion-stream-parity)
- **Z.ai requestId and userId lengths count UTF-16 units** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#zai-id-length-utf16)
- **Mistral conversation usage defaults to zero** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#mistral-conversation-usage-defaults)
- **Hugging Face detects image types with the TS signatures** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#huggingface-image-signature-sniff)
- **Perplexity: a typed decision state is sent as the native value** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-decision-typed-state)
- **Perplexity streams emit no source for finance results** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-stream-finance-no-source)
- **Perplexity: a decision file by URL, reference or text fails with the TS error** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-decision-legacy-file-kind)
- **An unknown tool choice type fails with UnsupportedFunctionalityError like TS instead of being sent as auto** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#unknown-tool-choice-type)
- **Text file parts are decoded like TS TextDecoder (BOM dropped, one U+FFFD per invalid sequence)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#text-file-part-textdecoder)
- **Bedrock reports the TS errors for s3 file parts without a media subtype and for text files in tool results** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-url-media-type-errors)
- **Bedrock converts a text file part to a document whatever its media type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-text-file-document)
- **Google Live transcription takes an empty languageCode like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-live-empty-language-code)
- **Google Live speech translation falls back to the top-level inputTranscription text like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-live-translation-source-fallback)
- **Azure MAI image errors read the message with the TS error schema** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#azure-mai-image-error-message)
- **Moonshot MFJS schema normalization keeps the TS key order and sends an empty tuple as prefixItems []** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#moonshot-mfjs-key-order)
- **Perplexity sends an empty providerOptions thoughtSignature as thought_signature ""** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-empty-thought-signature)
- **Provider SSE data, JSON Lines rows, WebSocket frames, JSON and error bodies are decoded like TS TextDecoder (BOM dropped, one U+FFFD per invalid sequence)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#sse-invalid-utf8)
- **Anthropic: a replayed provider tool error result sends any present errorCode, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-tool-result-error-code)
- **Google/Vertex: a present empty thoughtSignature is sent and suppresses the Gemini 3 sentinel** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-empty-thought-signature)
- **Google/Vertex: URL and reference file parts with only a top-level media type fail like TS (must specify subtype)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-reference-file-media-type)
- **Google: an empty continuationToken provider option is sent** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-empty-continuation-token)
- **Google/Vertex Live: an empty server error message is kept, as TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-live-empty-error-message)
- **Google Interactions: replayed steps and options keep empty values as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-interactions-step-fields)
- **Google Interactions: synthesized agent stream tool calls carry the part's metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-interactions-agent-stream-metadata)
- **OpenAI/xAI realtime client-secret URLs encode the model id like encodeURIComponent** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#realtime-url-model-encoding)
- **Files reference ids and media types use JavaScript trim (OpenAI, xAI, DeepSeek)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#files-id-js-trim)
- **xAI video: empty status values, edit/extend video {} and the request_id error text follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-video-empty-values)
- **xAI image: an empty b64_json is data and an empty revised prompt is omitted, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-image-empty-values)
- **Azure MAI image size and aspect ratio use JavaScript Number parsing** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#azure-mai-image-size-number)
- **QuiverAI sends reasoning none as low and max as xhigh, as TS (rounded to a supported effort)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#quiverai-reasoning-rounding)
- **Top-level Reasoning rounds to the closest supported level on Anthropic, Groq, Mistral, Perplexity, Gemini and Bedrock, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#reasoning-closest-supported-level)
- **SSEParser decodes every field and applies the eventsource-parser id and retry rules** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#sse-field-decoding)
- **A replayed tool input that is a JSON string holding JSON is sent as that JSON, and non-JSON argument text as a JSON string, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#string-tool-input-json)
- **OpenAI Responses and DeepSeek replay non-JSON tool arguments as a JSON string** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#tool-call-arguments-text)
- **AI Gateway returns the caller's ctx cancellation or deadline unchanged, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#gateway-caller-cancellation)
- **Anthropic structured output uses native output_format only for schemas it can represent, and Claude 5 / 5.5 on Bedrock and Vertex get native output** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-native-structured-output-schema)
- **Anthropic returns the model's text when the JSON response tool is not called, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-json-tool-text-fallback)
- **The Anthropic schema sanitizer keeps definitions and $defs next to a $ref** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#anthropic-sanitizer-ref-definitions)
- **Bedrock Anthropic models receive disabled thinking for reasoning none, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-anthropic-disabled-thinking)
- **Bedrock named tool choice keeps every function tool and turns parallel tool use off, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-named-tool-choice)
- **Bedrock gives duplicate document names unique suffixes, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#bedrock-unique-document-names)
- **Gemini in-stream errors with only an RPC status get the mapped status code and retryability** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-stream-error-status-code)
- **Google Interactions sends no tools for tool choice none, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-interactions-tool-choice-none)
- **Gemini closes a streamed string argument on its final chunk, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#gemini-stream-function-args-close)
- **OpenAI sends reasoningEffort unchanged and rounds a top-level Reasoning to the model's supported efforts, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-reasoning-rounding)
- **OpenAI transcription defaults the response format per model and streams gpt-transcribe and gpt-live-transcribe, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-transcription-defaults)
- **OpenAI reports an unfinished web search as a tool error, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-unfinished-web-search)
- **OpenAI Decisions send JSON state as input_json and support promptCacheKey, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-decisions-input-json)
- **OpenAI strips a type-less propertyNames schema with a warning instead of failing the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-property-names-typeless)
- **xAI Responses emits each citation once, reports length for an incomplete response, and sends none as low on Grok 4.5+** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#xai-responses-citations-finish)
- **DeepSeek and Moonshot round a top-level Reasoning to their supported efforts, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#deepseek-moonshot-reasoning-rounding)
- **Azure Speech keeps a protocol-error 502 as a retryable 502, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#azure-speech-502-retryable)
- **Fireworks sends the reasoning effort as given, adjusting only the levels a model family rejects, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#fireworks-reasoning-effort)
- **OpenAI-compatible providers send reasoningEffort null as null and pass a raw reasoning_effort through, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-reasoning-effort-null)
- **Cerebras reports the deprecated-key warning once and sends a null reasoning effort as null** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cerebras-deprecated-key-warning-once)
- **Cohere decodes base64 document data before sending it, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#cohere-base64-document-data)
- **Perplexity provider metadata reports searchQueries, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#perplexity-search-queries)
- **ElevenLabs sends wav as wav_44100, routes eleven_v4 through Text to Dialogue and encodes the voice path, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#elevenlabs-wav-and-v4-dialogue)
- **ElevenLabs errors carry the message of the detail body, as TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#elevenlabs-error-detail-messages)
- **HeyGen accepts any positive integer duration and ultraquality prompt enhancement, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#heygen-duration-positive-integer)
- **Topaz input-video uploads reject redirects** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#topaz-upload-redirect)
- **Go-typed provider option values (`[]string`, `[]map[string]interface{}`, `map[string]bool`) read like their JSON form (Azure, Moonshot, Google, OpenAI, Black Forest Labs, Hume)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-options-go-typed-lists)
- **Prodia multipart responses are parsed with the TS rules (no Content-Type sniffing)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#prodia-multipart-responses-parsed)
- **Google and Vertex send `responseJsonSchema` in the TS sanitizer's key order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#google-response-schema-key-order)
- **OpenAI and Azure Responses send a legacy tool call's `RawArguments` when `Arguments` is nil (not `{}`)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-responses-raw-arguments)
- **DeepSeek file uploads parse the provider options first and report `invalid deepseek provider options`** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#deepseek-files-options)
- **OpenAI-compatible replayed tool calls follow TS `??` for `thoughtSignature` (an empty provider value wins)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#compat-thought-signature-nullish)
- **Response headers and header regexes follow TS fetch `headers.get` and JS `\s` (joined repeated lines, Latin-1 bytes)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#fetch-header-text)
- **Providers follow JavaScript trim, regexp and URL-escaping rules on edge inputs (Unicode spaces, BOM, `~*!'()` in query values)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-trims-regexps-url-escaping-javascript)
- **Base URLs lose one trailing slash (TS `withoutTrailingSlash`), not all** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#base-url-one-trailing-slash)
- **OpenAI realtime WebSocket bearer tokens are parsed with the TS regexp (JS `\s`, `.`)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-realtime-bearer-whitespace)
- **OpenAI-compatible provider options names are trimmed with JS trim everywhere** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-compatible-provider-options-name-trim)
- **Batch result rows follow TS `parseJsonLines` (JS-blank rows skipped, others parsed untrimmed)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#jsonl-blank-rows)
- **The xAI streaming STT URL query follows the TS order and URLSearchParams escaping** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#xai-stt-query-order)
- **A WebSocket text frame with invalid UTF-8 fails the connection with close 1007, as Node** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#websocket-invalid-utf8-text-frame)
- **Lowercasing and uppercasing of data follow JavaScript `toLowerCase` / `toUpperCase`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#js-case-conversion)
- **`Seed: 0` is now sent to image and video models** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#seed-zero-sent)
- **Google/Vertex streams keep text and tool calls in part order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-stream-part-order)
- **Mistral Large 4 maps reasoning to low/medium/high** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#mistral-large-4-reasoning)
- **Open Responses streams report the server's response id, model and timestamp from response.created** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-stream-response-metadata)
- **A raw verbosity provider option is sent to OpenAI-compatible hosts when textVerbosity is unset** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-compatible-raw-verbosity)
- **Open Responses errors keep numeric codes and empty codes / reasons like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-error-fields)
- **Open Responses events and responses with unexpected field types decode like TS instead of failing** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-lenient-decode)
- **Open Responses sends an empty tool schema** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-empty-tool-schema)
- **AI Gateway stream parts and generate bodies with unexpected field types decode like TS instead of failing** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-lenient-decode)
- **Stream error codes: Moonshot and xAI keep an empty code, Open Responses reports none when absent** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#stream-error-empty-code)
- **Open Responses custom tools send an empty description** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-custom-tool-empty-description)
- **OpenAI-compatible providers send raw stream / stream_options provider options in generate, like TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-compatible-raw-stream-options)
- **You.com 402 errors interpolate any truthy message / upgrade_url / reset_at value** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#youcom-402-message)
- **AI Gateway missing-credential errors are the GatewayAuthenticationError itself, and connection failures read like TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-transport-errors)
- **Provider credential, signing and key-function errors are returned unchanged and not retried** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-credential-errors-unchanged)
- **Decision models read typed Go criteria from direct DoDecide callers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#decision-questions-json)
- **Google Interactions function_call without an id keeps the empty ID** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-empty-call-id)
- **Gemini usage after a continuation takes the later serviceTier and trafficType** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-usage-merge-null)
- **Google videoMetadata fps errors report inclusive false** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-video-metadata-inclusive)
- **OpenAI compaction parts carry only providerMetadata.openai** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-compaction-metadata-keys)
- **OpenAI transcription sends an empty language or prompt option** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-transcription-empty-options)
- **OpenAI computer calls keep an empty safety-check code or message** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-computer-safety-check-empty)
- **Open Responses stream tool calls match item ids by JSON type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-item-id-map-keys)
- **Alibaba preserve_thinking spellings warn deprecated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#alibaba-preserve-thinking-deprecated)
- **Open Responses replay sends an empty item id** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-replay-empty-item-id)
- **Open Responses provider metadata itemId keeps the item's id value** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-metadata-item-id)
- **Live WebSocket close errors carry the close code and reason** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#live-websocket-close-code)
- **Provider responses keep a present empty string** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-response-empty-strings)
- **OpenAI-style chat streams send text-start and text-end parts** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#chat-stream-text-blocks)
- **Provider streams report response headers beside the stream** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#stream-response-headers-capability)
- **Cerebras queueThreshold is a validated header** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cerebras-queue-threshold)
- **Anthropic computer toolset member calls are checked** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-toolset-member-guard)
- **Vertex Anthropic, Bedrock Anthropic, Mantle and Anthropic AWS send credentials only to their endpoint** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-credential-redirects)
- **Bedrock Mantle never reads OPENAI_API_KEY** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#mantle-no-openai-key)
- **Claude on Vertex reads the legacy vertex options key** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-vertex-legacy-key)
- **Anthropic serviceTier follows the provider's allowed values** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-service-tier)
- **Anthropic MCP connectors are disabled when a tool choice falls back** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-mcp-restricted-choice)
- **Anthropic ProviderError.Data holds the parsed error object** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-error-data)
- **Anthropic file upload metadata keys are present only when sent** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-files-v4)
- **Anthropic sends the structured-outputs beta for tools only with strict tool support** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-strict-tools-beta)
- **Anthropic batch results report toolset member calls as plain tool calls** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-batch-toolset-calls)
- **Vertex MaaS, OAuth, express and AI Gateway credentials stay on their origin** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#vertex-maas-credentials-same-origin)
- **Cohere accepts untitled and tool citations; usage without tokens is unset** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cohere-partial-citations)
- **Cohere streams emit source parts for citations** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cohere-stream-sources)
- **Cohere response ID is the v2 id** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cohere-response-id)
- **Cohere streamed null tool arguments become {}** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cohere-null-tool-args)
- **Mistral sends a named tool choice natively** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#mistral-native-tool-choice)
- **Perplexity ToolChoiceNone sends no tools** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#perplexity-tool-choice-none)
- **Google ToolChoiceNone drops provider-defined tools** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-tool-choice-none-provider-tools)
- **The Replicate language model warns about tools and a tool choice** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#replicate-tools-warning)
- **A Google Interactions agent call warns that its tool choice is dropped** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-agent-tool-choice-warning)
- **Gemini TTS sends the speech language** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-tts-language)
- **Google Interactions sends labels** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-labels)
- **Gemini streamed partial arguments with array gaps are skipped** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-stream-array-gaps)
- **Vertex Gemini transcription honors shared word timestamps** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#vertex-gemini-transcription-words)
- **Chat Completions refusals are returned as text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-chat-refusals)
- **Streamed chat logprobs hold every chunk** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-chat-logprobs-all-chunks)
- **Responses refusals are returned as text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-responses-refusals)
- **OpenAI-compatible inline text files are sent as text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#compat-inline-text-files)
- **OpenAI chat sends message names from provider options** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-chat-message-names)
- **Azure merges azure and openai options** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#azure-option-namespaces)
- **OpenAI image edits send moderation in a fixed field order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-image-edit-moderation)
- **OpenAI MCP tool validation names tunnelId** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-mcp-tunnel-refine)
- **OpenAI transcription sends timestamp granularities only for verbose_json** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-transcription-granularities)
- **xAI video output upload URLs are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#xai-video-upload-url)
- **Black Forest Labs webhook image calls poll get_result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bfl-webhook-get-result)
- **Baseten DeepSeek V4 Pro JSON output uses an instruction** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#baseten-deepseek-json)
- **Baseten chat uses ModelURL only for /sync/v1** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#baseten-chat-modelurl)
- **Gladia polls for up to 10 minutes** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gladia-poll-timeout)
- **Gladia uses the v2 options** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gladia-v2-options)
- **Gladia sends the model ID** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gladia-model-id)
- **Gladia provider metadata carries the whole result** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gladia-provider-metadata-addons)
- **Deepgram speech rejects callback** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-speech-callback)
- **Deepgram batch transcription warns about the streaming option** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-batch-streaming-warning)
- **Cartesia speech sends locale, normalization and generation options** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cartesia-speech-options)
- **Cartesia streaming transcription sends keyterms and turn thresholds** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cartesia-ink2-keyterms)
- **Replicate cancels abandoned predictions** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#replicate-cancel)
- **AssemblyAI flat error bodies give their message** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#assemblyai-flat-error)
- **Azure Entra tokens are not sent on cross-origin redirects** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#azure-entra-token-redirects)
- **Authorization is dropped on a redirect to another origin** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#redirect-authorization-cross-origin)
- **Anthropic schema constraint descriptions keep the schema's key order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-constraint-key-order)
- **GenerateResult.RawResponse is the raw response JSON (Gemini, Anthropic)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#raw-response-body)
- **Groq API errors keep response headers, body and data** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#groq-error-response-details)
- **HeyGen status polling validates redirects and keeps the API key on its origin** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#heygen-status-redirects)
- **HeyGen error data and response headers follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#heygen-error-data-headers)
- **Perplexity tools without a description send no description key** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#perplexity-tool-description)
- **Typed provider option structs are read** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#typed-provider-options-structs)
- **Replayed Google code execution parts are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-code-execution-replay)
- **Groq usage no longer fills text / image input details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#groq-usage-input-details)
- **HeyGen, Gateway decision and Vertex embedding option errors use the TS text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#heygen-gateway-decision-vertex-embedding-option)
- **xAI API errors keep the response and use the TS message** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#xai-api-errors)
- **More provider API errors keep response headers, body and data** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-error-response-metadata)
- **Responses embedded-error and no-output errors carry the response** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#responses-embedded-error-metadata)
- **OpenAI-family error messages follow the error schema** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-error-message-schema)
- **Together rerank, xAI transcription words and video headers follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#together-rerank-xai-transcription-words-video)
- **KlingAI and ByteDance errors unwrap to a ProviderError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#klingai-bytedance-error-response)
- **Gladia poll errors carry data** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gladia-poll-error-data)
- **MiniMax video API errors unwrap to a ProviderError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#minimax-video-api-error-unwrap)
- **Prodia, DeepInfra, Cerebras, QuiverAI and web fetch details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#prodia-deepinfra-cerebras-quiverai-web-fetch)
- **Google Vertex Anthropic: call headers win over provider headers** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#vertex-anthropic-header-precedence)
- **Anthropic option checks and forced-tool fallback follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-option-checks-forced-tool-fallback)
- **Bedrock option fallback, error data and guard content follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bedrock-option-fallback-error-data-guard-content)
- **ElevenLabs conflict text, keyterm length and realtime errors follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#elevenlabs-conflict-text-keyterm-length-realtime)
- **Anthropic and Bedrock error texts quote values like TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-template-quotes)
- **Anthropic results have one text part per text block** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-text-block-parts)
- **A null Anthropic tool input stays null** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-null-tool-input)
- **Anthropic and Anthropic AWS error texts and types** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-aws-error-texts-types)
- **Anthropic prompt details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-prompt-details)
- **Gemini streamed tool arguments: dotted array indexes** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-dotted-array-indexes)
- **Gateway takoSearch: variable cost options and output schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-tako-search-variable-cost)
- **Mistral: generated reasoning ids and normalized conversation errors** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#mistral-generated-reasoning-ids-normalized)
- **Provider request text follows TS JSON.stringify and defaults** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-request-text-json-stringify-defaults)
- **Numeric options and usage counts follow z.number()** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#numeric-options-usage-counts-z-number)
- **Gateway option and response parsing** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-option-response-parsing)
- **Google and Vertex transcription and live streams** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-vertex-transcription-live-streams)
- **OpenAI parallel tool call metadata keeps the input once** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-parallel-wrapper-input)
- **xAI video options error text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#xai-video-option-error)
- **OpenAI and Azure media details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-azure-media-details)
- **Multipart uploads use the TS FormData part format** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#multipart-formdata-parts)
- **QuiverAI reasoning history without QuiverAI metadata has no item id** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#quiverai-reasoning-replay-item-id)
- **QuiverAI, MiniMax, Voyage, DeepInfra and Topaz request details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#quiverai-minimax-voyage-deepinfra-topaz-request)
- **Cartesia, Replicate, fal and Baseten details follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cartesia-replicate-fal-baseten-details)
- **An unfollowed 3xx response is an HTTP error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#http-3xx-status-error)
- **MiniMax video errors follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#minimax-video-errors)
- **Cerebras and DeepInfra unsupported model types return NoSuchModelError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cerebras-deepinfra-model-types)
- **Bedrock connection failures are the retryable Cannot connect to API ProviderError** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bedrock-transport-errors)
- **Anthropic DoStartBatch drops a configured anthropic-beta header** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-batch-config-beta)
- **ElevenLabs streaming-only warning names experimental_streamSpeech** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#elevenlabs-streaming-warning-text)
- **AWS credential errors use the TS texts** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#aws-sigv4-credentials-text)
- **Go-typed provider option literals are honored** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#typed-provider-option-literals)
- **OpenAI-compatible embedding batches are not split by bytes** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#compat-embedding-byte-budget)
- **Moonshot and DeepSeek content order is reasoning, tool calls, text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#moonshot-deepseek-content-order)
- **Prompt.Text is one user message for Responses-style models** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#responses-prompt-text)
- **Fireworks async image errors are ProviderErrors with the status text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#fireworks-async-image-errors)
- **Open Responses provider key wins over the openai alias** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-provider-key)
- **OpenAI, Azure, xAI, Moonshot, DeepSeek and Open Responses details follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-azure-xai-moonshot-deepseek-details)
- **ByteDance HTTP error text is the TS message** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bytedance-error-text)
- **Baseten media models return NoSuchModelError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#baseten-media-no-such-model)
- **BFL, AssemblyAI, fal and Gladia errors follow TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bfl-assemblyai-fal-gladia-errors)
- **ByteDance usage metadata and status poll key** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bytedance-metadata-poll)
- **Media providers join repeated response headers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#media-response-headers-joined)
- **BFL video polls send the X-Key credential** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bfl-video-poll-auth)
- **Google decision models use the native Gemini Decisions API** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-decision-native)
- **Google Interactions usage has no per-modality input details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-usage-details)
- **Google Interactions background streams report GET failures in the stream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-background-get)
- **Missing API key returns LoadAPIKeyError unwrapped** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#load-api-key-error-unwrapped)
- **Google and Vertex transport failures read Cannot connect to API** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-vertex-connect-errors)
- **Gateway batch status omits inconsistent request counts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-batch-request-counts)
- **Gateway invalid success bodies give the TS error text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-success-schema-errors)
- **Gemini sends args: null for a JSON null tool input** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-null-tool-args)
- **Vertex xAI provider headers win and compatible options are validated** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#vertex-xai-headers-validation)
- **Gemini streams File Search and RAG document sources** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-stream-document-sources)
- **Media download errors keep the server reason phrase** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#download-status-reason-phrase)
- **Provider option number keys, integers and URLs follow JS and zod** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#option-schema-js-coercion)
- **Rev.ai job errors, headers and config order follow TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#rev-ai-job-errors-headers-config-order)
- **Bedrock reads AWS_BEARER_TOKEN_BEDROCK when the provider is created** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#aws-api-key-env-at-creation)
- **Provider timestamps are parsed like JS Date** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#js-date-timestamps)
- **BFL and Perplexity URL values follow zod z.url()** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#zod-url-values)
- **Gateway forwards provider options as given** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-provider-options-as-given)
- **Vertex errors follow the Vertex error schema** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#vertex-error-schema)
- **Gateway decision answers and warnings keep only their own fields** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-response-schema-keys)
- **Google and Vertex error texts for malformed responses follow TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-vertex-error-texts-malformed-responses)
- **Google Interactions sends empty string options** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-empty-options)
- **Realtime and live WebSocket URLs follow the WHATWG URL parser** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#websocket-urls-whatwg)
- **Open Responses maps the finish reason like TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-finish-reason-ts)
- **OpenAI, xAI and Open Responses keep present empty strings** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provb-empty-string-values)
- **OpenAI, xAI and DeepSeek validate more responses and options** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-xai-deepseek-validate-more-responses)
- **Google Interactions built-in tool calls carry no provider metadata** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#interactions-builtin-tool-call-metadata)
- **Google Interactions options follow the TS option schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-option-schema)
- **Streams that fail to open their WebSocket report the TS socket error** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#websocket-open-failure-ts-text)
- **The Gateway speech stream fails on audio it cannot decode** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-speech-undecodable-audio)
- **Anthropic Skills uploads reject stream file data** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-skills-stream-upload)
- **stream-start comes before a failed setup message** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#stream-start-before-setup-failure)
- **OpenAI and xAI: empty reasoning effort, fractional options and incomplete details** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-xai-empty-reasoning-effort-fractional)
- **Media providers: Deepgram, AssemblyAI, Cartesia and non-finite error codes** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#media-providers-deepgram-assemblyai-cartesia)
- **Raw-fetch requests carry no runtime user-agent tag** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#raw-fetch-no-runtime-user-agent)
- **Anthropic and Bedrock: fallback metadata, direct caller and rerank infinities** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-bedrock-fallback-metadata-direct)
- **OpenAI-family providers: Usage.Raw fractions, null realtime messages and edge values** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-family-providers-usage-raw-fractions-null)
- **Media providers: large usage counts, fal images and fractions** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#media-providers-large-usage-counts-fal-images)
- **Google, Gateway, Mistral, Groq and Cohere: error keys, tool responses and realtime nulls** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-gateway-mistral-groq-cohere-error-keys)
- **Provider API requests on a raw client carry the runtime user-agent tag** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#runtime-user-agent-api-calls)
- **A header name that differs only in case replaces the SDK header** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#header-name-case-override)
- **Provider errors fall back to the server reason phrase** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#failed-response-reason-phrase)
- **Realtime and streaming client frames keep the TS key order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#client-frame-key-order)
- **Anthropic, Bedrock and ElevenLabs: event headers, tool search results and URL numbers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-bedrock-elevenlabs-event-headers-tool)
- **OpenAI-family providers: error frames, loose frames and number clamps** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-family-providers-error-frames-loose)
- **Media providers: validators, fal URLs, Tencent host and upload Content-Type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#media-providers-validators-fal-urls-tencent-host)
- **Google and Groq: `__proto__` values and error frames** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-groq-proto-values-error-frames)
- **Status polls and downloads carry the TS user agent** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#poll-download-user-agent)
- **Per-call headers win over provider headers of any spelling on more request paths** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#per-call-headers-win-over-provider-headers)
- **Bedrock Anthropic streams report the SSE content type** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bedrock-anthropic-stream-content-type)
- **Video status operations decode with exact key names** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#video-status-operation-exact-keys)
- **Invalid base64 data fails with the atob error text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#base64-atob-error-text)
- **Anthropic, Bedrock and ElevenLabs: non-string effort, stream numbers and realtime text** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-bedrock-elevenlabs-non-string-effort)
- **OpenAI-family providers: numeric error codes, realtime key order and web search sources** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-family-providers-numeric-error-codes)
- **Media providers: non-finite error codes, empty URLs and inherited-key headers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#media-providers-non-finite-codes-empty-urls)
- **Google, Gateway, Groq and Mistral: realtime raw types, reason phrases and null usage** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-gateway-groq-mistral-realtime-raw-types)
- **Gateway access policy denials have their own error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-access-policy-denied)
- **Gateway GetRealtimeToken routes Live model IDs to the Live API** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-realtime-live-token)
- **Gateway model listings keep extraction models** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-extraction-model-type)
- **Google Interactions sends tool results as top-level function results** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-function-result)
- **Google batches reject a response schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-batch-response-schema)
- **OpenAI reasoning and service-tier support follow the TS model table** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-capability-matrix)
- **AssemblyAI has no default model; ModelBest and ModelUniversal3Pro are removed** (compile error). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#assemblyai-stt-3-7)
- **AssemblyAI SpeechModel returns a model** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#assemblyai-speech-model)
- **Provider port details** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#providers-port1-details)
- **Anthropic and Google provider options reject an explicit null for every key (TS `.optional()`); nested nil options, nil `responseModalities` elements and non-object Google option values are rejected too; Anthropic call options are checked through their JSON form: typed Go lists are accepted and context edit objects need `type` and `value`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#null-provider-options-rejected)
- **Google nested provider options forward only the keys the TS schema declares** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-nested-option-keys)
- **Gateway metadata and report calls report 401 as "No authentication provided" like TypeScript** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-metadata-auth-error)
- **A single server-sent event over 64 MiB now fails the stream with `*streaming.SSEParseError` (Responses streams and Gateway video: 512 MiB)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#sse-max-event-size)
- **Chat Completions function tools on GPT-6 models without a `none` effort fail with UnsupportedFunctionalityError; use the Responses API** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-chat-function-tools-gpt6)
- **OpenAI catalog values follow the TS live API audit; whisper-1 and gpt-4o(-mini)-transcribe stream** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-catalog-values-live-api-audit)
- **Serialized model configs drop byte values and keep nested nulls** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#serializable-config-bytes)
- **Serialized model configs also drop credential-like headers, options, URL credentials and credential-shaped values** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#serializable-config-credentials)
- **Ollama chat provider options are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#ollama-provider-options-validated)
- **Black Forest Labs typed video options take effect** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bfl-typed-video-options)
- **Fish Audio and KlingAI typed option structs are validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#typed-option-structs-validated)
- **Serialized configs keep nested settings; credential-named fields, headers, query parameters and map keys, known secret shapes and URL user info or credential queries are dropped at every depth (not a free-text secret scanner); a flagged list element or nested string member drops only itself; nil containers are absent** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#serializable-config-nested)
- **Typed nil provider option values are absent** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#typed-nil-provider-options-absent)
- **Provider option keys match exactly** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-option-keys-exact)
- **Typed option structs are read and validated like their map form** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#typed-option-structs-read)
- **anthropic.ToolOptions uses the TS option keys in JSON** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-tool-options-json-keys)
- **Alibaba video and Azure speech option structs use the TS option keys in JSON** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#option-struct-json-tags)
- **Response-derived IDs are escaped as one path segment** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#response-id-path-segment)
- **Bedrock re-reads environment and shared-file credentials on every request** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bedrock-credential-rotation)
- **Z.ai drops user and verbosity and reads Z.AI options from providerOptions.zai only** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#zai-user-verbosity-dropped)
- **Prodia no longer falls back to the legacy imageUrl** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#prodia-image-url-fallback-removed)
- **Deepgram has no default transcription model** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-no-default-model)
- **Deprecated v0.5 option spellings are not read** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deprecated-option-spellings-removed)
- **Gateway model fallback objects are strict; a JSON `{model, when}` fallback without `when`, with a non-string `question` or a fractional `atLeast.count` is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-model-fallback-strict)
- **KlingAI typed ProviderOptions sends Additional** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#klingai-typed-additional)
- **Groq reads only providerOptions["groq"] with camelCase keys; the openai-compatible namespaces, snake_case / kebab-case spellings and textVerbosity are not read** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#groq-options-groq-namespace-only)
- **Self-referencing values are an error (or the cycle is cut) instead of a fatal stack overflow or hang** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-2-compile-and-core.mdx#self-referencing-values-error)
- **Four more Gateway model IDs are deprecated; they still compile** (deprecation, still compiles). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#deprecated)
- **A tool with nil Parameters sends an empty object schema** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#nil-parameters-empty-object-schema)
- **A cyclic or unencodable caller value fails before any request** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#unencodable-request-value-error)
- **Topaz options that JSON cannot hold are an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#topaz-options-marshal-error)
- **Deepgram list options on batch transcription are repeated query parameters** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-redact-repeated)
- **Deepgram transcription sends mipOptOut** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-mip-opt-out-transcription)
- **Deepgram warnings escape control characters in caller values** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-warning-escapes)
- **Deepgram Flux models stream over /v2/listen; batch transcription rejects them** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-flux-streaming)
- **Deepgram Flux speech uses /v2/speak** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-flux-speech)
- **AssemblyAI streaming model IDs fail on batch transcription** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#assemblyai-streaming-ids)
- **Alibaba, Groq and xAI Responses generate bodies send no stream member** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#generate-body-no-stream-false)
- **Anthropic, AWS Anthropic and MiniMax send function-tool schemas as given** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-tool-schema-as-given)
- **OpenAI-family embeddings and Azure images send the TS members** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-family-embedding-members)
- **Baseten streams request usage** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#baseten-stream-usage)
- **Bedrock JSON requests send no Accept header** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bedrock-no-accept-header)
- **BFL unknown image model IDs use the latest API** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#bfl-unknown-model-latest-api)
- **Cartesia treats every ID except ink-whisper as streaming** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cartesia-streaming-by-default)
- **Cohere embeddings default input_type to search_query** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cohere-embed-input-type-default)
- **Deepgram speech sends encoding=mp3 by default** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepgram-speech-default-encoding)
- **DeepSeek uses the TS path and request rules** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#deepseek-ts-path-and-rules)
- **Fireworks image models use the TS per-model endpoints** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#fireworks-image-workflows)
- **OpenAI-compatible chat sends seed** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-compatible-seed)
- **AI Gateway sends the LanguageModelV4 wire** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gateway-language-model-v4-wire)
- **Google and Vertex always send generationConfig; Vertex embeddings always send parameters** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-empty-generation-config)
- **Groq transcription URL includes /v1** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#groq-transcription-v1-path)
- **Moonshot and Ollama JSON schema output uses response_format json_schema** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#moonshot-ollama-json-schema)
- **Replicate image: unversioned model IDs use the models predictions endpoint** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#replicate-image-models-endpoint)
- **Stability honours Size** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#stability-size-honoured)
- **Transcription multipart parts: model first, xAI sends model** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#transcription-multipart-order)
- **Unencodable tool-call arguments and tool results are an error naming the tool call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#unencodable-tool-part-error)
- **OpenAI-compatible providers send PDF file parts as data URLs; other documents fail** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#openai-compatible-file-parts)
- **Func and chan members of provider options are omitted** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#func-chan-provider-options-omitted)
- **Anthropic budget thinking becomes adaptive thinking on Opus 4.7, Opus 4.8, Opus 5 and Sonnet 5** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-budget-thinking-adaptive)
- **Alibaba video resolution tiers in any letter case** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#alibaba-resolution-tier-case)
- **xAI image provider metadata gains url, fileOutput and storageError** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#xai-image-url-metadata)
- **Perplexity sends an empty model ID** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#perplexity-empty-model-id)
- **Open Responses sends typed tool parameters and writes number tool results as JSON** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-tool-parameters-json)
- **Streaming-only transcription errors name StreamTranscription** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#streaming-only-transcription-error-text)
- **Message, part and tool-call options that cannot be encoded fail the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#message-options-unencodable-error)
- **A provider options value that cannot be encoded fails the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#provider-options-whole-value-unencodable)
- **Wrong-typed and unknown-enum provider options fail the call where TS rejects them** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#wrong-typed-provider-options-error-per-group)
- **OpenAI provider tool arguments with an unknown key are an error (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-tool-args-unknown-keys)
- **Anthropic MCP tool configuration and web tool arguments with an unknown key are an error (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-tool-config-unknown-keys)
- **xAI provider tool arguments with an unknown key are an error (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#xai-tool-args-unknown-keys)
- **Google Interactions tools with an unknown argument key are dropped with a warning (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interactions-tool-args-unknown-keys)
- **Open Responses allowedTools is validated (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openresponses-allowed-tools-validated)
- **Cerebras extras are forwarded as given** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cerebras-extras-forwarded)
- **ByteDance and KlingAI video inputs need a Type of url or file** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#video-file-type-required)
- **LMNT speech options of the wrong type fail the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#lmnt-option-types)
- **Alibaba legacy option spellings take the type check; file parts the model cannot take fail** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#alibaba-legacy-option-spellings)
- **OpenAI and Azure image size of another type than string fails the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-image-size-type)
- **Gemini image googleSearch is validated** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#gemini-image-google-search-validated)
- **Anthropic contextManagement needs edits** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#anthropic-context-management-edits-required)
- **Null members of the Google speech and Vertex Chirp options are errors** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-speech-vertex-null-members)
- **A fractional OpenAI embedding dimensions value is sent as given** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-embedding-fractional-dimensions)
- **OpenAI Live BuildSessionConfigForIntent returns the error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#openai-live-session-config-error)
- **A func or chan member of realtime session options is left out** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#realtime-session-options-func-chan-omitted)
- **A cut-off tool argument text leaves Arguments nil on Alibaba, Moonshot and Cohere** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cut-off-tool-arguments-nil)
- **An Ollama tool call without a name fails the response** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#ollama-tool-call-without-name)
- **Provider batch result streams keep an error terminal** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#provider-streams-keep-error-terminal)
- **Closing a Google interaction stream is bounded** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#google-interaction-close-bounded)

- **Provider options over the work limit fail the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#provider-options-too-large-error)
- **Serialized model configs judge credential names by their words** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#serializable-config-credential-words)
- **Cartesia volume is read through its JSON form** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-6-providers-details.mdx#cartesia-volume-json-form)
- **A tool choice that names a tool missing from the tool list is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#tool-choice-missing-tool-error)
- **An empty key from a credential function is an error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#credential-function-empty-key)
- **Tool options, tool choice types and a few Go-only options of the wrong type fail the call (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-5-providers-by-group.mdx#provider-tool-options-wrong-type-error)

#### MCP

- **MCP OAuth rejects unbound pre-registered confidential credentials** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-issuer)
- **MCP clients have no default request timeout** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-no-default-timeout)
- **An explicit MCPToolSchema.InputSchema schema is the tool's Parameters, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-explicit-input-schema)
- **MCP tool, prompt and resource calls answer input_required through OnElicitationRequest, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-input-required)
- **MCP OAuth token bodies and the event callback query follow URLSearchParams order and escaping** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-form-order)
- **MCP HTTP transport reports send failures to OnError as often as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-http-onerror-count)
- **MCP HTTP transport starts once** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-http-connect-once)
- **MCP SSE transport stays connected after a stream read error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-sse-read-error-connected)
- **MCP stdio transport disconnects when the server exits** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-stdio-server-exit)
- **MCP OAuth always sends the resource parameter** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-resource-always)
- **MCP OAuth clears refresh tokens without an authorization server binding** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-unbound-refresh-token)
- **MCP OAuth discovery rejects HTTPS to HTTP redirects** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-https-downgrade)
- **MCP responses match requests by JS Number(id)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-response-id-number)
- **MCP elicitation params follow the TS schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-elicitation-schema)
- **MCP send errors are unwrapped** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-send-errors)
- **MCP does not fall back to initialize after a discover network error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-discover-network-error)
- **MCP Apps: a non-array tool visibility follows TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-app-visibility-raw)
- **MCP and sandbox: error codes, capability extras and endpoint paths** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-sandbox-error-codes-capability-extras)
- **MCP, harness adapters and tool providers: `__proto__` results and non-finite values** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-harness-adapters-tool-providers-proto)
- **MCP OAuth discovery sends the latest protocol version** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-latest-protocol-version)
- **MCP, Vercel Sandbox and Prodia: `__proto__` results and empty bodies** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-vercel-sandbox-prodia-proto-results-empty)
- **MCP, Vercel Sandbox and tool providers: schema responses and large numbers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-vercel-sandbox-tool-providers-schema)
- **MCP HTTP transport rejects a failed POST with a JSON-RPC error** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-failed-post-error)
- **MCP `isError: null` results are rejected; prompts keep loose keys; per-request headers cannot override the protocol version; MCP results keep `resultType`, `_meta` and loose keys in `ResultType` / `Meta` / `Extra`; loose members of another type no longer fail the call; MCP Events results, definitions and control messages keep `resultType`, `_meta` and loose members; empty members a server sent are written back; `completion.total` must be a safe integer** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-tool-results-prompts-schemas)
- **MCP ListEventsResult writes an empty events list** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-list-events-empty-array)
- **A panicking MCP authorization server URL validator rejects the server** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-validator-panic)
- **MCP OAuth refuses a callback without iss when the server advertises it** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-iss-required-when-advertised)
- **MCP OAuth metadata URLs must be http or https** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-oauth-metadata-urls-http-https)
- **MCP stdio servers start in their own process group** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-stdio-process-group)
- **MCP stdio kills what a server that exited left behind** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-stdio-leftovers-killed-on-exit)
- **StdioTransport.Receive honors its context and wakes every waiter on Close** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#mcp-stdio-receive-context)
- **Commands the SDK starts run in their own session** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#commands-own-session)

#### Code mode

- **Code mode has a default 10 s CPU limit** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-cpu-limit)
- **Code mode caps concurrent scripts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-max-workers)
- **wazero is v1.12.0** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#wazero-version)
- **Code mode validates a bare schema.Validator Parameters** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-bare-validator-validated)
- **Code mode rejects `import(` written with JavaScript whitespace or multi-line comments** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-dynamic-import-js-whitespace)
- **Code mode detached bridge request errors name the tool, as TS** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-detached-tool-name)
- **Code mode host calls start when observed, run concurrently and fail the run when left unawaited or pending, as TS run** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-host-call-bridge)
- **Code mode resumes fail with a ProtocolError when the replay diverges from the recorded ledger** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-replay-checks)
- **Code mode Date.now() and Math.random() are deterministic per run and replayed on resume** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-deterministic-clock)
- **Code mode freezes the JavaScript intrinsics before the script runs, as TS run** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-frozen-intrinsics)
- **Code mode tools names inherited from Object.prototype call those functions** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-prototype-tool-names)
- **A code mode script awaiting a promise nothing settles times out** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-never-settling-timeout)
- **Code mode tool arguments devalue cannot serialize fail at the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-unserializable-arguments)
- **Code mode honors approval funcs and statuses and fails closed** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-approval-fail-closed)
- **Code mode honors Tool.ValidateInput** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-validate-input)
- **GetCodeModeInterrupt reads Go generate results** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-interrupt-go-results)
- **Code mode script errors keep their own text** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-error-text)
- **Code mode type stripping rejects an unbalanced closing bracket** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-strip-unbalanced-close)
- **Code mode limits template literal nesting to 32 levels** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codemode-template-nesting-limit)

#### Harness, ACP and fx

- **ACP lifecycle state persisted by v0.5.x does not resume** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-state)
- **A failed harness stop-condition suspension fails the turn** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-stop-suspend)
- **Harness adapters identify as ai-sdk-harness-id** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-client-app)
- **JSON tags changed on wire structs** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#json-tags-wire-structs)
- **With AgentSettings.Telemetry unset, the harness agent fires no telemetry** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-telemetry-unset)
- **Harness usage is the turn total, and a failed OAuth refresh fails start** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-usage-oauth)
- **fx: the built-in terminal tool is removed** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#fx-terminal-removed)
- **fx has an opt-in libfx runtime** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#fx-libfx-opt-in)
- **Harness continuations accept pointer content parts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-continuation-pointer-parts)
- **Harness tool specs send a tool's input schema in its key order (ToolSpec.InputSchema may be an *schema.OrderedSchema)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-tool-spec-schema-order)
- **ACP sessions need ResolveHostToolCall and IsMcpToolCall; acp.LegacyResolveHostToolCall keeps the v0.5 matching** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-host-tool-resolver)
- **Harness credential files are written atomically; new auth directories are 0700** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-credential-file-writes)
- **A harness without a bootstrap recipe sets up its sandbox on the first sandbox operation, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-deferred-sandbox-setup)
- **Denied host tool results carry the execution-denied model output, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-denied-tool-result)
- **Harness tool calls carry nativeToolName in their provider metadata, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-native-tool-name-metadata)
- **A built-in approval next to a host tool call pauses the turn and reports the unechoed host results, as TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-builtin-approval-host-result-pause)
- **Bridge frames sent while the socket closes are queued and resent after the reconnect, as TS** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#bridge-closing-send-queued)
- **The Claude Code start frame carries readableSkillRoots, deferredToolUseId and the new settings, with the ai@7.0.162 bridge** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#claudecode-start-frame-fields)
- **Vercel policy mutations refuse to drop response rules; a custom PolicySandbox needs PolicySessionInspector for object policies** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-response-rules)
- **Vercel sandboxes use v3 templates, keep Persistent, resolve relative working directories against the session cwd, and kill a spawned command when its ctx ends** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-sandbox-template-v3-persistent-live)
- **Cursor sessions report client-app version 1.0.88** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#cursor-client-app-version)
- **ACP `name: ""` counts as a name; new `acp.ToolCall.HasName`** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-toolcall-hasname)
- **The OpenCode enterprise domain is the WHATWG URL host** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opencode-normalize-domain)
- **OpenCode GitLab credential brokering is limited to the chat token exchange (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opencode-gitlab-chat-route)
- **claude-code turns fail after 120 s without a first bridge event (`TurnStartTimeout`), and a start lost on a reconnect is resent safely or fails clearly** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#claude-code-turn-start-timeout)
- **`bridge.WithBridgeToken` serializes the endpoint as a WHATWG URL** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#bridge-token-whatwg-url)
- **Credential brokering, GitHub Copilot hosts and Vercel port endpoints parse URLs like WHATWG** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-credential-urls-whatwg)
- **The embedded bridges are TS 3fab50aa9b (idempotent starts, Claude Code gateway model overrides)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-bridges-3fab50aa9b)
- **Vercel allow-all / deny-all policies are sent as {"mode": ...}** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-network-policy-mode-wire)
- **Vercel Sandbox.Update applies a policy to the session before PATCHing the sandbox** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-policy-update-order)
- **Vercel Sandbox API requests are retried and interrupted streams recovered like @vercel/sandbox 3.9.0** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-sandbox-retries-and-streams)
- **Vercel Sandbox request bodies carry the @vercel/sandbox 3.9.0 defaults** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-sandbox-request-bodies)
- **OpenCode keeps credentials and URLs that are set but empty** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opencode-empty-credentials)
- **Vercel `Sandbox.Update` extends a running session's timeout** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-update-extends-timeout)
- **A Vercel Sandbox OIDC token sets the team from its owner_id claim** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-jwt-claims)
- **The Vercel Sandbox reads the OIDC token from VERCEL_OIDC_TOKEN_FILE first** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-oidc-token-file)
- **Vercel OIDC token failures are LocalOidcContextError authentication failures, and empty claims are accepted** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-oidc-token-decoding)
- **Vercel Sandbox request queries keep empty values and the TS key order** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-query-empty-values)
- **Vercel network policy inspection lists sessions** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-policy-inspection-list-sessions)
- **Vercel snapshot listing follows every page** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-snapshot-pagination)
- **Vercel array owner_id sends one teamId per element** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-owner-id-array)
- **A pending host tool approval pauses the turn without waiting for other host results** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-host-approval-pause)
- **claude-code turns keep only their own bridge events** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#claude-code-turn-start-id)
- **Bridge suspend closes the WebSocket with the reason suspended** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#bridge-suspend-close-reason)
- **claude-code apiKeyHelper runs without sh on PATH** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#claude-code-apikeyhelper-shell)
- **Harness bridges are resynced to ai@7.0.165** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-bridges-0f3a85f92d)
- **Grok Build file reads need ACP approval** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#grok-build-read-approval)
- **Cursor and Grok Build ignore repository configs, hooks and MCP servers** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#repo-config-isolation)
- **OpenCode on Windows reads the XDG auth store first** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opencode-windows-auth-store)
- **Vercel Sandbox and MCP transports drop credentials on cross-origin redirects** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#redirect-credentials-cross-origin)
- **claude-code skips apiKeyHelper when a credential is set** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#claude-code-apikeyhelper-direct-credential)
- **HarnessAgent PrepareCall tools keep the harness builtins** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-preparecall-tools-builtins)
- **HarnessAgent warns when the Sandbox setting is used** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-sandbox-deprecated)
- **HarnessAgent error texts** (error text only). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-agent-error-texts)
- **Vercel legacy sandbox provider warns and honors a cancelled ctx** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-legacy-provider-deprecation-warnings)
- **Vercel sandbox reads treat file-not-found errors as missing files** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-sandbox-file-not-found)
- **Codex: an empty CODEX_HOME and empty refresh tokens** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codex-home-empty)
- **Harness auth files and lifecycle state follow TS** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-auth-files-lifecycle-state)
- **Harness file parts stay file parts** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-tool-output-file-part)
- **Harness bridges authenticate with a per-session public key** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#bridge-public-key-auth)
- **Harness turns with an output follow the TS output stage** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-output-stage)
- **askUserQuestions input and output follow the TS schema** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-questions-tool-schema)
- **Workflow, harness and schema: transport chunks, frame keys and issue order** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#workflow-harness-schema-transport-chunks-frame)
- **Harness, bridge and workflow: invalid frames, infinities and key case** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-bridge-workflow-invalid-frames)
- **Harness and bridge: stream-start warnings and inbound frames** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-bridge-stream-start-warnings-inbound)
- **A failing host tool streams as a tool-error part** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-failed-host-tool-error)
- **A HarnessAgent without telemetry settings reaches registered integrations** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-global-telemetry)
- **Bridge channels ping every 20 seconds** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#bridge-keepalive)
- **Harness writes to agent config directories need approval** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#write-protected-paths)
- **fx allow-edits asks approval for symlinked paths** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#fx-symlink-components-need-approval)
- **fx allow-edits asks approval for files the guarded write cannot replace and for large content** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#fx-guarded-write-limits)
- **The terminal UI shows the input each approval applies to** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#tui-approval-input)
- **A panicking terminal approval reader ends the run unapproved** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#tui-approval-reader-panic)
- **An unknown host-tool approval status denies the call** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-unknown-approval-status-denies)
- **Harness port details** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-port1-details)
- **Claude Code: a free-form answer to an AskUserQuestion keeps the selected options and sends the text as notes; host tools can be called by their bare name** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#claude-code-bridge-askuserquestion-notes-bare)
- **HarnessAgent PrepareCall receives the user tools only** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-preparecall-user-tools)
- **ACP state and MCP events write empty lists and objects instead of null** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-mcp-nil-lists-json)
- **ACP DoStart fails on a setting it cannot encode** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-start-unencodable-settings)
- **CreateACP copies nested settings** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-settings-deep-copy)
- **The Cursor harness advertises subagents and the cursor/task method** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#cursor-subagents)
- **An invalid PermissionMode is an error (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#harness-permission-mode-validated)
- **opencode: the next prompt after an error waits for the bridge to finish the turn** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opencode-turn-end-waits-for-the-bridge)
- **fx guarded write: deadlines, location checks and threat model** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#fx-guarded-write-deadlines-and-checks)
- **ChanHarnessWorkflowWriter: Write after Close is an error; NewChanHarnessWorkflowWriterContext** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#workflow-chan-writer-context)
- **Killing a Vercel sandbox command no longer leaves Wait blocked** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#vercel-sandbox-kill-log-grace)
- **codex and deepagents ignore the late finish of the previous turn** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#codex-deepagents-late-finish)

- **ACP: a cancelled turn releases the caller at once** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#acp-cancel-releases-caller)

#### Policy

- **An OPA answer without a usable result denies** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opa-undefined-result)
- **Shadow and WrapMCPTools call every approval form; unknown values deny (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#policy-approval-values-fail-closed)
- **Shadow policy decisions are reported in order, one at a time, with a copy of the tool input (not the live map); OPA calls without a messages slice are evaluated alone** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#shadow-decisions-reported-order-opa-calls)
- **Policy decision objects without a status type deny (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#policy-decision-objects-need-a-type)
- **Shadow and WrapMCPTools read a top-level value the same way** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#shadow-top-level-values)
- **OPA evaluations time out and are limited when a client ignores its context** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#opa-timeout-and-late-limit)
- **WrapMCPTools gives a typed nil per-tool approval the fallback (security)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#wrap-mcp-tools-typed-nil-entry)

#### Already changed in v0.5.3

- **Cohere uses the v2 API (v0.5.3)** (wire/protocol change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#v053-cohere-v2)
- **Every provider retries (v0.5.3)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#v053-retries)
- **The default HTTP client has no whole-request timeout (v0.5.3)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#v053-http-timeout)
- **A call to an unknown tool does not stop the loop (v0.5.3)** (silent behavior change). [Migration](../docs/08-migration-guides/from-v0.5-to-v0.6.part-7-mcp-code-harness.mdx#v053-unknown-tool)

---

## Behavior changes

These match TS and can change output. The ones that can need an edit are
also listed, with a link to their migration entry, under
[Breaking changes](#breaking-changes-with-migration).

### Core

- **`StreamText` step performance is the model call's**.
  `StepResult.Performance.ResponseTimeMs` and the rates built on it run from
  just before the model call to its finish part, as the
  `OnLanguageModelCallEnd` performance does; they no longer include tool
  execution or leave out the time to open the stream. `StepTimeMs` runs from
  after `PrepareStep`. Output timing follows chunk arrival. A step whose
  stream ended without a finish part reports only `StepTimeMs` and
  `ToolExecutionMs`. A stream retry fires `OnLanguageModelCallStart` again.
  So does each retried attempt to open the model stream (`MaxRetries`), which also restarts the model call's clock; the step
  start still fires once.
- **`GenerateText` step performance starts at the model call**. As TS, `GenerateText` and the legacy `ToolLoopAgent` loop take one
  timestamp after `OnStepStart`, just before `OnLanguageModelCallStart`, and
  measure both `ResponseTimeMs` and `StepTimeMs` from it. `StepTimeMs` no
  longer includes `PrepareStep` or prompt conversion (file downloads), and
  `ResponseTimeMs` now includes the `OnLanguageModelCallStart` callback.
- **UI stream `MessageMetadata` sees the call's finish part**: the `finish` input's part carries the raw finish reason and total
  usage. A start chunk that gives the response another message id ends the
  continuation (`isContinuation` false, the original message kept).
- **A provider tool-approval-request in a generate response takes its call**: in `GenerateText`, batch text results and the legacy
  `ToolLoopAgent` loop, the `ToolApprovalRequestContent` an MCP provider
  returns carries the parsed `ToolCall`, as in `StreamText` and TS
  `convertLanguageModelContent`; one that names no call of the response fails
  with `ToolCallNotFoundForApprovalError`. The legacy loop now pauses on such
  a request (it read `ToolCall.ProviderExecuted`, which was empty).
- **An approved call that does not run keeps its approval parts**: in `GenerateText` and the legacy `ToolLoopAgent` loop, a local
  call whose `ToolApproval` is approved but that does not run (its tool has
  no `Execute`, or the step's finish reason does not allow execution) records
  its automatic `ToolApprovalRequestContent` and `ToolApprovalResponseContent`,
  as `StreamText` and TS do; the legacy loop also gives it a generated
  approval ID, in call order. It is still not a tool result, and the run
  stops after the step.
- **A legacy `ToolLoopAgent` `ToolApproval` denial without a reason leaves it
  unset**, as `GenerateText` and TS do, so the provider's
  default denial text reaches the model instead of "Tool call to X was denied
  by ToolApproval policy." (the Go-only `ToolApprover` keeps that text).
- **A legacy `ToolLoopAgent` provider-executed call adds no null tool result**: a call to a configured provider tool (web search, code
  execution) without an approval put a second `ToolResultContent` with a
  JSON `null` output into the step content and the assistant response
  message, next to the provider's own result. The step now holds only the
  provider's result, as `GenerateText` and TS `convertLanguageModelContent`.
- **Legacy `ToolLoopAgent` prompts leave out local approval parts**: the tool-approval-request and -response parts of an
  automatically decided (or resumed) local approval reached the next model
  call, where the OpenAI Responses converter sent an `mcp_approval_response`
  for them. They are removed before the call, keeping a provider-executed
  call's approval response, as `GenerateText`, `StreamText` and TS
  `convertToLanguageModelPrompt` (WorkflowAgent's generate mode too).
- **`StreamText` terminal parts pass through `ExperimentalTransform`**, as TS's outer-stream parts do: the `abort` chunk and the
  `error` chunks of an incomplete model stream, a step that fails to open or
  prepare, and a run that ends before its first stream (with its `start`).
  A stream retry whose model call fails to open now ends the step with an
  `error` chunk, `finish-step` (finish reason `error`) and `finish`, after the
  failed attempt's open text and reasoning blocks are closed; it used to end
  the run with no step. An aborted step no longer fires the telemetry
  `OnStepError` (TS skips it once the signal fired); the telemetry `OnAbort`
  ends its spans, and a later step aborted while it opened reports only
  `OnAbort`.
- **An `Output` response format that cannot be built fails the model call**, as TS awaits it inside `doGenerate`/`doStream`: in
  `GenerateText`, `StreamText` and the legacy `ToolLoopAgent` loop the step
  start and the language model call start come first, and the step ends with
  `OnStepError`. `StreamText` used to ignore the failure on a later step.
- **Deferred provider tool results carry the tool's metadata**: a tool result or error with no call in the response takes
  `ToolMetadata` from the tool definition (TS `toolMetadata: tool.metadata`)
  in `GenerateText`, batch results and the legacy agent loop. Batch text
  results build their content like `GenerateText`: model tool results are
  provider-executed and carry their call's input. The legacy agent loop orders
  a step's tool outputs like `GenerateText` (outputs without approval, approval
  requests, approval responses, outputs with approval).
- **SSE streams follow TS eventsource-parser 3.0.8 at the end of a
  stream.** A final event with no closing blank line (or a last line with
  no terminator) is dropped, as in TS; v0.5.x dispatched it. This applies to
  every SSE provider and the AI Gateway video reader, which now uses the
  shared parser (multi-line data joined, `[DONE]` skipped).
- **A call that fails before its loop starts still ends its steering
  run**, as TS: `GenerateText` and `StreamText` start the
  `ExperimentalSteering` run before any validation, so a reused steering
  object is the first error and waiting `Steer` handles resolve as not
  delivered (`error`) instead of waiting forever.
- **`GenerateText` and the legacy `ToolLoopAgent` loop stop before the next
  step when the call was aborted after a step ended** (for example while a
  tool that ignores `ctx` ran), as TS `throwIfAborted`: no `PrepareStep` /
  `PrepareCall`, step start or step error is reported for that step. A
  `PrepareStep` `MaxOutputTokens` override below 1 is now rejected after the
  step's tools are prepared (and, in `GenerateText`, after the prompt is
  converted), as TS `prepareStepCallSettings`.
- **Batch tool definitions are compared as TS does.** `ExperimentalStartBatch`
  compares each request's prepared tools (resolved `DescriptionFunc`
  descriptions, the JSON input schema, input examples, provider options,
  strict; provider tool ID and args) and no longer compares `Title` or
  `OutputSchema`. Requests are validated one at a time, so the first
  request's error is reported first.
- **OpenAI-compatible streams (Fireworks, Together, Ollama, GMI Cloud, Vertex
  xAI, Z.AI) take the response ID, model and timestamp from the first event
  that has them**, skipping a placeholder event with empty values, as TS. With
  response headers set they used to come from the first event, so a
  placeholder made them empty.
- **With `IncludeRawChunks`, the raw chunk for a payload that is not valid
  JSON has a nil `Raw`** (TS `rawValue: undefined`), in every SSE provider
  and Bedrock. It used to carry the payload text.
- **`StreamObject` keeps reading after a provider error part**, as TS. The
  first error part is the call's error (finish reason `error`), `OnError`
  fires once per error part, and the call's telemetry ends through `OnEnd`
  rather than `OnError`. `ObjectOnStartEvent.Schema` and `ai.schema` carry
  the wrapper schema the model is asked for in array and enum mode.
- **The legacy `ToolLoopAgent` ends its root span with the settings it
  started it with**, so a `PrepareCall` telemetry override no longer leaks
  it, and opens one when an override turns telemetry on.
- **Telemetry: the GenAI integration records no tool result for a tool
  without one, and `EnrichSpan` values are sanitized by Go kind** (empty
  arrays and byte slices dropped, pointers and named types read as their
  value).
- **A harness turn's result takes the raw finish reason and provider
  metadata of the adapter's terminal `finish`, also when it has none**, as TS
  `finish(input)` does, instead of keeping the last step's. A turn that ends
  without an adapter `finish` (host-input pause, stop condition, suspension)
  has a finish part holding the last step's provider metadata and the summed
  step usage, like TS `finish()`.
- **A harness turn fails with the unclosed-step error only when the open step
  recorded content** (text, reasoning, a tool call, result or approval), as TS
  `currentStepContent.length > 0`. A step that only saw tool-input, source,
  file or replayed parts before the terminal `finish` no longer fails it.
- A harness step's `Response.Timestamp` is the time the step finished, as TS
  `finishStep` builds the response, not the time it opened.
- **A harness turn suspended before the adapter's `finish` still ends with a
  finish part** (finish reason `other`, the open step discarded), as TS
  `result.finish(undefined)`. `ToUIMessageStream` maps a call-level finish
  that follows step parts to the UI `finish` part only, with no
  `finish-step` and no closing of open text or reasoning blocks.
- **A legacy `ToolLoopAgent` `PrepareCall` telemetry override that switches
  integrations gives the new integrations a root span of their own** (reused
  if a later step switches back); every root ends with the call.
- **`GenerateObject` and `StreamObject` check the output settings before
  `MaxRetries`**, so invalid output settings are reported first, as in TS.
- **Telemetry:** the GenAI object root records the prompt in
  `gen_ai.input.messages`; SemConv message parts keep the TS key order
  (`{"type":...,"content":...}`); a provider-executed tool error that is not
  an `error` sets the tool span's error status without a message; the legacy
  integration records an empty object text as `ai.response.object` and
  `ai.response.reasoning` for any reasoning part, also one with empty text
  (new `TelemetryStepEndEvent.ReasoningParts`); harness telemetry joins
  reasoning parts with a newline.
- **fx:** the sandbox `realpath` output is decoded like Node
  `Buffer#toString('utf8')` (one U+FFFD per ill-formed sequence).
- **A harness turn's terminal finish opens no step**: after a suspended
  turn discards its open step the full stream no longer repeats
  `start-step` before `finish`, and a turn with no step ends with the
  `finish` part only. A general `NewStreamTextResultFromParts` stream whose
  only step ends directly in `finish` keeps its UI `finish-step` and
  `OnStepEnd`.
- **A harness turn paused for host input ends with the last step's finish
  reason** (`tool-calls` for the step closed at the pause, `other` before any
  step), like TS `result.finish()`, instead of an empty one.
- **`CreateUIMessageStreamWithOptions` injects the response message id into
  every `start` chunk that has none**, like TS: an earlier `start` with its
  own id no longer changes what later ones get, and an explicit empty id is
  kept.
- **A legacy `ToolLoopAgent` `PrepareCall` override that switches
  integrations keeps the loop's context for later steps** (total timeout,
  run id, tool-call telemetry and event call ids); only the new root's span
  comes from the sibling root.
- **Telemetry:** the legacy integration records `ai.response.reasoning` for a
  step (and call) whose only reasoning is a reasoning file, as TS counts
  reasoning-file parts (new `ReasoningFiles` on the step-end and finish
  events).
- **A `StreamText` run that fails before its first model stream opens** (an
  invalid prompt, a missing tool result, a failed approval resume, invalid
  `PrepareStep` instructions or settings) now calls `OnError` and its full
  stream carries `start` and an `error` chunk, as TS streamText reports these
  through the same error part as a model call that fails to open. A later
  step that cannot be prepared (its prompt conversion, `PrepareStep`
  instructions or settings) now ends the full stream with an `error` chunk
  too. `Err()` is unchanged. When the context is already canceled at that
  point (whatever the error), the run ends like TS's abort instead: before
  the first stream, `OnAbort` and a `start` and an `abort` chunk (also when
  the first model call fails to open after a cancel, which used to emit no
  chunks); at a later step, an `abort` chunk; no `OnError` and no `error`
  chunk either way. Telemetry integrations get `OnError` and then `OnAbort`
  for a run aborted before its first stream, as TS's pipeline catch.
- **xAI Responses generate keeps tool calls in output order** in the content:
  a function call ahead of a message stays ahead of its text, and a
  provider-executed call (image generation, web/file search) comes before its
  result.
- **Telemetry: a canceled or timed-out `GenerateText` reports `OnError`, not
  `OnAbort`**, as TS `generateText` has no abort telemetry: the root and step
  spans carry the error status. The legacy `ToolLoopAgent` loop does the
  same. `GenerateTextOptions.OnAbortEvent`/`OnAbort` still fire.
- **Telemetry:** legacy `ai.prompt` records instructions given as system
  messages (`InstructionMessages`) as the message array
  (`{"system":[{"role":"system","content":...}],...}`), as TS
  `JSON.stringify({system: instructions})`, instead of their joined text. A
  string `System` is still a string. The legacy `ToolLoopAgent` root now
  carries `AgentConfig.InstructionMessages` (also the GenAI
  `gen_ai.system_instructions` of its root), and its steps pass the step's
  instruction messages to the chat span (`gen_ai.system_instructions`) and
  to the legacy step span's `ai.prompt.messages`.
- **Telemetry:** a harness continuation turn (no fresh prompt) records its
  empty message list like TS `messages: []`: legacy `ai.prompt` is
  `{"messages":[]}` and the GenAI root `gen_ai.input.messages` is `[]`
  instead of being left out.
- **Telemetry:** a harness step's legacy span records `ai.response.id`
  (`{callId}-{n}`), `ai.response.model`, `ai.response.timestamp` and the
  matching `gen_ai.response.*`, as TS `lifecycle.stepEnd` passes the step's
  response.
- **GenAI telemetry:** the text root and chat spans format the caller-facing
  messages like TS `formatModelMessages` (image parts as `uri`/`blob`, parts
  the TS converter does not map, such as an assistant custom part or a tool
  approval response, by type only); instruction messages are one
  `gen_ai.system_instructions` part each instead of system messages in
  `gen_ai.input.messages`; the chat span reports the root call's request
  settings, not a `PrepareStep` override; file data that is an http(s)
  string is a `uri` part. New `Messages` and `InstructionMessages` fields on
  `LanguageModelCallStartEvent` and `InstructionMessages` on
  `TelemetryStartEvent` carry the inputs.
- **fx `glob`:** braces expand like minimatch (`{1..3}`, `{a..e..2}`,
  padded and reverse sequences, `${...}`, `{a},b}`, at most 100000
  expansions), and patterns are preprocessed like Node `path.matchesGlob`
  (`.` and empty segments dropped, `a/../b` resolved, `**/..` and
  second-phase merges). A pattern over 64 KiB fails with "pattern is too
  long".
- **Telemetry ignores events for calls it never saw start.** As in TS, the
  OpenTelemetry integrations create call state only at an operation start.
  An event for an unknown call id no longer creates state or falls back to
  the span in `ctx`, which could end the caller's span or another
  integration instance's spans. The legacy `GenerateAgent` loop now sends
  the same `user-agent` tags as `Generate`.
- **Generated IDs use the TS formats.** Approval IDs come from the call's
  ID generator (`InternalOptions.GenerateID`), and the defaults are TS's:
  `aitxt-` plus 24 characters for text calls and the agent loop, `aiobj-`
  plus 24 for object calls, and 16 characters for `CreateUIMessageStream`
  message IDs. v0.5.x used `call-` plus 24 characters. Code that matches
  the `call-` prefix on these IDs must change; telemetry call IDs keep it.
- **A `StreamText` step that ends in an error part finishes with `error`**,
  also after a finish part or when an earlier step finished otherwise.
- **Tools in a step run concurrently by default** (TS `Promise.all`) in
  `GenerateText`, `StreamText`, `ToolLoopAgent` (including the legacy
  `Execute`/`GenerateAgent` loop), approval resumes and `WorkflowAgent`.
  Tool `Execute` functions and callbacks must be safe to run concurrently.
  Use `ToolCallID` to match streamed results. Set `ToolCallConcurrency: &one` (`one := 1`) to run them one
  at a time.
- **Errors are returned as is**, without Go-added prefixes such as
  "... failed at step N:", "generation failed:", "output parsing failed:" or
  "failed to start stream:". Use `errors.As`/`errors.Is` instead of matching
  text. `InvalidArgumentError` text is now
  `Invalid argument for parameter <field>: <message>`, and
  `TypeValidationError` text is on one line.
- **`StreamTextResult.Text()`** (and the end event and telemetry text) is
  the final step's text, as TS `result.text`. `ReadAll()` still returns
  every step's text. The same applies to harness and external streams.
- **`OnFinishEvent` aggregates across steps** (usage, tool calls and
  results, sources, files, warnings) and adds `Content`, `FinalStep` and
  `ResponseMessages`.
- **`ToolResults` no longer holds bookkeeping entries** for calls awaiting
  approval, auto-denied calls or provider-executed calls without a result;
  read the approval content parts in `Content` instead.
- **`Usage.TotalTokens` is input + output tokens** for every provider, as TS
  computes it, instead of the wire `total_tokens`.
- **`ReasoningText` joins reasoning parts with no separator**, as TS.
- **Prompts that contain tool calls without results** fail with
  `*types.MissingToolResultsError` (provider-executed calls are exempt). A
  tool result that answers no tool call fails with "Tool call <id> not
  found."
- **`PrepareStep` `ActiveTools` is honored**, and `ToolLoopAgent` passes the
  full tool set so `PrepareStep` can widen it. `PrepareStep`
  `ProviderOptions` are deep-merged onto the call's options.
- **Stop conditions run only when the loop would otherwise continue.**
- **`StreamText` full stream** keeps `reasoning-start`/`reasoning-end` by
  default and no longer carries the Go-only markers (`stream-start`,
  `response-metadata`); `OnChunk` still receives them.
- **Callbacks and telemetry integrations that panic no longer break the
  call**, as TS ignores callback errors.
- **Telemetry spans follow the TS GenAI shape**, and telemetry `callId` is
  `call-` plus 24 alphanumerics.
- **The registry lists providers in TS `Object.keys` order**: registration order, with array-index names (`"0"`, `"1"`, ...) first in numeric order.
- **The JSON Schema validator** enforces `if`/`then`/`else`, `contains`,
  `dependencies` and `dependentSchemas`; input that ignored them now fails.
- **`Rerank` and `Embed` accept an empty query, documents or input**, as TS.
- **JSON written to requests, telemetry and UI streams is not HTML-escaped**
  (`<`, `>` and `&` stay literal), as `JSON.stringify`. Query strings use the
  `URLSearchParams` byte set (`~` is encoded, `*` is not).
- **`Transcribe` returns an empty transcript** instead of an error when the
  model returns no text.
- **`GenerateImage` runs model calls in parallel** when `N` exceeds the
  model's per-call limit, and sums token usage across calls.

- **The legacy `ToolLoopAgent` loop runs the first step's `PrepareCall`
  before it opens its root span**, as TS `ToolLoopAgent` applies
  `prepareCall` before `generateText` starts: the root (`ai.generateText`
  start event), `OnStartEvent`, the total timeout and the tool-approval
  resumption use the prepared model, instructions, messages, settings,
  headers, retry count and tools, and step 0 runs with that configuration
  (`PrepareCall` is not called a second time for it). A first-step override
  that disables telemetry opens no root. The root's end event reports the
  last step's model, runtime context and tools context, like TS `onEnd`.

- **`GenerateText` and the legacy `ToolLoopAgent` loop notify each tool call
  and resolve its approval in one pass, call by call**, as TS
  `generateText`: `OnInputStart`, `OnInputAvailable`, then the approval of
  the first call before the next call's callbacks. The legacy loop now
  resolves every approval before running any tool, so an approval that
  cannot be resolved fails the run before a tool executes (tool calls run
  concurrently); input callbacks use the execution tool set, like TS
  `stepExecutionTools`.
- **An empty, non-nil `ActiveTools` leaves no tools active in the legacy
  `ToolLoopAgent` loop**, as TS `filterActiveTools` and `GenerateText`;
  v0.5.x ignored it and sent every tool. Only a nil `ActiveTools` keeps
  all tools. A tool call against such an emptied set is a
  `NoSuchToolError` ("Available tools: .") that `RepairToolCall` can
  repair, as in TS.
- **The `GenerateText`/`StreamText` per-step timeout starts before
  `PrepareStep`**, as TS arms its step timer at the top of each step: time
  spent in `PrepareStep` counts toward `Timeout.PerStep`.
- **Error text: names are quoted as TS template literals**. Messages that quote a name use `"a"b"` instead of Go `%q` escaping,
  so the text changes only for a name containing `"`, `\`, a non-ASCII or
  a control character; the error types are unchanged. Messages from v0.5.2:
  `CreateIDGenerator`'s separator error, `ExperimentalToolCallers` ("unknown
  tool", "contains an invalid caller"), tool search validation,
  `ExperimentalStreamTranscribe` for a model without streaming, decision
  (formerly evaluation) answer validation and the decision language
  model's `Question "<id>" ...` messages, and
  `DecisionUnsupportedQuestionTypeError`. The download URL check
  (`CreateURLDownload`, `GenerateVideo` downloads) writes a blocked hostname
  unquoted, as TS (`URL with hostname printer.local is not allowed`).
- **`OnStartEvent.Messages` holds a `Prompt` string as one user message**
  for `GenerateText` and `StreamText` (v0.5.x: empty), as TS
  `initialPrompt.messages` (see the migration guide).
- **Struct schemas are sent closed.** Every struct object now has `additionalProperties: false`, like TS `zodSchema`; validation still accepts and ignores an extra key in a reply (zod strips it).
- **SchemaFor describes the type as encoding/json reads it.** Embedded fields, `time.Time`, arrays, maps, pointers, recursion and tags are now described correctly; re-check any schema you compared byte for byte.
- **Pointer fields are optional and nullable.** A pointer field is no longer in `required` and accepts null; add `validate:"required"` to keep it required.
- **Validate rules and descriptions reach the schema.** Enum, size bounds and descriptions are now sent and enforced; remove a tag to drop the constraint.
- **Typed tools use SchemaFor.** Typed tools send `SchemaFor[In]()`; a Strict tool needs every field required (no `omitempty`, `omitzero` or pointer fields), or pass `ai.WithToolSchema`.

### Providers

- xAI Responses follows TS's schemas for hosted tool output: a `web_search_call` action of an unknown type yields `{}`, a URL source
  with an empty URL is kept and a null `url` or `pattern` stays null; a
  `url_citation` with an empty URL is a source, one with a null title or a
  non-string URL is not, and a malformed annotation no longer drops the
  message text. Only the matched action type's fields are checked.
- Anthropic `DoGenerate` in jsonTool mode keeps a `compaction` block's text
  and puts the json tool's text in its block's place, after any server tool
  call or result before it, as TS. A response with only the
  json tool is unchanged: the JSON is in `Text`. A Google Interactions
  tool-result `ImageContentBlock` takes TS's file-with-data path: a bare
  `image` or empty media type is sniffed and a non-image type is dropped with
  TS's warning.
- Anthropic `DoGenerate` in jsonTool mode builds `Text` from the content's
  text parts in order, so a json tool text ahead of a `compaction` block
  stays first. Outside jsonTool mode `Text` is unchanged.
  Google Interactions: a stringified assistant tool-call input with a
  `__proto__` key or a `constructor.prototype` member is sent as
  `{value: input}`, as TS `safeParseToolArgs`.
- The Anthropic stream emits a finish chunk on every `message_stop`, built
  from the stream-wide finish reason and usage, including a repeated
  `message_stop` with no new `message_start` (TS doStream).
  Google Interactions compaction also links an assistant turn through a
  tool-result or reasoning-file part's `interactionId` (TS checks every
  part), and static video offsets use JavaScript number formatting (`1e-7s`,
  `1e+21s`, `0s` for negative zero), as TS's template literal.
- An Anthropic `message_stop` with no earlier `message_start` or
  `message_delta` reports `providerMetadata.anthropic.usage: null` and TS's
  initial usage object (zero token counts, `iterations: null`) as
  `usage.raw` (TS `rawUsage ?? usage`).
- An SSE event named `done` that carries a JSON payload is an ordinary chunk in
  every OpenAI-compatible and SSE provider stream; only `data: [DONE]` ends
  the stream, as TS `parseJsonEventStream` ignores event names. OpenAI
  Responses and Open Responses no longer retry the "returned no output" 500
  error (TS `isRetryable: false`).
- **OpenAI Responses and Open Responses `DoGenerate` keep client tool calls
  in output order in `Content`** (TS doGenerate): a function call that came
  before a message is no longer moved after its text, so the next step's
  assistant message replays the items in the order the model produced them.

- **Provider IDs follow TS `config.provider`**: `groq.chat`, `mistral.embedding`,
  `openai.image` and so on (they were the bare provider name). Telemetry
  `ai.model.provider` and `SerializedModel.Provider` change accordingly;
  provider option and metadata keys do not, and payloads serialized by
  earlier versions still restore.
- **Responses and stream chunks are validated against the TS schemas.**
  About 25 more providers reject a 2xx body that does not match with
  "Invalid JSON response", and malformed stream chunks become error parts.
  Some bodies accepted before now fail, such as Cohere's legacy plain-array
  `embeddings`.
- **Invalid provider options fail with `*InvalidArgumentError`** across chat,
  embedding, media and transcription providers, as TS `parseProviderOptions`.
- **A missing API key fails at request time with `LoadAPIKeyError`** for
  every provider that loads one in TS.
- **Unsupported model types return `*NoSuchModelError`** with the TS text.
- **Anthropic, Bedrock and Google `result.Content` is in response order.**
- **OpenAI Responses computer, local shell, shell and apply-patch tools, and
  Anthropic computer, text editor and memory tools, are client-executed.**
- **`googlevertex.New` falls back to Application Default Credentials** when
  no API key or credentials are set.
- **OpenAI-compatible providers** send assistant text as one string, replay
  reasoning as `reasoning_content`, and default `SupportsStructuredOutputs`
  to false.
- **Gemini uses its JSON response tool only for `gemini-` model ids** (TS
  `/(^|\/)gemini-/i`): a `.`-prefixed id such as `eu.gemini-2.0-flash` sends
  `responseJsonSchema` with the function tools.
- **Perplexity ignores loose `providerOptions.perplexity` keys named
  `temperature`, `top_p`, `max_output_tokens` or `response_format`**; use the
  call settings, as TS assigns those body keys from them. Perplexity
  embeddings decode url-safe and unpadded base64, as TS does.
- **Non-2xx responses with an empty or non-JSON body** use the HTTP status
  text as `ProviderError.Message` (`Bad Gateway`); the body stays in
  `ResponseBody`.
- **OpenAI chat streams fail the call on an error before output.** An error
  frame after the empty first `{role:"assistant",content:""}` chunk or a
  finish-only chunk now fails the call (retryable), as TS, instead of
  streaming an error part. OpenAI-compatible chat models are unchanged.
- **OpenAI Responses `IncludeRawChunks` yields one raw part per event.** Raw
  parts were duplicated after the first output event, and those of
  `response.in_progress` and unmodeled early events were dropped. The finish
  `responseId` comes only from `response.created`.

### Workflow, MCP, code mode and harness

- **`WorkflowAgent.Stream` has no default step limit** (TS defaults only
  generate to 20 steps). Set `StopWhen` to bound a stream.
- **`WorkflowAgent.Stream` emits approval requests after the step's tool
  results**: it resolves a step's tool approvals after the
  model stream and writes the `tool-approval-request` parts after the tool
  results, as TS WorkflowAgent (`writeToolResults`, then
  `writeApprovalRequests`). The step content and the assistant message list
  the approval requests after the calls and results, as in generate mode.
  Earlier, each request came right after its tool call (StreamText's order).
  New `InternalOptions.DeferApprovalRequests`.
- **`WorkflowAgent.Generate` forwards a provider-executed denial as is**: resuming a denied provider (MCP) approval sent the
  model an extra `execution-denied` tool result next to the forwarded
  approval response, because the legacy loop resumed the approvals a second
  time. TS WorkflowAgent forwards only the response, as `Stream` already did
  (new `InternalOptions.ApprovalsResumed`).
- **MCP clients have no default request timeout**, JSON-RPC request IDs
  start at 0, `MCPClientError.Error()` is the bare message, and the HTTP and
  stdio transports probe `server/discover` first.
- **Code mode**: runaway recursion throws a catchable
  `InternalError: stack overflow`; TypeScript with `import`/`export` or an
  angle-bracket assertion runs unmodified, as Node does.
- **fx: the built-in `terminal` tool is removed**, as in TS;
  `inactiveTools: ["terminal"]` now returns an error.
- **Harness adapters identify as `ai-sdk-harness-<id>/<version>`** in
  `User-Agent` and `x-client-app`.
- **A failed OAuth refresh fails start** for Claude Code and Codex instead of
  being treated as "no credential".
- **With `AgentSettings.Telemetry` unset, the harness agent fires no
  telemetry**, even to globally registered integrations.
- **`harness.Agent.Generate(...).Usage` is the turn total.**
- **A harness host call for a builtin name is denied, not a turn failure.**
  As in TS, a host tool call is checked against the active user tools only.
  A host call that names a builtin other than `askUserQuestions` gets an
  `execution-denied` result with the builtin-filtering reason and the turn
  continues; before, the turn failed with "could not validate host tool".
- **Harness tool-execution-end callbacks see the runtime's result as sent.**
  As in TS, `OnToolExecutionEnd` and the model-call-end content get the
  provider-executed result before the session work dir is stripped (the
  consumer stream still sees the stripped copy), and a runtime tool error's
  text is the `getErrorMessage` of its value (JSON for an object) instead of
  Go `%v` formatting.
- **The `WorkflowAgent` root span's start event carries the call's
  messages, request settings (`maxOutputTokens`..`seed`), `maxRetries`
  (default 2), headers (tagged `ai-sdk-agent/workflow`) and tools context**,
  as TS `telemetryDispatcher.onStart`, so the legacy root records
  `ai.prompt`, `ai.settings.*` and `ai.request.headers.*` and the GenAI root
  its request attributes. `PrepareCall` now always runs before the root
  opens (it ran early only when approvals were resumed), so the root reports
  the prepared model and settings; messages a `PrepareCall` returns replace
  the prompt, as in TS.
- **The `WorkflowAgent` `OnEnd` event's `Messages` start from the
  conversation the loop ran on**, as TS: the instructions as a system
  message, the input messages after `PrepareCall` and the approval resume
  (resolved approvals replaced by their tool results, consecutive tool
  messages combined), then each step's messages. Drop the leading system
  message (or set `AllowSystemInMessages`) before passing them back as
  `Messages`.

---
- MCP stdio servers start in their own process group, and `Close` kills the group (a server that ignored end of input left its children running). A terminal Ctrl-C no longer reaches the server: trap SIGINT and SIGTERM in the host and call `Close`.
- Commands the SDK starts (`ai.ShellSandbox`, the `local` harness sandbox, the subscription credential and `gh` helpers, MCP stdio servers) run in a session of their own (a job object on Windows): no controlling terminal (`/dev/tty` fails at once), terminal signals such as Ctrl-C do not reach them, and children they leave running are stopped with them. A process that starts its own session (`setsid`) is out of reach. Process-tree stopping on Windows is implemented but was not executed in testing.
- The fx guarded write runs every sandbox command under a Go-side deadline (write 30 s, decision 20 s, probe 15 s, replaceable and size 10 s), refuses to rename after 20 seconds, fails with `could not be verified` when the pinned directory is no longer at the requested location, and asks for approval for a mount-point target, a setgid directory with another group and a case-variant of a protected name. The threat model and the residual limits are in the harness guide.
- `workflow.NewChanHarnessWorkflowWriterContext(ctx, ch)`: a writer whose `Write` blocked on a full channel stops when `ctx` ends. `ChanHarnessWorkflowWriter.Write` after `Close` returns an error instead of panicking, and `Close` is idempotent. `WorkflowRunMultiplexer` gains `RetainFinishedRuns` and `RetainFinishedFor` (defaults 256 runs and 10 minutes) so finished runs are not kept for ever.


## Fixes

The notable fixes are below. The full list is in
[`CHANGELOG.md`](../CHANGELOG.md). Fixes marked (v0.5.3) were also released
in v0.5.3.

### Core

- Error and warning texts built from a recovered panic value, a tool result or a caller option no longer overflow the stack when the value contains itself; they read `[circular <type>]` (or `[<type> nested more than 10000 levels deep]`). A caller `MarshalJSON` that panics is an error instead of a crash in schema defaults, `ai.SignToolApproval`, typed tool input decoding, UI message metadata, batch tool definitions and UI tool outputs. `ConvertToModelMessages` reports a UI tool input it cannot encode instead of sending an empty input.
- provider-executed MCP calls get no client tool error; GenerateText has no 1000-step ceiling; StreamText and the agent loop download generated files with `ExperimentalDownload`; code mode approvals fail closed and honor `ValidateInput`; invalid tool calls give one UI error; `ValidateUIMessages` reports TS issues; legacy telemetry writes the TS V4 prompt; span `exception.type` is the TS error name; Anthropic batch betas, Bedrock and Google connection errors, typed provider-option literals in every provider, Gateway batch V4 results, Gemini document sources, BFL video poll authentication, 32-bit seeds (fal, Deepgram, BFL, Stability, Prodia), WebSocket message reassembly, aborted calls returned unchanged by every provider, and Rev.ai / ByteDance / Gladia error codes.
- transport connect and response-header timeouts are the retryable `Cannot connect to API` error in the shared client and every raw provider call (Azure, Google, Vertex, Bedrock, Anthropic batch, OpenAI catalog, BFL); WorkflowAgent stream skips `OnStepEnd` for a paused step; telemetry tool inputs keep the model's key order; element streams and harness output follow the TS output stage; the loop root `ai.prompt` keeps a string prompt; LangGraph SSE decoding follows langgraph-sdk; Anthropic `DoGetBatchResults` sends credentials to the API-origin results URL for a provider without an explicit `BaseURL` and uses the configured `HTTPClient`; Anthropic and Bedrock provider metadata and tool results keep only the keys the TS schemas declare; Bedrock reads `AWS_BEARER_TOKEN_BEDROCK` at creation; typed provider-option literals in Google Interactions parts, BFL, fal, Hume and LMNT; forgiving base64 for every `types.DecodeFileDataString` caller and the audio / video inputs; `Date.parse` timestamps (Google, Gateway, Anthropic Files, xAI, Bedrock, speech stream); `Retry-After` read with JS `parseFloat` / `Date.parse`; zod `z.url()` values for BFL and Perplexity; realtime usage token counts keep the JS number; missing API keys returned as `LoadAPIKeyError` (OpenAI media, Together, Fireworks, DeepInfra, Mistral realtime, Google Interactions); query parameter and request body key order (Deepgram, OpenAI batch, Google Interactions, BFL, fal, Replicate, Vertex Chirp); MCP events and input_required wire order.
- a network failure in a media poll or download that ports TS getFromApi is the retryable `Cannot connect to API` error (BFL video, Replicate, KlingAI, ByteDance, fal, Gladia, Rev.ai, Luma, LMNT, Topaz, MiniMax, Fireworks, xAI, OpenAI-compatible images, HeyGen), while the Google Files upload and realtime client secret return the raw fetch error; the speech, transcribe and streamTranscribe telemetry end events carry the model's own provider metadata (no `{}` default on the span); element streams read their own replaying cursor and follow a harness turn's first text block; OpenAI Completions, Moonshot and DeepSeek Responses logprobs keep only the TS schema keys; forgiving base64 for OpenAI, Azure MAI, xAI and Together images and audio; API key callback errors returned as is from the OpenAI, xAI, DeepSeek, Anthropic, Topaz and Prodia Files / Skills / media calls; WHATWG URLs for the OpenAI and xAI realtime sockets, the LangSmith transport, BFL polls and the video and transcribe downloads; Gateway language and decision models forward provider options as given; Vertex errors follow the Vertex error schema; Deepgram fails on a response with no channel; `SpeechStreamUsage` counts keep the JS number; numeric error codes read as JS number text; Anthropic and Bedrock citation ids, empty metadata strings, rerank region, image size and cache points follow TS in edge cases; MCP `CallToolResult` validation, the Vercel Sandbox abort and auth checks, Topaz, MiniMax, DeepInfra, You.com, Google batch and Interactions, Perplexity and Azure Speech edge inputs follow TS.
- provider response bodies, stream frames and error bodies decode with exact keys, as the TS zod schemas match them (`jsonexact` at every direct decode, with a type-checked source guard; provider options keep case-insensitive keys, a known difference); provider calls that check the status themselves fail on any non-2xx response, as TS `response.ok` (Google, Groq, Mistral, Perplexity, HeyGen, Vertex, Gateway metadata, Anthropic, OpenAI, xAI, DeepSeek, Deepgram, Cartesia, Hume, Fish Audio, BFL, fal, Luma, ByteDance, Replicate, Topaz, DeepInfra, MiniMax, Vercel Sandbox); realtime and live WebSocket URLs follow the WHATWG parser (`toWebSocketUrl` / `new URL`) for OpenAI, Azure, xAI, ElevenLabs, Cartesia, Deepgram, Mistral, Google, Vertex and the Gateway; an abort with a cause reports the cause (`context.Cause`, TS `abortSignal.reason`) in Decide, the decision language model, Google decisions, StartBatch, tool execution and refinement, WorkflowAgent, StreamText and the WebSocket streams; Date#toISOString years outside 0..9999 use the expanded form (OpenAI and xAI batch, Google realtime tokens, code mode, telemetry timestamps); the LangSmith run stream body matches RemoteGraph (`recursion_limit` 25, no `type` key, TS key order); StreamTranscribe telemetry events carry the TS fields and its `Responses()` no body; streaming audio results wait for the FullStream reader; StreamSpeech leaves a model-owned text stream to the model; speech stream envelopes are JSON.stringify text; the non-retryable RetryError keeps quotes; Transcribe's invalid base64 text and video `http(s)` data strings follow TS; Gateway decision answers and warnings keep only their own fields; Google Interactions, HeyGen, Google Files and batch, Anthropic Files and Skills, Bedrock reasoning metadata and rerank, ElevenLabs frames, OpenAI Files / batch / stream errors, xAI and DeepSeek Files, MCP `CallToolResult`, DeepInfra, MiniMax and Prodia edge inputs follow TS.
- the Open Responses finish reason follows TS `mapOpenResponsesFinishReason` (length and content-filter with tool calls); Google Interactions built-in tool calls carry no provider metadata; StreamText reports the abort cause at every abort point, and an abort during limited tool concurrency, in a WorkflowAgent approved resume, in media polls, in the Gateway streams, the Vercel sandbox stdin, the MCP transports, the ACP and Grok Build sandbox preparation and the bash tool returns the cause, while a retry backoff wait returns the context error (TS `delay`); streaming WebSocket models that fail to open report the provider's TS socket error, and a cancel during the handshake the cause; the case-exact source guard follows `interface{}` decode helpers and covers MCP server messages, the Vercel sandbox API and the shared provider code (Gateway and Interactions lenient decoders, Open Responses bodies, compat stream usage and errors, the network policy, OpenAI Responses prompt tool arguments); the zod validators read numbers beyond the double range as JSON.parse does and `z.number()` rejects non-finite values; the Gateway speech stream fails on undecodable audio with atob's `InvalidCharacterError`; a stopped UI SSE writer writes nothing more (a keep-alive could follow the stop under load); empty stop sequences are sent by the OpenAI-compatible chat providers; present empty strings are kept by OpenAI, xAI and Open Responses; DeepSeek Responses and OpenAI batch bodies are validated; `jsonexact` follows Go's field dominance rules; urlnorm setters, the speech stream rate clamp, Moonshot `cache_write_tokens`, the decision language model's content text, batch providers returning no result, ToolLoopAgent step timeouts during tools, Anthropic Skills stream uploads and citation media types, Prodia, Google, Vertex image, Alibaba, Open Responses and OpenAI decision media types, Topaz prompt warnings, Vercel sandbox paths, MCP SSE endpoint URLs, ByteDance and Cartesia request key order, Replicate prediction ID encoding, Gateway metadata pricing and video headers, Interactions options and stream edges follow TS.
- numbers beyond the double range (the central decoders read `1e400` as ±Inf like `JSON.parse`, every SDK serialization of provider values writes NaN and ±Inf as `null` like `JSON.stringify` through `jsonstr.Marshal`, and the zod-style validators reject them at `z.number()` / `z.json()` sites with the zod issue text); the known difference "JSON payloads with `__proto__`" is retired: provider responses, stream chunks, WebSocket events, tool-call inputs, generated objects, partial JSON and decision answers with a `__proto__` key or `constructor.prototype` fail with TS's JSONParseError, with a type-checked source guard; WorkflowAgent `OnAbort` gets the full step results (medium); `SplitMCPAppTools` reads a non-array visibility like TS; streaming models emit `stream-start` before a failed setup message; OpenAI Responses `""` reasoning options and fractional number options are sent as given; Deepgram and AssemblyAI upload `AudioBase64`; Cartesia realtime events are read leniently.
- raw-fetch requests (Cartesia, OpenAI and xAI realtime client secrets, the AssemblyAI poll, Topaz cancels, Prodia URL images) carry no runtime user-agent tag and return transport failures as is (medium); bodies TS reads with plain `response.json()` keep `__proto__` keys (shared `jsonexact.UnmarshalPlain`, with a source guard listing every such site); a forbidden-prototype payload gives one JSONParseError with TS's `SyntaxError:` cause text; zod-style issues come in JS key order; `Usage.Raw` keeps fractional counts across providers; JSON `null` realtime and streaming transcription messages fail like TS; OpenAI Responses tool calls follow TS `ongoingToolCalls` and the tool-name mapping; LangGraph HITL matching uses wire key order; provider metadata holding ±Inf is kept in tool results and rerank events.
- provider API requests TS sends through `postToApi` / `getFromApi` carry the runtime user-agent tag on every raw-client site (Bedrock, Anthropic batch results, Google Files and batch, Vertex Chirp, Gateway client secrets, Azure Speech and MAI images, BFL polls and downloads; medium) and Bedrock sends no `Accept`; a caller header that differs only in case from an SDK header replaces it (medium); MCP OAuth discovery defaults `MCP-Protocol-Version` to 2026-07-28 (medium); failed-response messages use the server reason phrase; realtime and streaming client frames keep the TS key order; values TS validates in memory and plain `JSON.parse` sites keep `__proto__` keys (MCP results, Vercel Sandbox, LangGraph events, provider metadata re-reads, caller tool args); harness stream parts reject ±Inf in JSON values and match nested keys exactly; Anthropic stream tool names follow TS.
- Step-end events carry the step. `OnStepFinishEvent`
  has `Content` and `Performance`, and `GenerateStepRequest` has `Messages`
  (additive fields), filled by `GenerateText`, `StreamText`, the legacy
  `ToolLoopAgent` and the harness from the recorded step; the end event's
  `Request.Messages` is the final step's. TS `onStepEnd` receives the
  `StepResult`, and `onEnd.request` is the final step's request. Set
  `Include.RequestMessages` to get the messages.
- A provider tool result streamed with only `IsError` set is a tool error in
  `StreamText` (UI `tool-output-error`, not in `ToolResults`), and streamed
  provider results carry the call's tool metadata.
- A model that returns no result or no stream (`(nil, nil)`) fails
  `ExperimentalDecide`, `GenerateText`, `StreamText`, `GenerateObject` and the
  legacy `ToolLoopAgent` loop with an error; they panicked.
- The UI message stream's `MessageMetadata` callback runs once per stream
  part, as TS does; the `start` part of a `StreamText` stream called it twice.
- The legacy `ToolLoopAgent` loop (`GenerateAgent`, `Execute`,
  `ExecuteWithMessages`) gives `OnStart` and `OnStepStartEvent` the call ID
  that its end event carries, and the call's operation, active tools, tool
  order, tool choice, timeout, reasoning, retries, headers and output, as TS
  generateText's start events do; they had no call ID.
- `BatchTextRequest.AllowSystemInMessages` (additive) lets a batch text
  request carry system messages in `Messages`, as TS `allowSystemInMessages`
  does; without it they are still rejected.
- `BatchTextRequest.Instructions` and `InstructionMessages` (additive) give a
  batch text request its instructions, as TS `TextBatchRequest` takes
  Prompt's `instructions` (a string or system messages with provider
  options). A batch request's prompt checks (prompt or messages,
  instructions, system messages without `AllowSystemInMessages`) run before
  its tools and settings are checked, as TS `startBatch` runs
  `standardizePrompt` first.
- The legacy `ToolLoopAgent` loop (`GenerateAgent`, `Execute`,
  `ExecuteWithMessages`, `WorkflowAgent.Generate`) calls
  `AgentConfig.OnStepError` when a step that started fails (the model call,
  the prompt, tool input callbacks, approvals or tool execution), with the
  step-start event and the error, as TS generateText's `onStepError`; it was
  never called. Its telemetry step end carries the model call's performance,
  as `GenerateText`'s does.
- `UIMessageStreamError` messages quote the part, tool call or approval ID
  as TS template literals do (`ID "a"b"`), without Go escaping.
- The legacy `ToolLoopAgent` loop (`GenerateAgent`, `Execute`,
  `ExecuteWithMessages`) returns an unauthenticated AI Gateway error wrapped
  with the message that says how to authenticate, as TS generateText
  rethrows `wrapGatewayError(error)`; the original error stays reachable
  with `errors.As`. Telemetry `onError` still gets the original error.
- `GenerateText` and `StreamText` start events (`OnStartEvent.Messages`)
  carry the standardized messages, so a `Prompt` string is reported as one
  user message, as TS `initialPrompt.messages`; they were empty for a
  `Prompt` call. `OnStartEvent.Prompt` is still set.
- The legacy `ToolLoopAgent` loop reports `InstructionMessages` as the
  instructions: when they are set, the start, step-start and model-call
  events have an empty `Instructions`, as `GenerateText` reports them (TS
  `instructions` is one value).
- The UI message state behind `OnEnd`/`OnStepEnd` and `ReadUIMessages`
  follows TS `processUIMessageStream` in three edge cases: a
  `tool-input-error` chunk's `title` is not applied, a data chunk with an
  empty `id` updates the data part with that id, and a `start` chunk's empty
  `messageId` is applied.
- The legacy `ToolLoopAgent` loop checks a response's deferred provider
  tool result against the step's prepared tools, not only the tools active
  in that step, as TS checks it against the call's `tools`: a
  `SupportsDeferredResults` provider tool left out of `ActiveTools` no longer
  fails the step with "Tool call <id> not found.", and the result gets the
  tool's metadata.
- Error messages that quote a name use TS template-literal quoting (`"a"b"`)
  instead of Go `%q` escaping: decision answer validation (`Question "<id>"
  ...`), `DecisionUnsupportedQuestionTypeError`, `CreateIDGenerator`'s
  separator error, `ExperimentalToolCallers` and tool search validation,
  `ExperimentalStreamSpeech`/`ExperimentalStreamTranscribe` for a model
  without streaming, and the WorkflowAgent missing provider result warning.
- UI message `source-url` and `source-document` chunks carry the source's
  own `providerMetadata` (for example Anthropic's `pageAge`), as TS does;
  only chunk-level metadata was forwarded.
- `toolbash` keeps its truncation notice past 2^31 output characters on
  32-bit builds.
- `GenerateText`'s end event reports the final step's response headers when
  the run ends on a tool-call step (it had none), and `ResponseHeaders`
  follows the final step.
- `GenerateText` accepts a deferred provider tool result whose tool
  `ActiveTools` leaves out of the step ("Tool call <id> not found." before),
  as TS checks the call's tools.
- `StreamText` no longer writes a step's response messages into a caller's
  message slice (a `PrepareStep` result with spare capacity).
- `GenerateObject`/`StreamObject` sent the response format type as
  `json_schema`/`json_object` instead of `json`, so many providers dropped
  JSON mode or the schema. (v0.5.3)
- Tool parameters built with `schema.NewSimpleJSONSchema` reached providers
  as `{}`.
- Streams were cut off by the default HTTP client's 60 s timeout, and slow
  non-streaming calls failed. The default client has no whole-request
  timeout; bound calls with a context. (v0.5.3)
- Retries apply to every provider, not only the AI Gateway, and 400/401
  errors are no longer retried. Provider errors carry the real HTTP status,
  headers and body. (v0.5.3)
- `StreamTextResult.Chunks()` and element streams no longer leak their
  goroutine when the consumer stops reading. (v0.5.3)
- `ToUIMessageStream` no longer blocks forever after a failed callback, and
  a panicking `OnError` or metadata callback fails the stream instead of
  crashing the process.
- `StreamText` with `Timeout.PerStep` keeps a stream-open error as is, and
  later steps retry the stream open. (v0.5.3)
- The SDK reports its own version in `User-Agent` and telemetry (v0.5.1 and
  v0.5.2 said 0.5.0).
- `StreamTextResult.NewStream()` returns an independent stream, so the UI
  message stream works after the full stream was consumed.
- `ToUIMessageStream` calls `OnEnd` once with a failed outcome holding the
  error when a `MessageMetadata` or `OnError` callback panics, as TS reports
  those failures.
- `StreamText` error parts for a failed prompt, step preparation or model
  call open carry the error itself; only `OnError` gets it through
  `wrapGatewayError`, also for a later step that fails to prepare.
- `ExperimentalDecide` telemetry end events carry every start field (state,
  questions, max retries, headers), as TS `{ ...startEvent, ...result }`,
  and `DecisionRefusalError` quotes question IDs as `JSON.stringify` (no
  `\u003c` or U+2028 escaping).
- A struct-tag schema (`schema.NewSimpleStructSchema`, `schema.NewStructSchema`) validates the decoded JSON value: `ObjectOutput`, `ElementOutput`, `ArrayOutput` and `GenerateObject` with a struct schema, and code-mode tools with a struct `Parameters`, always failed in v0.5.2 with `validator: (nil map[string]interface {})`.
- When one ctx drives `StreamText` and a UI helper, a cancellation no longer writes the abort chunk at random: once the helper ctx is cancelled nothing more is written.
- Google inline data, Interactions files and TTS audio decode unpadded and URL-safe base64 like TS `convertBase64ToUint8Array`.
- `CreateUIMessageStreamWithOptions` no longer panics ("WaitGroup is reused before previous Wait has returned") when a `writer.Merge` from another goroutine races the end of the last merged stream.
- `ChunksContext` with a cancelled ctx returns the chunk to the shared cursor instead of sending it.
- The telemetry integrations drop the embed and rerank span map entries on `OnError` / `OnAbort`, so a call without `OnEmbedEnd` / `OnRerankEnd` no longer leaks one entry per span.
- Perplexity embeddings: `DoEmbed` no longer panics on a response without embeddings.
- Perplexity decisions: an `image/` media type is sniffed from the data.
- The repair `InputSchema` callback returns the empty object schema for a tool whose schema value is nil (typed nil pointer, nil `Validator`, nil map) instead of panicking.
- Tool conversion (`providerutils/tool`, `schema.ParametersMap`, `schema.ApplyDefaults`) treats a typed nil or zero schema value (`(*schema.SimpleJSONSchema)(nil)`, `&schema.SimpleJSONSchema{}`) as no schema instead of panicking.
- Marshaling a nil or zero `*schema.SimpleJSONSchema`, `*schema.JSONSchemaValidator` or `*schema.OrderedSchema` (`json.Marshal`, `MarshalJSON`, `schema.MarshalSchema`) gives `{}` instead of panicking, and workflow `SerializeToolSet`, the tool converters and the Anthropic sanitizer treat such a value as no schema.
- A nil or zero `*schema.OrderedSchema` no longer panics in `Validate` / `Keys`.
- `ExperimentalStreamTranscribe` / `ExperimentalStreamTranslate` no longer panic when a failed call has no `Audio` stream.
- `StreamTextSingleConsumerResult.Usage` doc: it is the total usage, as `StreamTextResult.Usage`.
- Response messages' text parts no longer carry the content part's citations (TS `toResponseMessages`).
- A UI stream piped with `PipeUIMessageStreamToResponseWithInit` on the request ctx reports `isCancelled` on a client disconnect every time; Go's child-context cancellation order let StreamText's abort part through about once in 4,000 runs (`isAborted`).
- The harness deferred sandbox session forwards `Stat`, `ListDirectory` and `DeleteFile` (TS `delegateSandboxOperations`).
- Low-severity edge inputs: JS trim / regexp / lowercase / URLSearchParams / one-trailing-slash rules across core, providers, MCP and harness; Ajv u-mode patterns for serializable tools; `jsonorder.Parse` rejects trailing text like `JSON.parse`; `ExtractAPIErrorMessage` keeps the message as sent; the workflow tail index skips a Latin-1 0xA0; `ValidateUIMessages` drops `rawInput: null` from states without it; a panicking tool-end callback keeps live tool results; Decide accepts an `""` choice option and typed criteria; invalid tool calls take `Title` / `ToolMetadata` from the tool; fx checks the WHATWG pathname for Gateway model requests (V061 7).
- `InvalidArgumentError.Value` is set where TS passes `value` (object generation input, `maxOutputTokens` / `maxRetries` / `streamRetries` / `toolCallConcurrency`, batch requests and provider, data URLs, Output array bounds, `ValidateUIMessages`, tool search, tool callers, steering, Decide input, `ExtractReasoningMiddleware` delimiters, Embed dimensions and chunk size, WorkflowAgent options, bash and web fetch tool options); the Gateway default OIDC path reads the `ContextWithVercelOIDCToken` token before `VERCEL_OIDC_TOKEN`; MCP event subscriptions store the WHATWG href of the callback URL, reject null webhook fields and order the `events/subscribe` params like TS; Vertex MaaS foreign-origin image downloads are pinned by tests to the validated transport (TS acdccac63d); the OpenAI Responses parallel wrapper input is kept once (TS 22b8158276); the Moonshot schema normalizer visits array children once (TS c480f3f726).
- A nil map, typed nil pointer or empty secret passed per call (`ToolApproval`, `ExperimentalSandbox`, `RuntimeContext`, `ExperimentalToolApprovalSecret`, and the same in `PrepareCall` and `PrepareStep` results) no longer replaces the value of the agent or workflow agent. Clear approval rules on purpose with an empty non-nil map.
- A panic in a function you pass no longer ends the process: tool and step callbacks of `StreamText` (`Execute`, `DescriptionFunc`, `ValidateInput`, `OnInputAvailable`, `ToModelOutput`, `StopWhen` conditions, input refiners, `ExperimentalDownload`), UI stream helper callbacks, WebSocket audio and text sources of the streaming speech and transcription models, MCP transport callbacks, `bridge.Channel` and forwarder callbacks, harness lifecycle callbacks and `OnLog`, `langchain` and `llamaindex` stream callbacks, the Gateway `APIKeyFunc` and `OIDCTokenFunc`, the terminal key reader and `WorkflowChatTransport` callbacks. The panic is reported through the error path of the call (error, log line or error section). `runtime.Goexit` in the same code is reported the same way where the migration guide lists it, including UI message stream callbacks, the `langchain` and `llamaindex` stream callbacks, ACP adapter callbacks, the `pkg/tui` stream and key reader and the WebSocket stream sources. A WebSocket stream's `Next` returns the fault of the stream's goroutine, never a clean end first.
- `runtime.Goexit` in a tool or callback of `StreamText` fails the stream with an error instead of finishing it as an empty success.
- A panicking tool no longer ends the process when parallel tool calls run (`GenerateText`, `agent.Agent`, `workflow.WorkflowAgent`, workflow resume): the first panic is re-raised on the calling goroutine after the workers return; `StreamText` reports it as the stream's error.
- An error ends the batch results streams (`BatchResultsStream`, OpenAI, Bedrock, Hugging Face, Perplexity and xAI): a failed item no longer lets the caller go on, and later files are not served. After `Cancel` the audio and speech-text helpers return `io.EOF` even when chunks are buffered; after `Close` the Bedrock and Hugging Face streams serve no queued chunks; `bridge.Channel.Open` after `BeginClose` fails; a WebSocket frame cut by a dropped connection is an error instead of a short message.
- A struct or array value held by an interface, and a struct whose only field is an embedded pointer, are now containers for the shared-value budget: a doubling ladder of such values is rejected after bounded work instead of expanding to 2^k values (canonical writers, `CountJSON`, `SerializableConfig`, the ACP settings check and cloner). A large container met twice before the probe is a re-entry, and a last string or map key that pushes the work past the budget is reported before it is written.
- Values that share containers are bounded in more places: clones and merges copy a container held from many places once after the first 65,536 visits, converting caller messages to UI messages fails with `messages are too large once their shared values are expanded`, and code mode host tool output fails with `CODE_MODE_SERIALIZATION_ERROR`. Plain values are unchanged.
- Tool result normalisation gives up (as for a value that contains itself) and an ordered schema returns `jsonstr.ErrSharedValueTooLarge` when the JSON form would repeat shared containers past 2^22 units; v0.5.x ran out of memory.
- Typed provider options that cannot be encoded fail the call with an `ArgumentError` in provider-routed tools, in `PrepareStep` results and in `DefaultSettingsMiddleware` (they were read as no options). A typed nil `Model`, `RuntimeContext` or `ExperimentalSandbox` in a `PrepareStep` result keeps the step's own value.
- Telemetry attribute walks (`ai.usage.*`, `gen_ai.usage.*`, `ai.settings.context.*`) stop after 65,536 values and add a `<prefix>.truncated` attribute set to true.
- A panic or `runtime.Goexit` in a model stream, transport, connection, credential function, host tool validator, MCP hook, `Close`, `Output` or `schema.Schema` that you implement, on a goroutine the SDK started, fails the call, stream or response with an error. It ended the process (a `Goexit` left the call blocked or finished it empty) in `StreamText` with a cancellable context, `EmbedMany`, `GenerateImage`, `GenerateVideo`, `CreateDownload`, `ToTextStream`, `NewStreamTextResultFromParts`, the speech and transcription streams, `RepairToolCall`, the UI stream helpers, the MCP client and its webhook handler, code mode host tools and the realtime session. The same holds for a caller-implemented `bridge.Conn`, a harness `Emit` callback (a panic in the `Emit` of the claudecode, codex, deepagents, acp and opencode adapters was dropped without a message and is now reported through `OnBridgeError` or a debug event), the fx host tool, turn and model stream pump callbacks, a host tool's `ToModelOutput`, the `Body.Close` of the response of `fx.Settings.HTTPClient` and the `TraceTreeReporter` writer.
- `StreamTextResult.Chunks()` and `Stream()` no longer carry the `stream-start`, `response-metadata`, `ai.stream.firstChunk` and `ai.stream.finish` markers; `OnChunk` still receives them. The text stream response body ends with the stream's error. `WorkflowRunMultiplexer` live readers get every event in order. `DefaultSettingsMiddleware` results share no top-level map with the settings.
- Downloads judge an IPv6 address that embeds an IPv4 address (6to4, Teredo, ISATAP, NAT64, mapped and compatible forms) by that address and block a private, loopback or link-local one. A whitespace-only `ExperimentalToolApprovalSecret` fails the call at its start. `StepResult.ToolResults` holds no entry for an invalid or unknown tool call.

### Providers

- The Vertex Gemini image model infers a URL input image's media type from
  the URL path: a query string or fragment after the extension
  (`y.png?sig=1`, `gs://b/y.webp#v`) no longer falls back to `image/jpeg`.
  A caller-supplied full media type still wins.
- A failed Vertex Gemini image call's `ProviderError.Provider` is
  `google.vertex.image`, the image model's provider (it said
  `google.vertex.chat`), as TS builds the image model's inner language model
  with the image model's provider.
- `google.Config` and `googlevertex.Config` take a `GenerateID` (TS
  `generateId` provider setting). It reaches the chat, Vertex image and
  Interactions models, which use it for tool calls without an id, sources
  and processing steps, and to the Google batch, which names the batch
  `ai-sdk-batch-<id>`; before, only `InteractionsConfig.GenerateID` could
  set it.
- Gemini, Google and Vertex `doGenerate` and batch results no longer fail
  on a stray `error` key (TS `responseSchema`).
- Gemini, Google and Vertex: a long-decode response continued over several
  requests reports the last request's body as `RawResponse`, not one with
  the usage summed across requests.
- AI Gateway: the language model speaks the V4 wire protocol; V4 responses
  failed to decode.
- Bedrock Anthropic (InvokeModel) streaming returned no content. Bedrock
  SigV4 signs model IDs containing `:` correctly (v0.5.3), and Bedrock Mantle
  is signed as `bedrock-mantle` (v0.5.3).
- Anthropic: `contextManagement` edits are sent with the API's snake_case
  names, and function tool schemas are sent untouched. `Generate` no longer
  puts text before thinking in `Content`, which broke the next turn with
  thinking enabled (v0.5.3).
- OpenAI chat streaming returns usage. (v0.5.3)
- OpenAI-compatible chat: file parts with only `FileData` produced empty
  image URLs. (v0.5.3)
- Alibaba and Moonshot dropped non-streaming tool-call arguments. (v0.5.3)
- Cohere called the wrong endpoints for embed and rerank. (v0.5.3)
- Gemini: parallel calls to one function no longer share an ID. (v0.5.3)
- `DoEmbed` no longer panics on a 2xx response with no embeddings (Cohere,
  Fireworks, Mistral, Ollama, Together, Voyage). (v0.5.3)
- Stability no longer panics on nil options, and the Replicate language model
  no longer panics on nil options (v0.5.3).
- Bedrock picks up rotated AWS credentials without a restart.
- Perplexity decodes fractional token counts, and its embedding model
  validates `dimensions` and `encodingFormat` like TS.
- Open Responses `Generate` returns a text part (with the item ID) for a
  refusal content part, as TS does.
- Google batch: an empty `metadata.state` stays pending, and the inline
  versus file-upload size check counts the whole creation body like TS.
- Gemini: a part with only a `thoughtSignature` no longer attaches it to the
  previous content, and a function call without a name is dropped.
- Google and Vertex requests always carry `generationConfig` (`{}` when
  nothing is set), as TS does.
- Google and Vertex `Generate` keeps tool calls and code execution parts
  that the API flags `thought: true`; they were dropped.
- Google and Vertex `providerMetadata.serviceTier` comes only from
  `usageMetadata.serviceTier`, as in TS; a top-level `serviceTier` in the
  response body no longer fills it.
- Gemini, Google and Vertex response parts keep only the fields of the first
  TS part shape they match: in `Generate` a part with a function call (or a
  valid `toolCall`) and text is only the call, as in the stream, and a
  `toolCall`/`toolResponse` without a string `id` or an `inlineData` without
  `mimeType` and `data` is dropped. With `IncludeRawChunks`, a failed
  long-decode continuation emits an empty raw chunk before its error.
- Open Responses ignores a stream payload that is valid JSON but not an
  object, and a `null` payload errors the stream, as TS. An xAI Responses
  stream without usage reports explicit zeros (`cacheWrite` 0), as its
  `Generate`.
- Anthropic streams map pre-populated `message_start` `tool_use` names through
  the provider tool-name map. Gemini treats a `functionCall` with `name: ""`
  as a call (new `FunctionCall.NameSet`) and, in `Generate`, a thought part
  with code execution as code execution. Google interactions decode a known
  event whose payload fails its shape loosely instead of failing the frame,
  keep empty step names and ignore `service_tier` on `interaction.created`.
  Bedrock clears the raw finish reason on a stream error and keeps an empty
  `redactedContent` and an empty `toolUse.name` in `Generate`.
- Anthropic streams keep `contextManagement` stream-wide, as TS: a later
  message's finish without its own `context_management` reports the earlier
  value (the Go-only `usage.context_management` fallback stays). The stream's
  raw `message_delta` usage drops unknown keys in `iterations` and
  `output_tokens_details`, as `Generate` does. Bedrock streams treat a
  `toolUse` delta without a string `input` as a `reasoningContent` delta;
  without tools, the prompt is filtered only when it holds tool calls or
  results (including legacy `Message.ToolCalls`), so empty messages are no
  longer dropped otherwise; an empty `additionalModelRequestFields` option is
  sent as `{}`. Google interactions compaction drops the results of inline
  tool-call parts, a thought summary item without a string `text` is skipped,
  and an image tool-result file with text data is dropped with TS's warning.
- Google interactions pick a file part's block kind from the exact
  top-level media type, as TS `getTopLevelMediaType`: `images/png` or
  `applications/json` is dropped with the unsupported-media-type warning
  instead of being sent as an image or document. Bedrock tools see the
  reasoning budget after resolution, so a disabled `reasoningConfig` with
  `budgetTokens` under a portable `Reasoning` level no longer sends Anthropic
  tool fields and betas for an application inference profile. An Anthropic
  stream whose first part is an unparsable or schema-invalid frame fails
  `DoStream` with TS's plain "Expected a normalized Anthropic stream error"
  (not a status-500 `*ProviderError`); it unwraps to the frame's
  `*JSONParseError` or `*ValidationError`.
- Google and Vertex Gemini image models send a caller's empty
  `imageConfig: {}` as `generationConfig.imageConfig: {}`, as TS
  (`userImageConfig != null`); it was dropped.
- Google streams: server tool results carry `ToolResult.ProviderMetadata` (`serverToolCallId`, `serverToolType`), as the stream content and UI tool-output parts read it.
- ElevenLabs timestamped speech and music responses report the response JSON as `Response.Body` (TS rawValue).
- Google files upload no longer panics when the `x-goog-upload-url` header does not parse as a URL (the ignored `http.NewRequest` error left a nil request; now the TS fetch error `Failed to parse URL from <url>`); the init and poll requests check their errors too (high).
- a Perplexity 2xx body that fails the response schema no longer crashes the process (the error was its own cause, so `Error()` recursed); Gemini and Anthropic `RawResponse` carry every key the API sent; Deepgram and AssemblyAI response timestamps are taken before the request, as TS; TypeSafe API errors carry `Data` and the HTTP cause.
- Message, content-part and tool-call provider options and metadata that cannot be encoded as JSON fail the call with an argument error and zero requests on every provider (they were dropped or replaced by a default, for example Bedrock `cachePoint`). Func and chan members are still left out.
- A bare func or chan, a NaN, a cycle or a failing `MarshalJSON` in `providerOptions` is an `InvalidArgumentError` with zero requests on Prodia, Fish Audio, Open Responses, Cartesia, Deepgram, AssemblyAI, Rev.ai, xAI Responses and OpenAI image (the whole options value was dropped). Options whose JSON form repeats shared values more than 2^22 times fail with a "too large" argument error instead of hanging.
- Provider options of the wrong type or with an unknown enum value fail the call where TS rejects them (checked against 44 providers and 95 TS option schemas); they were ignored. Details per provider group are in the migration guide.
- Cerebras forwards the options `serviceTier`, `reasoningFormat`, `promptCacheKey`, `parallelToolCalls`, `logprobs`, `topLogprobs`, `reasoningEffort`, `user`, `logitBias` and `prediction` as given, as TS does, instead of dropping a value of an unexpected type.
- ByteDance and KlingAI video: an input reference or last frame whose `Type` is neither `url` nor `file` fails the call instead of being skipped.
- LMNT speech options of the wrong type fail the call with `invalid lmnt provider options` instead of being ignored.
- Alibaba chat: the deprecated option spellings take the type check of the camelCase option, and a file part the model cannot take fails the call with the legacy `cacheControl` option too.
- OpenAI and Azure image: `providerOptions.openai.size` of another type than string fails the call instead of being ignored.
- Gemini image: `googleSearch` of a wrong type was turned into a `google_search` tool with default arguments; it is now validated and a wrong value is an `InvalidArgumentError`.
- Anthropic: `contextManagement` without `edits` is rejected; the request used to go out without context management.
- Google speech and Vertex Chirp transcription options: `null` for an optional member is rejected, as TS `.optional()` does; it was read as absent.
- OpenAI embedding: a fractional `dimensions` option is sent as given.
- OpenAI Live: `BuildSessionConfigForIntent` returns the error for a session configuration Live rejects instead of `(nil, nil)`.
- OpenAI and xAI realtime: a func or chan member of the session provider options is left out instead of failing the session frame.
- Alibaba, Moonshot and Cohere: a tool call with cut-off arguments has nil `Arguments`, with the text in `RawArguments` (it was an empty map).
- Ollama: a tool call without a name fails the response.
- `Close` of a background Google interaction stream returns within 10 seconds even when the cancel request hangs.
- Provider options that repeat shared values past the work limit or cannot be encoded fail the call before any request on Cohere, Perplexity, Mistral, Bedrock, Anthropic, Google, Google Vertex, BFL, OpenAI, Groq, MiniMax, LMNT, HeyGen, Tencent, DeepSeek and the AI Gateway (they were read as absent). New helpers: `providerutils.NormalizeOptionsJSONChecked` and `providerutils.CheckMessageOptionsEncodable`. `types.ToolApprovalRequestContent` and `ToolApprovalResponseContent` `MarshalJSON` return an error for tool call metadata that cannot be encoded.
- `provider.SerializableConfig` also judges field, tag and key names by their words: `sessionID`, `connectionString`, `dsn`, `databaseURL`, `webhookURL`, `pat`, `salt`, `pin`, `privKey` and similar are dropped; counts, limits and file names (`maxTokens`, `sortKey`, `apiKeyEnvVar`) stay.
- `providerOptions.cartesia.volume` of a func or chan type is left out like other options instead of failing the call. The OpenAI-compatible chat decoder (GMI Cloud, Together, Fireworks, Vertex xAI, Ollama, Z.AI) leaves `ToolCall.Arguments` nil for cut-off argument text. Azure, Fireworks and Together embedding calls send a fractional `dimensions` as given.
- `websocket.Session.Next` after the consumer's own `Close` always returns an error instead of one more element.

### Workflow, MCP, code mode and harness

- `workflow.ValidateSerializableToolInput`, the ACP profile credential check, MCP header bindings, the Perplexity decision image count and the Anthropic schema checks visit a shared map, slice or pointer once; the validator took time exponential in the depth of a Go value that shares containers by many paths. A value is rejected only when the walk meets an already-visited container again and has written more than 4,194,304 units (2^22) inside such containers (a unit is a value plus one per 64 bytes of text; 16 in `SerializableConfig`); plain trees of any size and ordinary sharing are accepted as in v0.5 (see [known differences](../docs/08-migration-guides/known-differences.mdx#values-that-share-containers)).
- A panicking `MarshalJSON` is an error, not a crash, in `ai.ValidateUIMessages`, MCP tool input schemas, `CreateMCPTools`, MCP event subscription arguments, `policy.OPAPolicy` input, telemetry runtime context and tool records, and code-mode interrupt values.
- xAI streaming transcription returns the caller's cancellation cause when the audio read is cancelled.
- `CreateACP` deep-copies nested settings, copying slices that share one backing array once; `WorkflowAgent` resumes approved calls of tools whose approval is a function literal; a panicking MCP `ValidateAuthorizationServerURL` or TUI `ReadToolApproval` fails closed; opencode accepts a compaction right after a turn's `Done`; fx parallel edits that create files in one new directory no longer fail.
- Codex, Deep Agents and OpenCode turns remove every listener when a replayed `finish` / `error` settles the turn while its listeners register; Deep Agents no longer delivered the next turn's error to the settled turn.
- `workflow.ToUIMessageChunk` forwards a source's own `providerMetadata`
  and always writes a document source's `title` (required by the UI message
  schema), as TS does.
- `WorkflowChatTransport`: a reconnect stream that fails after its `finish`
  chunk (a malformed frame or a read error) counts as a consecutive error, as
  TS's catch does, so reaching `MaxConsecutiveErrors` still fails the
  reconnect.
- `WorkflowChatTransport` and `WorkflowRunMultiplexer` return a missing
  `x-workflow-run-id` header or an `OnChatSendMessage` error at once instead
  of reading the rest of the run's stream first (TS throws). The multiplexer
  puts at most 4 KiB of a failed response's body into its error.
- fx `glob`: the pattern compile (brace expansion and minimatch's
  preprocessing) stops when the tool call's context ends, returning the
  context's error; a pattern such as `{a,b}` repeated 17 times took tens of
  seconds of CPU regardless. Results are unchanged.
- fx `glob` with no files found returns `[]` without compiling the pattern,
  as TS (which compiles it per file in `path.matchesGlob`), so a too long
  pattern no longer fails an empty search.
- ACP mapping and authentication settings were serialized with Go field
  names and never took effect. (v0.5.3)
- A malformed ACP `askUserQuestions` tool result no longer crashes the host,
  and a turn that settled early no longer blocks the session. (v0.5.3)
- Code mode stripper: `!!x` lost one `!`. (v0.5.3)
- Code mode counts real sandbox thread CPU time on Linux, macOS and Windows.
- MCP `HTTPTransport` works again after `Close` then `Connect`.
- MCP `SSETransport`: a closed stream's reader no longer disturbs the stream
  of a later `Connect`, and a `Connect` interrupted by `Close` returns an
  error instead of hanging. `HTTPTransport.Close` closes stream bodies, so a
  custom `SSEClient` body that ignores the request context cannot hang it.
- MCP `HTTPTransport.Close` called from `OnError`, `OnSessionIDChange` or
  `OnSessionExpired` no longer deadlocks (v0.5.x too). `SSETransport.Send`
  reports token-load, encoding and OAuth refresh failures through
  `OnError`, and both transports' `Send` with an already-canceled context
  returns `ctx.Err()` itself, as TS `throwIfAborted` does.
- MCP `SSETransport.Close` during `Connect`'s GET aborts it, and `Connect`
  returns the transport-closed error. A second `Connect` in flight
  supersedes the first. A failed SSE connect request is reported through
  `OnError`, as in TS. `HTTPTransport.Connect` interrupted by `Close` returns
  `MCP HTTP Transport Error: Transport closed while starting` and leaves the
  transport closed. A `Connect` that starts while `HTTPTransport.Close` is
  still tearing down stays connected; before, the `Close` could mark it
  disconnected after it returned while its inbound SSE GET kept running.
  (v0.5.3)
- MCP `HTTPTransport` delivers no message and reports no error from an SSE
  stream after `Close` (including a `Close` from `OnError`) or a caller
  abort. `Close` no longer cancels, or waits for, an OAuth authorization
  that the inbound SSE GET started after a 401; its failure is reported with
  its own error, as in TS.
- `WorkflowAgent.Generate`/`Stream` keep the positional prompt when the
  options struct has an empty `Prompt`. (v0.5.3)
- Google and Vertex Interactions background streams stop after 3 empty
  reconnects instead of reconnecting forever. (v0.5.3)
- fx on libfx rejects `MemoryLimitBytes` above 4 GiB at `CreateFx` instead
  of crashing on the first turn.
- fx `bash` validates its `timeout` like Node `AbortSignal.timeout` (an
  integer number of milliseconds up to 4294967295) instead of overflowing
  for a huge value.
- Harness date parsing reads a local time skipped by a daylight-saving
  change with the offset before the change, as V8 does. Like Node, it also
  stops at a NUL character, reads U+2028/U+2029 as word characters, and
  accepts a UTC offset of up to 2^31-1 seconds.
- fx `glob` parses character classes like minimatch: an out-of-order range
  such as `[z-a]` matches nothing instead of failing the tool, `[a-a]` is
  the literal `a`, and `[[:print:]]` is no longer negated.
- The harness file reporter writes TS's record shapes: usage detail
  objects, an empty `modelId`, the prompt text as a string message, and a
  runtime tool error's value.
- MCP `NewHTTPTransport` no longer modifies the `HTTPClient` you pass
  (v0.5.2 set its `Timeout` and `CheckRedirect` in place, changing every
  other use of a shared client such as `http.DefaultClient`); it uses a
  copy with the MCP redirect policy and timeout.
- MCP `HTTPTransport` reports no read error from a POST event stream after
  `Close`, and ignores an inbound GET's `mcp-session-id` once the protocol
  is 2026-07-28, as TS.
- MCP `NewSSETransport` no longer modifies the `HTTPClient` you pass either
  (v0.5.2 set its `Timeout` and `CheckRedirect` in place); it uses a copy.
- MCP `HTTPTransport` and `SSETransport` with an `AuthProvider`: a request
  waiting on the shared OAuth recovery no longer fails with another
  request's cancellation; it runs the flow again, as TS `authorizeOnce` is
  tied to no request's signal. An inbound SSE reconnect resumes from the
  last event id seen when its backoff timer fires.
- MCP `SSETransport`: a 401 whose token re-read fails returns the
  `AuthProvider`'s `Tokens` error instead of running the OAuth flow, as TS.
  The shared OAuth flow and the `OAuthConfig` token refresh are released
  when a provider callback or `RefreshTokenFunc` panics, so later requests
  no longer hang on them.

---
- a HarnessAgent `ai.ObjectOutput` with a struct or `*schema.OrderedSchema` schema forwards the schema to the adapters again (every adapter had failed structured output after an earlier v0.6 change); harness tool model output errors and image detection follow TS `normalizeHarnessToolModelOutput`; `HARNESS_DEBUG_LEVEL` is used as given.
- `StdioTransport.Receive` with several concurrent waiters wakes all of them on `Close` or when the server exits.
- opencode: a cancelled, failed or interrupted turn is always finished; after an error frame the next prompt or compaction waits up to `DefaultOwedFinishGrace` (1 second) for the bridge's `finish` frame, so an immediate retry gets a real turn; a prompt started from inside the `Emit` callback of the last part no longer deadlocks; a failed `DoStop` kills the bridge and closes the channel; a start frame that cannot be sent no longer wedges the session.
- Killing a Vercel sandbox command no longer leaves `Wait` blocked on a held log stream: the stream is cancelled 5 seconds after a successful `Kill`.
- codex and deepagents: the late `finish` frame of a turn that ended with an error no longer ends the next turn empty.
- `CreateACP` deep-copies the built-in tools (`Settings.BuiltinTools`) like its other caller-owned settings and copies a settings slice window by its length, not by the capacity of the caller's array; a start whose `ClientCapabilities` repeats shared containers fails with the "too large" error instead of hanging in the bridge-environment encoder.
- A harness step's `OnStepEnd` no longer carries the data of the previous step after the 10 second step timeout: a late step result for another response ID is dropped.
- ACP: a cancelled turn settles the caller with the cancellation cause at once, closes an open text or reasoning block and drops the later parts, including `finish`; the next prompt waits for the bridge's `finish`, its exit or `abortedTurnGrace` (10 seconds).
- `harnessutil.Subscriptions.UnsubscribeAll` runs every unsubscribe even when one panics, then raises the first panic.
- The fx guard scripts start with `set +u`, so `SHELLOPTS=nounset` does not change how the guard behaves on bash 3.2.


## Known differences from TS

Most remaining differences come from Go zero values, which cannot always
express "unset" the way TS `undefined` does, and from Go maps, which have no
insertion order. The full list is in
[`docs/08-migration-guides/known-differences.mdx`](../docs/08-migration-guides/known-differences.mdx).
Notable ones:

- An empty API-key environment variable counts as missing
  (`LoadAPIKeyError`); TS sends the empty key.
- An address in the NAT64 local-use prefix `64:ff9b:1::/48` is blocked in
  downloads when any RFC 6052 reading (/48, /56, /64, /96) is a blocked IPv4
  address; a public address whose other reading is blocked is refused too.
- The Replicate language model warns `unsupported` `tools` / `toolChoice`.
- A func or channel member of provider options is left out, where TS zod
  rejects a function under a key its schema types; in tool inputs, tool
  results and message content it fails the call before any request.
- ACP `customExtensionMethods` names are validated before the bridge starts,
  duplicates and names that fold to a built-in method included (TS accepts
  any string).
- The fx libfx runtime guards auto-approved writes against a symlink swap;
  TS harness-fx does not. The ACP bridge adapters keep the window, as TS.
- An aborted `WorkflowAgent` returns the cause from `Err()` (TS rejects the
  `stream()` promise); read through a wrapper that hides its chunk buffer,
  its UI stream ends with `abort`.
- A panicking approval or policy function, or one that ends its goroutine
  (`runtime.Goexit`) outside code mode and the agent `ToolApprover`, denies
  the tool call (TS rejects with the thrown error).
- Values that share containers by many paths: clones and merges still copy
  every path, as in v0.5; validators, canonical encoders, the ACP settings
  check, `SerializableConfig` and the MFJS normalizer fail closed past one
  budget of 2^22 units. A rejected value costs up to about 1.7 GB in
  `SerializableConfig` before it is rejected. Overlapping windows of one
  array are written in full (their JSON grows with the square of the
  length), as in v0.5.
- Telemetry redacts credential header values (TS records them).
- `policy.Shadow`, `policy.WrapMCPTools` and `harness.ToolApprovalConfiguration`
  deny an unknown approval status (TS: not applicable).
- The fx guarded-write approval request carries no reason text, as in TS.
- Several empty-string options and IDs are treated as absent (for example
  an empty xAI `pagination_token` or an empty OpenAI Responses
  `encrypted_content`).
- Where TS keeps insertion order, Go uses sorted order: query parameters,
  `Decide` failures (unless `QuestionOrder` is set), harness tool lists and
  some warnings.
- On platforms other than Linux, macOS and Windows the code mode default worker cap
  is 32 with no memory reservation.
- Media downloads fail with `DownloadError` where TS throws `APICallError`,
  except the BFL, Luma and fal generated-media downloads.
- `ProviderError.Error()` text differs from the TS `APICallError` message.
- Some Go extensions from v0.5.x are kept: Open Responses forwards options
  TS strips (and keeps the function-call `namespace` key in tool-call
  provider metadata), DeepSeek/Moonshot/Z.AI read `openaiCompatible` options (Groq no longer does, see the migration guide), and
  Mistral accepts a call-level `Language`.
- Streaming speech "closed before completion" errors omit the WebSocket
  close code and reason.
- `StreamText` returns an invalid `Instructions` value synchronously, as its
  other validation errors; TS reports it from the stream. `WorkflowAgent`
  streams reject `MaxTokens` below 1, which the TS WorkflowAgent stream
  path does not check.
- When a `StreamObject` stream itself fails (`Next()` returns an error), Go
  still runs the end callbacks and ends telemetry; TS skips them.
- When a `StreamObject` stream ends without a finish part, Go still parses
  the object; TS reports no object and leaves `object` unsettled.
- Google batch `Cursor` and `WebhookURL`, and the response `nextPageToken`,
  treat `""` as absent; Perplexity usage counts such as `12.5` are truncated.
- After a read error on its stream, MCP `SSETransport` is disconnected and
  `Send` fails with "Not connected"; TS stays connected, but replies over the
  dead stream never arrive.
- A `StreamText` tool whose `ContextSchema` rejects its tool context ends the
  run with the `ValidationError` (no `finish-step`, `finish` or `OnEnd`;
  `OnError` once), as `GenerateText` and the agents fail the call. TS
  enqueues an `error` part and finishes the run.
- When the source stream of `ToUIMessageStream` fails (not an abort), Go
  writes one standard `error` chunk (masked text unless `OnError` says
  otherwise), ends the stream cleanly and returns the error; TS errors the
  stream and writes no `error` chunk. Same API and chunk protocol as TS, and
  `useChat` shows the error text. Caveat: client logic that reacts to a
  dropped connection (for example reconnect-on-network-error) sees a clean
  end with an `error` chunk instead (v0.5.x behavior). The SSE helpers then end without `data: [DONE]` and return the error, as TS.
- A `WorkflowAgent.Stream` run cancelled mid-stream ends its
  `ai.workflowAgent.stream` root with `OnAbort`; TS reports a thrown abort to
  the root `onError` and leaves the root open for an abort its iterator
  returns. Go fires the root telemetry `OnError`/`OnEnd` after the user
  `OnError`/`OnEnd`; TS interleaves them.
- **ToUIMessageStream on a raw provider stream** is framed (start,
  finish-step, finish, incomplete-stream error); start-led sources map one to
  one as in TS.
- `RuntimeContext` stays nil when the caller sets none; TS defaults it to
  `{}`.
- **Abort keeps the parts produced before it**: the full and UI streams keep the aborted step's parts up to the abort part; TS drops parts still queued in its pipeline.
- **Tool call input keeps undeclared keys**: Go strips undeclared keys only for the audited flat Anthropic provider tools; other provider tools keep them and user tools keep them, as TS `jsonSchema()` tools.
- **Reasoning lists hold reasoning text only**: reasoning file parts are returned by `StepResult.ReasoningFiles()` and are in `Content` (TS includes them in `reasoning`).
- **WorkflowAgent root telemetry end**: the `ai.workflowAgent.stream` root gets end attributes and ends; both TS OTel integrations throw while building them (no `finalStep` on the root end event).
- **ConsumeStream returns the error**: `StreamTextResult.ConsumeStream()` returns the stream error; TS `consumeStream()` swallows it.
- **Merged UI message stream order**: chunks of merged UI stream sources interleave by goroutine scheduling, each source in order; TS follows its microtask queue.
- **Message metadata merge with non-object values**: UI message metadata followed by a string or array (or a non-object followed by any value) is replaced; TS `mergeObjects` merges the value's index keys into a copy of the existing value. A number or boolean after an object keeps the object, as TS.
- **Anthropic batch results of id-named provider tools across processes**: `ExperimentalBatch` restores the `Name` of a provider tool that keeps its constructor id (`anthropic.bash_20250124`) only when the results are read through the Provider that started the batch; results read by another Provider value or process report the wire name (`bash`). Name the tool after its wire name to get the same name everywhere.
- **UI message stream end event finish reason**: the `OnEnd`/`OnFinish` event of `CreateUIMessageStreamWithOptions` reports the last finish chunk's `finishReason` as written (normally a `string`) or `nil`, and `ToUIMessageStream` a `types.FinishReason` (`""` when unset), the v0.5 shapes; TS reports the chunk's string or `undefined` in both.
- **StreamText reads the provider stream without a reader**: the model call runs until the `StreamText` ctx ends, also after a client disconnect or after a `ConsumeSSEStream` callback returns, as in v0.5; a TS stream nobody reads stalls under backpressure. Pass `r.Context()` or use `StreamTextLowMemory`.
- **Invalid tool call input that is not a JSON object**: the raw text is kept in `ToolCall.RawArguments` / `ToolCallContent.Input` only (`Arguments`, `ToolResult.Input`, `ToolErrorContent.Input` are maps), JSON that is not an object is invalid also without `Parameters`, and validator / parser messages are Go's.
- **Struct-tag schemas: Go-only choices**: floats are a bare `number`, `time.Time` has no Z-only `pattern`, `[]byte` has no base64 keywords, a described recursive reference is `allOf` inline, pointer slice elements are not nullable, and `dive` rules and alternatives are left out (-83).
- **Tool output JSON key order in replayed prompts**: serialized tool output JSON keeps Go map key order (three openresponses TS replays skipped).
- **Embedding usage across EmbedMany batches**: when a call or batch sent no usage, `Usage.Tokens` is the sum of the reported batches (0 when none), as v0.5.2, and the telemetry attribute is dropped; TS returns NaN.
- **Legacy telemetry tool spans on error**: Go's legacy `OnError` ends still-open tool spans with the error status; TS never ends them.
- **URL parsing: three IDNA edge cases**: Go's WHATWG URL serializer differs from Node on three classes of `xn--` labels (`xn---xii`, a doubly prefixed label, Arabic Extended-B Bidi).
- **Typed URL fields**: a Go URL field that does not parse fails with `Invalid URL`; TS treats such a plain string as base64 data.
- **Prompt file download errors**: the default prompt-file downloader keeps the v0.5 `SSRFError` texts and its up-front DNS check; TS reports `DownloadError` texts.
- **TS test replays skipped: harness limits**: eight TS cases are skipped for harness limits or Go idiom (azure-keyed OpenAI Responses case, `openai.chat` hint text, chat.ts replay start, a call-site spy, channel errors, provider signal after step end).
- **Input checks TS removed in ai@7.0.155**: Go keeps the input checks TS removed in ai@7.0.155, with their v0.5 texts.
- **Durable workflow telemetry**: Durable workflow telemetry: only the operation-name mapping is ported.
- **ACP callbacks checked at session start**: ACP `IsMcpToolCall` / `ResolveHostToolCall` are checked when the session starts, not in `CreateACP`.
- **Vercel policy inspection source**: Vercel policy inspection reads the last session response instead of `listSessions()`.
- **SSE chunk-boundary artifacts**: SSE parsing ignores chunk boundaries where eventsource-parser does not.
- **UI streams close open blocks at a step's finish**: ToUIMessageStream synthesizes text-end / reasoning-end for blocks still open at finish-step.
- **Google videoMetadata validation errors**: An invalid Google `videoMetadata` is a ValidationError, not a raw ZodError.
- **Deferred sandbox optional operations**: A deferred harness sandbox session always has Stat / ListDirectory / DeleteFile and reports ErrUnsupported when the sandbox lacks them.
- **TS test replays skipped: recorded at ai@7.0.162**: harness limits (class functions, async auth tokens, random ids, a cancelled empty stream, deep-argument truncation).
- **ReadUIMessages after a terminating error**: `ReadUIMessages` with `TerminateOnError` calls `OnError` once and stops reading.
- **Live tool results and telemetry order**: StreamText streams a tool result after the user tool-end callback and before the telemetry tool end.
- **WebSocket handshake headers with an empty value**: WebSocket handshakes do not send a header whose value is `""`.
- **Speech translation `TargetLanguage: ""`**: An empty speech translation `TargetLanguage` counts as missing.
- **Serializable tool patterns RE2 cannot compile**: A serializable tool `pattern` with lookaround or a backreference is skipped (RE2).
- **Tool call metadata from custom providers**: A valid tool call keeps a custom provider's `ToolMetadata` / `Title` (v0.5 behavior).
- **Files results: empty filename on the result struct**: File results: an empty returned `filename` reads as absent on the `Filename` field; the metadata map keeps it.
- **MCP OAuth client authentication parameters**: MCP OAuth: extra `AddClientAuthentication` form parameters are sent in key order.
- **ElevenLabs stream audio format rate**: ElevenLabs: a fractional native output-format rate has no `Rate` (`*int`).
- **Sandbox text: lone surrogates and an empty encoding**: Sandbox text: a UTF-16 lone surrogate reads as U+FFFD and `Encoding: ""` is utf-8.
- **AI Gateway OIDC token refresh**: AI Gateway: OIDC refresh is opt-in (`Config.OIDCTokenFunc`), in memory, and never writes or clears the Vercel CLI files.
- **claude-code TurnStartTimeout zero**: claude-code `TurnStartTimeout: 0` is the 120 s default; a negative value disables it.
- **Mistral voice agent browser transport**: Mistral voice agent: server session helpers only; the LiveKit browser transport is TS-only.
- **Mistral realtime transcription WebSocket hint**: Mistral realtime transcription socket errors have no WebSocket-implementation hint.
- **Gateway streaming image decoding**: Gateway streaming image decoding validates the placeholder skeleton.
- **Empty string message content**: A user message whose only part is an empty text part loses it; TS keeps a string `content: ''`.
- **Vercel Sandbox OIDC token refresh**: Vercel Sandbox: OIDC refresh is opt-in (`OIDCRefresh`), in memory, and follows `@vercel/oidc` 4.0.0 (the AI Gateway: 3.2.0).
- **Vercel Sandbox user agent**: Vercel Sandbox sends the Go SDK user agent, not `vercel/sandbox/<version> (Node.js/...)`.
- **Vercel Sandbox JSON Lines errors under backpressure**: Vercel Sandbox: a complete invalid JSON Lines record is always a syntax error after every earlier record (the TS fast-consumer result).
- **Provider usage and runtime context attributes: colliding keys in a Go map**: Colliding provider usage / runtime context keys in a Go map: the later key in sorted order wins.
- **Empty tool and response format descriptions**: A `Description: ""` tool or response format has no `description` (v0.5.2 string fields).
- **Realtime error events with an empty code**: Realtime error events: `code: ""` reads as no code (`RealtimeServerEvent.Code` is a v0.5.2 string).
- **Open Responses and AI Gateway: field values of an unexpected JSON type**: Open Responses / AI Gateway: typed fields read a mistyped value as `String(value)` or zero; TS passes it on.
- **Code-mode tool arguments**: Code mode serializes tool call arguments with `JSON.stringify` (functions dropped, a circular value fails the call when it starts); every `tools` property is a tool; a script returning while an approval is pending always fails.
- **Vercel OIDC 4.0.0: keyring login and CLI config**: Vercel Sandbox: the CLI login is read from `auth.json`; the Vercel CLI is never run for keyring storage.
- **Vercel OIDC token parse errors**: Vercel OIDC token parse and missing-file causes carry Go's error texts.
- **Vercel Sandbox snapshot listing bound**: Vercel Sandbox snapshot listing follows at most 20 pages.
- **HTTP status text on a ResponseWriter**: `Pipe*` helpers cannot send a custom status text.
- **prepareStep `steps`**: `PrepareStep` gets a copy of the recorded steps, not the live array.
- **You.com tools**: You.com REST tools follow the pre-3.0 plugin; `APIKey: ""` falls back to `YDC_API_KEY`.
- **TS assertions that cannot apply to Go**: 10 TS provider-test assertions are marked n/a in `tsfixture` (pass-through objects a typed Go result cannot hold, reference identity, Go map key order); every other one is evaluated or hand-ported.
- **Google credential loading errors**: Go `oauth2` token source and ADC failures carry a Go prefix, with the error as the cause.
- **Errors of a caller-supplied HTTP transport**: outside the AI Gateway, stay the retryable "Cannot connect to API" error; TS returns a fetch rejection unchanged.
- **Provider option spellings kept from v0.5**: alibaba accepts the `openai-compatible` keys and raw snake_case option names documented in v0.5.2; TS drops them (Z.ai matches TS since).
- **Hugging Face byte image data**: sent as base64; TS interpolates the bytes as a comma-separated list.
- **Provider option warning order**: Perplexity unsupported-option warnings follow sorted option names, not the TS object's insertion order.
- **Upload-only video results**: `Video` is nil and `UploadedVideos` is set; TS throws from a `video` getter.
- **Gladia polling settings**: invalid `PollInterval` / `PollTimeout` fail each call before the upload; TS `createGladia` throws.
- **Replicate prediction cancel deadline**: the background cancel has a 30 s bound; TS sends it without one.
- **Deepgram live transcription WebSocket setting**: Go dials with its own client; TS accepts a WebSocket constructor.
- **Harness HostDisconnectTimeout zero or negative**: the bridge flag is passed only for a positive value.
- **Grok Build config formatting**: `config.toml` is rewritten by go-toml.
- **Decision language model version check**: `ai.NewDecisionLanguageModel` does not require a v4 model (no v4 Go language model).
- **OpenAI-compatible tool schemas without a type**: `"type": "object"` is added to a tool schema without a type, as v0.5.2 sent.
- **Harness diagnostic error name**: an empty `name` prints as `Error`.
- **Harness bridge send failures**: a failed write queues the frame for the reconnected socket.
- **EmbedMany batch option transform errors**: a failed transform fails before any request of the group is sent.
- **Claude Code start frame empty fields**: empty `env` / false flags / empty maps are omitted.
- **HarnessAgent empty prompt**: `Prompt: ""` means no prompt.
- **Anthropic client-side provider tool names**: the caller's tool name is kept.
- **Bedrock Converse request details**: empty user blocks, truthy `cachePoint` and top-level `anthropicBeta` are not sent as TS does.
- **Anthropic empty string option fields**: `""` values of five string options are omitted.
- **Anthropic Files byte size**: `ByteSize` truncates a fractional size.
- **Video response header keys**: every provider result built with `providerutils.ExtractHeaders` keeps Go canonical keys.
- **Empty binary response**: Fireworks sync images reject an empty 200 body.
- **SmoothStream Intl.Segmenter chunking**: `Chunking` takes word, line, a regexp or a `ChunkDetector`.
- **Telemetry credential redaction of other providers' MCP tools**: every body with such a wire tool is redacted.
- **Custom telemetry redactors**: no `withTelemetryRedaction` hook.
- **WorkflowAgent missing provider result warning**: reported through `LogWarnings`.
- **Google Interactions warnings**: both `Message` and `Details` are set.
- **Fractional counts in integer fields**: truncated into the integer fields.
- **Invalid video operation references**: a plain decode error.
- **Gemini streamed tool arguments with conflicting paths**: the stream fails at the conflicting entry.
- **Z.AI PrepareRequest / ConvertResponse**: not exposed.
- **Vertex Anthropic missing project or location**: an error before sending.
- **Bedrock empty endpoint variable**: ignored.
- **Bedrock image without a prompt**: `text: ""` is sent.
- **Anthropic MCP tool result without its tool use**: converted without a crash.
- **Bedrock Converse JSON instruction schema key order**: sorted for a Go map schema.
- **Codex tool description ""**: same fingerprint as no description.
- **UI message chunk validation on client reads**: any JSON object chunk is accepted.
- **DNS protection on by default**: downloads stay validated and DNS-pinned; `DownloadOptions.Transport` opts into a caller transport.
- **MCP OAuth: DNS protection without a custom fetch**: no runtime-dependent custom-fetch error.
- **toolbash command execution**: Spawn with bounded output and a process-group kill.
- **LangSmith deployment stream reconnect**: no stream reconnect; connection error text is always `fetch failed`.
- **ExtractJSONMiddleware without text-start**: start-less deltas are extracted and flushed at the end.
- **ExtractReasoning separator**: `""` means the default.
- **Embed and rerank end events of failed attempts**: an end event per failed attempt.
- **WorkflowChatTransport request headers**: JSON content type and event-stream accept kept.
- **CreateIDGenerator empty fields**: empty fields mean unset.
- **Empty StopWhen slice**: the default stop condition.
- **GenAI OpenTelemetry empty-string attributes**: dropped.
- **Anthropic custom content parts**: options of any custom part forwarded, the Go way to send a raw block (Go feature).
- **Chunk schema error text**: compact Go issue text.
- **Text and reasoning deltas of never-started blocks**: recorded.
- **Non-finite numbers in UI messages**: one ValidationError without a path.
- **DownloadError cause text**: the cause's message.
- **Legacy V4 prompt telemetry details**: normalized messages serialized.
- **Bedrock Converse task budget**: forwarded.
- **Header-only API key authentication**: no missing-key error.
- **Vertex Anthropic labels header key order**: sorted keys.
- **xAI cost metadata**: kept.
- **xAI video response warnings**: `provider-warning` warnings (Go superset).
- **OpenAI-compatible namespace for provider options**: also read for Z.AI, Fireworks and DeepSeek.
- **Ordered schemas inside provider options**: Go map key order.
- **Media request body passthrough keys**: sorted.
- **Tencent SubAppId and serialization**: decimal string; key never serialized.
- **Deepgram error data request id**: `requestId` kept beside `request_id` (harmless extra key).
- **LangGraph run stream invalid event data**: a non-JSON event fails with a Go decode error text.
- **UI message validation issue text**: the first issue as `<path>: <message>`, not the zod issue list.
- **Anthropic AWS settings checked at creation**: `anthropicaws.New` fails on a missing workspace ID or region, as v0.5.2 (Go fail-fast constructor).
- **Open Responses accepts extra provider options**: the v0.5.2 options beyond `reasoningEffort` / `reasoningSummary` are read and sent.
- **Realtime millisecond fields are integers**: `StartMs` / `EndMs` / `OffsetMs` stay v0.5.2 `*int` fields.
- **Empty API key settings**: an empty `APIKey` or key environment variable is the missing-key error.
- **MCP OAuth: DNS protection without a custom fetch**: now also covers the TS Node.js requirement of 2ebc78b654.
- **Gladia response body**: `TranscriptionResult.Response.Body` carries the final poll response, as v0.5.2; TS returns none.
- **Audio sample rate is an int**: `provider.AudioFormat.Rate` stays the v0.5.2 `*int` field, so a fractional rate is truncated.
- **OpenAI Responses image detail**: an empty or non-string `imageDetail` is not sent, because `UserImageURLPart.Detail` is a v0.5.2 `string` field.
- **Video response header keys**: MiniMax and Topaz video results also keep the v0.5.2 canonical keys.
- **LangGraph multimodal run stream messages**: user image and file parts go in `content`, where TS sends `content_blocks` that the server drops.
- **Streaming audio input is cancelled on failure**: `ExperimentalStreamTranscribe` / `ExperimentalStreamTranslate` cancel the caller's `Audio` on failure, as v0.5.2 documented.
- **Streaming transcription audio wrapper**: the model gets a byte-counting `Audio` wrapper unless telemetry is disabled, as v0.5.2.
- **Azure Speech transcription phrases metadata**: the v0.5.2 `[]AzureSpeechPhrase` leaves out null members and empty `words`.
- **ToolLoopAgent per-call deprecated tool callbacks**: ignored when a stable tool callback is set, as TS; with no stable callback at either level the deprecated per-call callback still runs, where TS drops it (Go deprecated-twin rule).
- **Response body idle timeout**: Go's default client has no 5-minute body idle limit like Node's undici `bodyTimeout`; set a context deadline.
- **Fractional counts in integer fields**: also decision usage token counts (`provider.DecisionUsage`, the v0.5.2 `EvaluationUsage`).
- **Infinity in provider values**: a provider number beyond the double range reads as ±Inf and the SDK writes it as `null`; `encoding/json.Marshal` on it fails (Go standard library), so use `jsonstr.Marshal`.
- **Cartesia realtime `turnDetection: null`**: the typed `TurnDetection` pointer cannot tell `null` from absent; set `Type: "disabled"`.
- **Gemini prompt custom parts**: a `CustomContent` part with `ProviderOptions["google"]` is sent as a raw Gemini part, as v0.5.2; TS drops it (Go feature: the way to send a raw Gemini part).
- **LangChain content blocks in plain JSON**: reasoning is read from `contentBlocks`, `content_blocks` or `content`, citations in camelCase or snake_case, since Go receives plain JSON (informational).
- **LangGraph values with malformed fields**: a numeric tool call id, name or args is sent as text; TS forwards chunks its client schema rejects.
- **Fractional counts in integer fields**: also the Anthropic content block `index`, Bedrock `contentBlockIndex` and Open Responses `url_citation` indexes; a count past int64 takes the nearest int64.
- **UI message chunk validation on client reads**: a chunk that is not a JSON object (`null` included) is rejected with Go's issue text.
- **Anthropic provider tool calls without an input**: a `server_tool_use` or `mcp_tool_use` block with no `input` key is reported with the input `{}`; TS reports undefined, which its core turns into an invalid tool call.
- **Accept header**: the Bedrock Converse event stream sends none, and the Bedrock Anthropic invoke stream sends `application/vnd.amazon.eventstream`.
- **WorkflowChatTransport dot-segment chat IDs**: a run or chat ID of `.` or `..` is rejected before the default reconnect URL is built, as TS `HttpChatTransport`; TS `WorkflowChatTransport` sends it.
- **Bedrock SigV4 credential fallbacks**: without credentials in the options or environment, Bedrock reads the shared credentials file and then IMDSv2, as v0.5.2; TS fails.
- **ElevenLabs realtime transcription field types**: a non-string partial text, language code or word text reads as a string; TS passes the value through.
- **TS test replays skipped: Fireworks empty response body**: the Fireworks mock null-body 200 case.
- **Decision model serialization drops the API key**: Liquid, ScaleDown and Baseten decision models restore their key from the environment.
- **Gateway BYOK redaction by body shape**: any telemetry request body with `providerOptions.gateway.byok` is redacted.
- **DownloadError in telemetry drops the wrapping error**.
- **Harness bridge heartbeat settings**: `KeepAlive` is a `time.Duration` (zero = 20 s default, negative = off); informational.
- **MCP tools from CreateMCPTools are a slice**: informational.
- **Known differences (settings and edge values)**: extraction answers without a `value` key, OPAPolicy with a zero-capacity `Messages` slice, Gateway Live setting and option order, Google and HeyGen empty-string settings; TUI approval with an empty title, Claude Code `MaxTurns` 0, WorkflowAgent per-call `AllowSystemInMessages`, Vercel Sandbox `SandboxID: ""`, OpenCode abort reason `""`, MCP resource `size` that is not an integer, ACP `StartupTimeout` 0, AI Gateway settings unset vs empty and serialization, Google `x-goog-api-key` without an API key, Google function call `id: ""`, AssemblyAI and Baseten settings; MCP SSE event limit; Claude Code bridge readiness port and policy unknown approval statuses deny. The AssemblyAI models join "Decision and extraction model serialization drops the API key"; Google option `nil` values are no longer a known difference (rejected as TS).
- **Known differences (delivery order and empty values)**: Shadow `OnDecision` delivery from one serial queue per Shadow (`OnDecision` must not block) and a WorkflowAgent stream error part without an error; Google embedding parts with empty strings and an empty response ID / model ID through an extraction language model; SSE event limit checked per line.
- **Known differences (removed, reworded and added)**: Entries switched to TS behavior and removed (code mode `SetMaxWorkers(0)`, HarnessAgent PrepareCall reserved tool, Claude Code token state, tool approval request JSON, Gladia model IDs, Prodia `imageUrl`, AssemblyAI default model and constants, Moonshot family helpers, Z.ai `user` / `verbosity`, Bedrock / Google speech translation / Vertex embedding null options, WorkflowAgent `ExperimentalTransform`, MCP empty members, case-insensitive option keys); kept and reworded: Vertex Gemini image URL inputs and xAI video warnings (Go supersets), Deepgram `requestId` (harmless extra key), ToolLoopAgent deprecated per-call tool callbacks without a stable one; added: MCP 32-bit integer fields, MCP `==` on decoded values (informational), 2 GiB body limit and numeric secret-named serialized fields (informational).
- **Known differences (LMNT and serialized configs)**: LMNT provider kept although TS removed `@ai-sdk/lmnt` (informational); serialized configs: the value-based credential rules (credential-shaped map keys, header / env lines, credential name-value pairs, relative-query and scheme-less user info) added to the serialized-config known difference.
- **TS test replays skipped: caller-fetch downloads and random IDs**: caller-fetch downloads (Azure, Prodia), random Google batch display names, the fal doubled content-type and `doStatus` without a `submitUrl`, ScaleDown key settings, one Interactions rejects case; informational.
- **Realtime transcription WebSocket hint**: widened to ElevenLabs, xAI, Vertex Gemini and the AI Gateway.
- **TS test replays skipped: Google Decisions order and Vertex caller fetch**: the Google Decisions warnings order (Go map order) and the Vertex caller-fetch download tests (DNS protection stays on).
- **TS test replays skipped: recorded at ai@7.0.165**: Replicate cancel timing, a Gladia pre-aborted call, DeepInfra and Google tests with injected functions.
- The Vertex Gemini image model accepts URL and `gs://` input images and
  sends them as `fileData` with the caller's media type, else one inferred
  from the URL path extension (query string and fragment ignored), else
  `image/jpeg`, as v0.5.2 accepted them and TS before #14733 sent them.
  Current TS rejects them: it labels URL inputs `image/*` and its
  `resolveFullMediaType` (#14733) does not guess a subtype for data that is
  not inline. Set `MediaType` explicitly for a URL without an image
  extension.
- Google Interactions: a non-streaming `function_call` step without an
  `id` gets an ID from the provider's ID generator
  (`Config.GenerateID` or `InteractionsConfig.GenerateID`, else random); TS
  keeps the empty ID, and
  v0.5.2 used a per-response `call_N` counter that repeated across steps.
  Go matches tool results by ID. The stream
  fallback `<interactionId>:<index>` (`interaction:<index>` with
  `store: false`) matches TS and can repeat across steps under
  `store: false`.
- Tool approval secret: `experimental_toolApprovalSecret` in TS is a string that WebCrypto turns into an HMAC key, and a zero-length key makes signing throw (`DataError`). See [known differences](../docs/08-migration-guides/known-differences.mdx#approval-secret-not-empty).
- Agent approval without an approver: An agent with `ToolApprovalRequired: true` and no `ToolApprover` denies the tool call. See [known differences](../docs/08-migration-guides/known-differences.mdx#agent-approval-required-no-approver).
- Per-call overrides that are unset: A per-call override that is nil, a nil map, or a typed nil pointer or slice in an interface keeps the agent value, as TS `x ?? y` does for `undefined`. See [known differences](../docs/08-migration-guides/known-differences.mdx#per-call-override-unset).
- Download URL validation: `validateDownloadURL` refuses a zoned IPv6 literal and a DNS answer that holds no address, and judges an IPv6 address that embeds an IPv4 address by that address. See [known differences](../docs/08-migration-guides/known-differences.mdx#download-url-zoned-ipv6).
- Panics in caller callbacks: TS has no recover: a throwing callback rejects the promise it runs in. See [known differences](../docs/08-migration-guides/known-differences.mdx#callback-panics-contained).
- Provider tool arguments with unknown keys: zod strips a key a provider tool schema does not know, so in TS a restriction written with an unknown key is sent without it and the tool runs unrestricted. See [known differences](../docs/08-migration-guides/known-differences.mdx#provider-tool-args-unknown-keys).
- MCP OAuth callback and metadata URLs: Go refuses an authorization response without `iss` when the authorization server metadata has `authorization_response_iss_parameter_supported: true` (RFC 9207, section 2.4), where TS checks `iss` only when present. See [known differences](../docs/08-migration-guides/known-differences.mdx#mcp-oauth-iss-and-metadata-urls).
- MCP stdio process group: The MCP stdio server runs in its own process group so `Close` can kill its whole tree. See [known differences](../docs/08-migration-guides/known-differences.mdx#mcp-stdio-process-group).
- Commands the SDK starts run in their own session: TS starts them in the host's session, so they can prompt on its terminal and receive Ctrl-C. See [known differences](../docs/08-migration-guides/known-differences.mdx#commands-own-session).
- Harness permission mode: TS types `permissionMode` as an enum. See [known differences](../docs/08-migration-guides/known-differences.mdx#harness-permission-mode-typed).
- opencode turn end after an error: After an error frame the opencode turn is finished when the bridge's `finish` frame is read, the bridge exits, or `DefaultOwedFinishGrace` (1 second) passes, so the next prompt or compaction can wait up to that long. See [known differences](../docs/08-migration-guides/known-differences.mdx#opencode-owed-finish-grace).
- Policy decision objects and OPA answers: A decision object with members but no `type`, with a non-string `type` or `reason`, with an unknown status or with the empty status string denies, and an OPA answer with a present but unknown or non-string `decision` denies even with `allow: true`, or when an approving `decision` contradicts `allow: false`. See [known differences](../docs/08-migration-guides/known-differences.mdx#policy-decision-objects-deny).
- OPA timeout and late evaluations: `OPAPolicy` and the OPA capability middleware bound each evaluation (`Timeout`, default 10 seconds, negative disables) and a timeout is a denial; TS has no bound. See [known differences](../docs/08-migration-guides/known-differences.mdx#opa-timeout-late-evaluations).
- Typed provider options that cannot be encoded: TS options are plain objects. A typed Go option that cannot be encoded, or is too large, fails the call before any request. See [known differences](../docs/08-migration-guides/known-differences.mdx#typed-provider-options-unencodable).
- Tool choice that names a missing tool: TS sends the name to the API (xAI Responses drops the choice); Go returns an `InvalidArgumentError` before any request. See [known differences](../docs/08-migration-guides/known-differences.mdx#tool-choice-missing-tool).
- Unknown tool choice type on DeepSeek and Z.AI: TS warns and sends no tool choice; Go returns an `UnsupportedFunctionalityError` before any request. See [known differences](../docs/08-migration-guides/known-differences.mdx#unknown-tool-choice-type-deepseek-zai).
- Empty credential from a function: TS sends `Bearer ` for an empty key; Go returns a `LoadAPIKeyError`. Open Responses, whose key is optional, sends no `Authorization` header instead. See [known differences](../docs/08-migration-guides/known-differences.mdx#empty-credential-from-function).

---

## Requirements

- **Go 1.26 or later** (`go.mod` declares `go 1.26.0`).
- `github.com/tetratelabs/wazero` is v1.12.0 (was v1.9.0). If you pin
  wazero yourself, move it to v1.12.0.

---

**TS SDK parity target:** `ai@7.0.187` (cb13b44329) (v0.6.0 is pinned to it)
**Base tag:** `v0.5.3`
