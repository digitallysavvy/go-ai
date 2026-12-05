# AI Gateway Provider

The AI Gateway provider enables unified access to multiple LLM providers through Vercel's AI Gateway service. It supports model routing, zero data retention, and provider-specific search tools.

## Features

- **Unified Model Access**: Access models from multiple providers through a single interface
- **Zero Data Retention**: Optional mode that prevents request logging
- **Model Routing**: Intelligent routing to different model providers
- **Search Tools**: Built-in Exa, Parallel Search, and Perplexity Search tools
- **Realtime Runtime Auth**: Mint short-lived realtime client secrets for browser WebSocket sessions
- **Audio Models**: Speech synthesis and transcription through Gateway model routing
- **Automatic Failover**: Gateway handles provider failover automatically
- **Usage Tracking**: Track API usage and credits

## Installation

```go
import "github.com/digitallysavvy/go-ai/pkg/providers/gateway"
```

## Quick Start

### Basic Usage

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/digitallysavvy/go-ai/pkg/ai"
    "github.com/digitallysavvy/go-ai/pkg/providers/gateway"
)

func main() {
    // Create gateway provider
    provider, err := gateway.New(gateway.Config{
        APIKey: "your-api-key",
    })
    if err != nil {
        log.Fatal(err)
    }

    // Create language model
    model, err := provider.LanguageModel("openai/gpt-4")
    if err != nil {
        log.Fatal(err)
    }

    // Generate text
    result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
        Model:  model,
        Prompt: "What is the capital of France?",
    })
    if err != nil {
        log.Fatal(err)
    }

    fmt.Println(result.Text)
}
```

### Zero Data Retention

```go
provider, err := gateway.New(gateway.Config{
    APIKey:            "your-api-key",
    ZeroDataRetention: true, // Enable zero data retention
})
```

### Routing and Compliance Options

Gateway routing options can be configured globally on the provider or per call under
`ProviderOptions["gateway"]`.

```go
provider, err := gateway.New(gateway.Config{
    APIKey:                  "your-api-key",
    DisallowPromptTraining:  true,
    QuotaEntityID:           "tenant-123",
})

result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
    Model:  model,
    Prompt: "Summarize the care plan",
    ProviderOptions: map[string]interface{}{
        "gateway": map[string]interface{}{
            "only":  []string{"anthropic", "openai"},
            "order": []string{"anthropic", "openai"},
            "sort":  "cost", // "cost", "ttft", or "tps"
            // Restrict routing to models with given capabilities/weight formats.
            "has": []string{
                gateway.GatewayHasReasoning,
                gateway.GatewayHasQuantization("fp8"),
            },
        },
    },
})
```

### Get Available Models

```go
metadata, err := provider.GetAvailableModels(context.Background())
if err != nil {
    log.Fatal(err)
}

for _, model := range metadata.Models {
    fmt.Printf("Provider: %s\n", model.Specification.Provider)
    fmt.Printf("  - %s (%s)\n", model.Name, model.ID)
}
```

### Check Credits

```go
credits, err := provider.GetCredits(context.Background())
if err != nil {
    log.Fatal(err)
}

fmt.Printf("Balance: %s\n", credits.Balance)
fmt.Printf("Total Used: %s\n", credits.TotalUsed)
```

### Reranking

```go
import goprovider "github.com/digitallysavvy/go-ai/pkg/provider"

reranker, err := provider.RerankingModel("cohere/rerank-v3.5")
if err != nil {
    log.Fatal(err)
}

topN := 3
result, err := reranker.DoRerank(context.Background(), &goprovider.RerankOptions{
    Query: "gateway routing",
    Documents: []string{
        "Provider fallback order can reduce latency variance.",
        "Embedding vectors power semantic search.",
        "HIPAA compliance restricts provider choice.",
    },
    TopN: &topN,
})
```

### Speech Synthesis

```go
speech, err := provider.SpeechModel("openai/tts-1")
if err != nil {
    log.Fatal(err)
}

result, err := speech.DoGenerate(context.Background(), &goprovider.SpeechGenerateOptions{
    Text:         "Welcome to the demo.",
    Voice:        "alloy",
    OutputFormat: "mp3",
    Instructions: "Speak clearly and warmly.",
})
if err != nil {
    log.Fatal(err)
}

fmt.Printf("generated %d audio bytes\n", len(result.Audio))
```

Gateway sends speech requests to `/speech-model` with `ai-speech-model-specification-version: 4` and `ai-model-id`.

### Transcription

```go
transcriber, err := provider.TranscriptionModel("openai/whisper-1")
if err != nil {
    log.Fatal(err)
}

result, err := transcriber.DoTranscribe(context.Background(), &goprovider.TranscriptionOptions{
    Audio:    audioBytes,
    MimeType: "audio/wav",
})
if err != nil {
    log.Fatal(err)
}

fmt.Println(result.Text)
```

Gateway sends transcription requests to `/transcription-model` with `ai-transcription-model-specification-version: 4` and `ai-model-id`.

## Realtime Runtime Client Secrets

Gateway realtime clients use a short-lived `vcst_` token instead of exposing the
long-lived Gateway credential to browsers. Server code mints the token, returns
it to the client, and the browser connects with Gateway WebSocket subprotocols.

```go
provider, err := gateway.New(gateway.Config{
    APIKey:       "your-api-key",
    TeamIDOrSlug: "team-slug", // optional
})
if err != nil {
    log.Fatal(err)
}

expires := 60
token, err := provider.GetRealtimeToken(context.Background(), goprovider.RealtimeFactoryGetTokenOptions{
    Model:               "openai/gpt-realtime",
    ClientSecretOptions: goprovider.ClientSecretOptions{ExpiresAfterSeconds: &expires},
})
if err != nil {
    log.Fatal(err)
}

model := provider.ExperimentalRealtime("openai/gpt-realtime")
ws := model.GetWebSocketConfig(token.Token, token.URL)
fmt.Println(ws.URL, ws.Protocols)
```

Model IDs in `GatewayLiveModelIDs` (`openai/gpt-live-1`, `openai/gpt-live-1.1`), or
`RealtimeModelOptions{API: &live}` with `live := gateway.RealtimeAPILive`, select the
continuous Live model: `provider.ExperimentalRealtimeModel(modelID, opts)` returns
it (`provider.ExperimentalLive(modelID)` builds it directly), and `GetRealtimeToken`
mints a Live-bound secret whose URL is the `/live-model` route. A Live model
accepts only `instructions`, `voice`, `inputAudioFormat`, `outputAudioFormat` and
`providerOptions` in its session config.

`MintRealtimeClientSecret` sends `POST /v1/realtime/client-secrets` at the
Gateway origin with `{"model": "...", "expiresIn": ...}` and the normal Gateway
auth headers. Realtime event parsing and client event serialization are identity
codecs because Gateway speaks the normalized AI SDK realtime protocol.

### Transcription Client Secrets

The same mechanism mints a token bound to the streaming transcription surface
by setting `routeKind: "transcription"` in the mint request body:

```go
expires := 60
token, err := provider.GetTranscriptionToken(context.Background(), "openai/gpt-realtime-whisper", &gateway.TranscriptionClientSecretOptions{
    ExpiresAfterSeconds: &expires,
})
if err != nil {
    log.Fatal(err)
}

fmt.Println(token.Token, token.URL) // token.URL: wss://.../v4/ai/transcription-model?ai-model-id=openai%2Fgpt-realtime-whisper

model := provider.ExperimentalTranscription("openai/gpt-realtime-whisper")
```

`gateway.ToGatewayTranscriptionURL(baseURL, modelID)` builds the streaming
transcription WebSocket URL directly (HTTP(S) base upgraded to WS(S), model
id passed as the `ai-model-id` query parameter). Streaming transcription
runs over WebSocket through `TranscriptionModel.DoStream`; `DoTranscribe`
(non-streaming) uses HTTP.

## Provider-Executed Tools

The Gateway provider includes search tools that are executed server-side by the gateway.

### Exa Search

Search the web using Exa for current information and token-efficient excerpts.

```go
exaSearch := tools.NewExaSearch(tools.ExaSearchConfig{
    Type:       "auto",
    NumResults: intPtr(8),
    Category:   "news",
    Contents: &tools.ExaSearchContentsConfig{
        Text: true,
        Extras: &tools.ExaSearchExtrasConfig{
            Links: intPtr(2),
        },
    },
})

result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
    Model:  model,
    Prompt: "Find recent product launches in AI developer tools",
    Tools: []types.Tool{
        exaSearch.ToTool(),
    },
})
```

Numeric provider tool config fields use `*int`: `nil` omits the field like
TypeScript `undefined`, while `intPtr(0)` sends an explicit zero.

### Parallel Search

Search the web using Parallel AI's Search API for LLM-optimized excerpts.

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/digitallysavvy/go-ai/pkg/ai"
    "github.com/digitallysavvy/go-ai/pkg/providers/gateway"
    "github.com/digitallysavvy/go-ai/pkg/providers/gateway/tools"
    "github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func main() {
    provider, _ := gateway.New(gateway.Config{APIKey: "your-api-key"})
    model, _ := provider.LanguageModel("openai/gpt-4")

    // Create parallel search tool
    parallelSearch := tools.NewParallelSearch(tools.ParallelSearchConfig{
        Mode:       tools.ParallelSearchModeBasic, // turbo, fast, basic (default), advanced
        MaxResults: intPtr(10),
        SourcePolicy: &tools.ParallelSearchSourcePolicy{
            IncludeDomains: []string{"wikipedia.org", "nature.com"},
            AfterDate:      "2024-01-01",
        },
    })

    result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
        Model:  model,
        Prompt: "Search for the latest developments in quantum computing",
        Tools: []types.Tool{
            parallelSearch.ToTool(),
        },
    })
    if err != nil {
        log.Fatal(err)
    }

    fmt.Println(result.Text)
}
```

#### Parallel Search Modes

The tool runs on Parallel's GA Search API:

- **turbo**: Fastest, shorter excerpts (English and Japanese only)
- **fast**: Low latency with shorter excerpts
- **basic**: Balanced (default)
- **advanced**: Most thorough
- **one-shot** and **agentic**: Deprecated aliases of `basic` and `advanced`

Other options: `Location` (ISO 3166-1 alpha-2 country code), `MaxCharsTotal`
(replaces the deprecated `Excerpts.MaxCharsTotal`), and `FetchPolicy.TimeoutSeconds` /
`FetchPolicy.DisableCacheFallback`. `FetchPolicy.MaxAgeSeconds` has a minimum of 600.

Results are returned in Parallel's snake_case shape: `search_id`, `results[]` with
`url`, `title`, `publish_date` and `excerpts` (a list of strings), plus optional
`warnings`, `usage` and `session_id`. Errors add `execution_error`,
`gateway_rate_limit` and `unknown_tool`.

### Perplexity Search

Search using Perplexity's API for real-time information and news.

```go
// Create perplexity search tool
perplexitySearch := tools.NewPerplexitySearch(tools.PerplexitySearchConfig{
    MaxResults:       intPtr(10),
    MaxTokensPerPage: intPtr(2048),
    Country:          "US",
    SearchDomainFilter: []string{"nature.com", "science.org"},
    SearchRecencyFilter: "week",
})

result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
    Model:  model,
    Prompt: "What are the latest AI research papers?",
    Tools: []types.Tool{
        perplexitySearch.ToTool(),
    },
})
```

### Tako Search

Search Tako's curated Data Graph and the web for entities, metrics, and time series,
returning rendered data cards and web results.

```go
takoSearch := tools.NewTakoSearch(tools.TakoSearchConfig{
    Effort: "fast",
    Sources: &tools.TakoSearchSources{
        Data: &tools.TakoDataSourceConfig{
            Count: intPtr(5),
        },
        Web: &tools.TakoWebSourceConfig{
            Count:    intPtr(5),
            Category: "finance",
        },
    },
})

result, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
    Model:  model,
    Prompt: "What has Tesla's stock price done this year?",
    Tools: []types.Tool{
        takoSearch.ToTool(),
    },
})
```

## Video Generation via SSE

The gateway video endpoint uses Server-Sent Events (SSE) with heartbeat keep-alives to prevent
connection timeouts during long-running video generation (typically 30–120 seconds).

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    "github.com/digitallysavvy/go-ai/pkg/providers/gateway"
)

func main() {
    provider, err := gateway.New(gateway.Config{
        APIKey: "your-api-key",
    })
    if err != nil {
        log.Fatal(err)
    }

    model, err := provider.VideoModel("google/veo-3.0-generate-preview")
    if err != nil {
        log.Fatal(err)
    }

    // Allow up to 3 minutes for video generation
    ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
    defer cancel()

    result, err := model.DoGenerate(ctx, &provider.VideoModelV3CallOptions{
        Prompt:      "A calm ocean wave at sunset",
        N:           1,
        AspectRatio: "16:9",
    })
    if err != nil {
        log.Fatal(err)
    }

    for _, video := range result.Videos {
        fmt.Printf("Video URL: %s\n", video.URL)
    }
}
```

**SSE event handling:**
- `heartbeat` events are keep-alive signals — discarded automatically, keep connection open.
- `progress` events (optional) indicate generation progress — discarded, no errors raised.
- `result` events contain the completed video data — returned as `VideoModelV3Response`.
- `error` events signal a failure — returned as an error to the caller.

Context cancellation is handled mid-stream: cancelling the context stops SSE reading immediately.

> **Note:** For video generations that may exceed 60 seconds, provide a custom `HTTPClient`
> with a longer or zero timeout via `Config.HTTPClient`.

## Project ID for Observability

When a project ID is configured, it is forwarded as the `ai-o11y-project-id` header on all
gateway requests. This enables observability and billing attribution per project.

### Setting via Config struct

```go
projectID := "my-project-123"
provider, err := gateway.New(gateway.Config{
    APIKey:    "your-api-key",
    ProjectID: &projectID,
})
```

### Setting via functional option

```go
provider, err := gateway.New(
    gateway.Config{APIKey: "your-api-key"},
    gateway.WithProjectID("my-project-123"),
)
```

### Setting via environment variable

The `VERCEL_PROJECT_ID` environment variable is read automatically and forwarded as
the `ai-o11y-project-id` header alongside other Vercel observability headers.

## Configuration Options

### Provider Config

- `APIKey` (string): AI Gateway API key (or set `AI_GATEWAY_API_KEY` env var)
- `BaseURL` (string): Gateway API base URL (default: `https://ai-gateway.vercel.sh/v4/ai`)
- `Headers` (map[string]string): Custom headers
- `MetadataCacheRefreshMillis` (int64): Metadata cache refresh interval in milliseconds (default: 300000)
- `HTTPClient` (*http.Client): Custom HTTP client
- `ZeroDataRetention` (bool): Enable zero data retention mode
- `DisallowPromptTraining` (bool): Restrict routing to providers that do not train on prompt data
- `QuotaEntityID` (string): Entity ID for quota tracking and tenant/account attribution
- `ProjectID` (*string): Project identifier forwarded as `ai-o11y-project-id` for observability (or set `VERCEL_PROJECT_ID` env var)

### Gateway Provider Options

- `only` ([]string): Restrict candidate providers
- `order` ([]string): Preferred provider order
- `sort` (string): Gateway routing sort strategy: `cost`, `ttft`, or `tps`
- `tags` ([]string): Routing tags
- `models` ([]GatewayModelFallback): Fallback models in order; on decision requests the first entry may be a conditional fallback (`GatewayConditionalModelFallback`)
- `zeroDataRetention` (bool): Per-call zero data retention
- `disallowPromptTraining` (bool): Per-call no-prompt-training restriction
- `quotaEntityId` (string): Per-call quota identity
- `has` ([]string): Restrict routing to models with all given capability tags
  (`GatewayHasImplicitCaching`, `GatewayHasReasoning`, `GatewayHasStructuredOutput`, `GatewayHasToolUse`,
  `GatewayHasVision`) or weight-format conditions built with
  `GatewayHasQuantization("fp8")` / `GatewayHasNotQuantization("fp8")`
- `idempotencyKey` (string): Idempotency key for `experimental_startBatch` retries
- `caching` (string): Enables automatic caching behavior when supported by the Gateway (only valid value: `"auto"`, see `GatewayCachingAuto`)

> **Breaking change:** the `hipaaCompliant` provider option and `Config.HIPAACompliant`
> field were removed to match the upstream TypeScript SDK (`hipaaCompliant` was dropped
> from `@ai-sdk/gateway` in the Sep 23 2026 cycle). Callers relying on it should remove
> the field; the Gateway service no longer recognizes it.

### Parallel Search Config

- `Mode` (string): "turbo", "fast", "basic" (default), "advanced" (or the deprecated "one-shot" / "agentic")
- `MaxResults` (int): Maximum results (1-20, default: 10)
- `SourcePolicy` (*ParallelSearchSourcePolicy): Domain and date filtering
- `Excerpts` (*ParallelSearchExcerpts): Excerpt length configuration
- `MaxCharsTotal` (*int): Maximum total characters across all result excerpts
- `Location` (string): ISO 3166-1 alpha-2 country code to localize results
- `FetchPolicy` (*ParallelSearchFetchPolicy): Content freshness settings (`MaxAgeSeconds`, `TimeoutSeconds`, `DisableCacheFallback`)

### Perplexity Search Config

- `MaxResults` (int): Maximum results (1-20, default: 10)
- `MaxTokensPerPage` (int): Tokens per page (256-2048, default: 2048)
- `MaxTokens` (int): Total tokens across results (max: 1000000)
- `Country` (string): ISO 3166-1 country code
- `SearchDomainFilter` ([]string): Include/exclude domains
- `SearchLanguageFilter` ([]string): ISO 639-1 language codes
- `SearchRecencyFilter` (string): "day", "week", "month", or "year"

### Exa Search Config

- `Type` (string): `auto`, `fast`, or `instant`
- `NumResults` (int): Maximum results (1-100, default: 10)
- `Category` (string): `company`, `people`, `research paper`, `news`, `personal site`, or `financial report`
- `UserLocation` (string): Two-letter ISO country code
- `IncludeDomains` / `ExcludeDomains` ([]string): Domain filters
- `StartPublishedDate` / `EndPublishedDate` (string): ISO 8601 published date filters
- `Contents` (*ExaSearchContentsConfig): Text, highlight, freshness, subpage, and extras controls

### Tako Search Config

- `Effort` (string): `deep`, `fast` (default), or `instant`
- `Sources` (*TakoSearchSources): `Data` (*TakoDataSourceConfig) and/or `Web` (*TakoWebSourceConfig); omit to search both
- `Location` (*TakoSearchLocation): End-user latitude/longitude for localized results
- `CountryCode` / `Locale` / `Timezone` (string): ISO 3166-1 country code, BCP-47 locale, IANA timezone
- `OutputSettings` (*TakoSearchOutputSettings): `ImageDarkMode`, `ForceRefresh` (instant effort only)
- `IncludeRelated` (*int): Maximum related search suggestions to include (1-20)

## Environment Variables

- `AI_GATEWAY_API_KEY`: API key for authentication
- `VERCEL_DEPLOYMENT_ID`: Vercel deployment ID (for observability)
- `VERCEL_ENV`: Vercel environment (for observability)
- `VERCEL_REGION`: Vercel region (for observability)
- `VERCEL_PROJECT_ID`: Vercel project ID forwarded as `ai-o11y-project-id` (for observability)

## Model IDs

Model IDs use the format `provider/model`. The package exports refreshed
model ID constants and catalog slices that mirror the TypeScript AI SDK gateway
settings unions:

- `GatewayLanguageModelID` / `GatewayLanguageModelIDs`
- `GatewayEmbeddingModelID` / `GatewayEmbeddingModelIDs`
- `GatewayImageModelID` / `GatewayImageModelIDs`
- `GatewayVideoModelID` / `GatewayVideoModelIDs`
- `GatewayRerankingModelID` / `GatewayRerankingModelIDs`
- `GatewaySpeechModelID` / `GatewaySpeechModelIDs`
- `GatewayTranscriptionModelID` / `GatewayTranscriptionModelIDs`
- `GatewayRealtimeModelID` / `GatewayRealtimeModelIDs`
- `GatewayDecisionModelID` / `GatewayDecisionModelIDs`
- `GatewayExtractionModelID` / `GatewayExtractionModelIDs`

Examples:

- `gateway.GatewayLanguageModelOpenaiGpt55`
- `gateway.GatewayLanguageModelOpenaiGpt52`
- `gateway.GatewayLanguageModelAnthropicClaudeOpus48`
- `gateway.GatewayLanguageModelMoonshotaiKimiK27Code`
- `gateway.GatewayLanguageModelZaiGlm52`
- `gateway.GatewayEmbeddingModelGoogleGeminiEmbedding2`
- `gateway.GatewayImageModelBflFlux2Pro`
- `gateway.GatewayVideoModelAlibabaWanV26T2v`
- `gateway.GatewayRerankingModelCohereRerankV4Pro`

`model_ids.go` is generated from `gateway-model-catalog.ts` of the TypeScript
AI SDK (`go generate`, see `internal/gen`). IDs that left the TypeScript catalog
stay in `model_ids_deprecated.go` as deprecated constants so existing code
compiles; the Gateway accepts any string, so they remain usable.

Check available models using `provider.GetAvailableModels()`.

## Inline File Encoding

Inline `[]byte` file data in Gateway language-model requests is base64-encoded exactly once for file, reasoning-file, and tool-result file parts. URL, provider-reference, and text file data are preserved in their provider-native form. This matches the TypeScript Gateway provider's June 6 file-part behavior.

## Error Handling

Gateway response errors are decoded into typed errors under `pkg/providers/gateway/errors`. The common `GatewayError` interface exposes status code, public type, generation ID, and retryability. Unknown Gateway error types preserve the raw type through `GatewayErrorDetails`.

- `GatewayForbiddenError.RuleID` identifies which routing rule denied the request, when the Gateway reports one.
- `GatewayAccessPolicyDeniedError` (type `access_policy_denied`, HTTP 403) is returned when an access policy denies the requested model or provider. It is not a `GatewayForbiddenError`. `PolicyIDs`, `RemovedModels` and `RemovedProviders` hold what the Gateway reported in the error param and are nil when absent.
- `GatewayNotFoundError` (type `not_found`) is returned for unknown Gateway resources (e.g. an async batch/video job id) and is distinct from `GatewayModelNotFoundError`, which is model-specific.

```go
var gatewayErr gatewayerrors.GatewayError
if errors.As(err, &gatewayErr) {
    log.Printf("gateway type=%s status=%d retryable=%v",
        gatewayErr.GetType(),
        gatewayErr.GetStatusCode(),
        gatewayErr.IsRetryable(),
    )
}
```

The gateway provider also returns standard provider errors:

- `AuthenticationError`: Invalid or missing API key
- `RateLimitError`: Rate limit exceeded
- `InvalidRequestError`: Invalid request parameters
- `APIError`: General API errors

```go
import "github.com/digitallysavvy/go-ai/pkg/provider/errors"

opts.Model = model
result, err := ai.GenerateText(ctx, opts)
if err != nil {
    switch e := err.(type) {
    case *errors.AuthenticationError:
        log.Printf("Authentication failed: %v", e)
    case *errors.RateLimitError:
        log.Printf("Rate limit exceeded: %v", e)
    default:
        log.Printf("Error: %v", err)
    }
}
```

## Examples

See the `examples/providers/gateway/` directory for complete examples:

- `basic/`: Basic gateway usage
- `parallel-search/`: Using Parallel Search tool
- `zero-retention/`: Zero data retention mode
- `model-routing/`: Model routing and failover

## License

Apache-2.0
