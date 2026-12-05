package ai

import (
	"context"
	"fmt"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	retryutil "github.com/digitallysavvy/go-ai/pkg/internal/retry"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// withEmbedRetry runs fn with the TS retry policy used by embed/embedMany/
// rerank: exponential backoff starting at 2s (factor 2), respecting
// retry-after(-ms) headers, retrying only retryable provider errors
// (HTTP 408/409/429/5xx). maxRetries <= 0 runs fn once.
func withEmbedRetry(ctx context.Context, maxRetries int, fn func(ctx context.Context) error) error {
	if maxRetries <= 0 {
		return fn(ctx)
	}
	return retryutil.Do(ctx, retryutil.Config{
		MaxRetries:   maxRetries,
		InitialDelay: 2 * time.Second,
		Multiplier:   2,
		Jitter:       false,
		ShouldRetry:  isGatewayCallRetryable,
	}, fn)
}

// embedManyCalls performs the model calls of EmbedMany (split, parallelized,
// retried and validated) and aggregates the results. Mirrors the body of the
// TS embedMany try-block.
//
// usageMissing reports whether any model call sent no usage. TS sums
// `modelResponse.usage ?? { tokens: NaN }`, so its total is NaN then and the
// root span drops ai.usage.tokens; the Go result keeps the v0.5.2 sum of the
// reported calls (coordinator ruling, round 87e: S6 for the result, TS for
// telemetry).
func embedManyCalls(ctx context.Context, opts EmbedManyOptions, callID string, maxRetries int) (_ *EmbedManyResult, usageMissing bool, _ error) {
	model := opts.Model
	maxEmbeddingsPerCall := model.MaxEmbeddingsPerCall()
	maxInputBytesPerCall := 0
	if m, ok := model.(provider.EmbeddingModelMaxInputBytesPerCall); ok {
		maxInputBytesPerCall = m.MaxInputBytesPerCall()
	}
	hasEmbeddingLimit := maxEmbeddingsPerCall > 0
	hasInputByteLimit := maxInputBytesPerCall > 0

	callModel := func(callCtx context.Context, values []string, providerOptions map[string]interface{}) (*types.EmbeddingsResult, error) {
		var result *types.EmbeddingsResult
		err := withEmbedRetry(callCtx, maxRetries, func(attemptCtx context.Context) error {
			embedCallID := newCallID()
			telemetry.FireOnEmbedStart(attemptCtx, telemetry.EmbeddingModelCallStartEvent{
				Settings:      opts.ExperimentalTelemetry,
				CallID:        callID,
				EmbedCallID:   embedCallID,
				OperationID:   "ai.embedMany.doEmbed",
				ModelProvider: model.Provider(),
				ModelID:       model.ModelID(),
				Values:        values,
				Dimensions:    opts.Dimensions,
			})
			res, err := model.DoEmbedMany(attemptCtx, values, &provider.EmbedModelOptions{
				ProviderOptions: providerOptions,
				Headers:         opts.Headers,
				Dimensions:      opts.Dimensions,
			})
			if err != nil {
				// TS embedMany()'s try/catch rethrows the doEmbed error
				// unmodified (`catch (error) { ...; throw error; }`) — no
				// "batch embedding failed: " message wrapping. Once retries
				// are exhausted, the caller sees exactly the RetryError the
				// retry utility builds around this raw error.
				//
				// Close THIS attempt's span immediately, with error status, so
				// a later retry attempt's success doesn't leave it open forever
				// (OnEnd never sweeps leftover per-attempt spans — see the doc
				// comment on EmbeddingModelCallEndEvent).
				telemetry.FireOnEmbedEnd(attemptCtx, telemetry.EmbeddingModelCallEndEvent{
					Settings:      opts.ExperimentalTelemetry,
					CallID:        callID,
					EmbedCallID:   embedCallID,
					OperationID:   "ai.embedMany.doEmbed",
					ModelProvider: model.Provider(),
					ModelID:       model.ModelID(),
					Values:        values,
					Error:         err,
				})
				return err
			}
			if res == nil {
				res = &types.EmbeddingsResult{}
			}
			telemetry.FireOnEmbedEnd(attemptCtx, telemetry.EmbeddingModelCallEndEvent{
				Settings:      opts.ExperimentalTelemetry,
				CallID:        callID,
				EmbedCallID:   embedCallID,
				OperationID:   "ai.embedMany.doEmbed",
				ModelProvider: model.Provider(),
				ModelID:       model.ModelID(),
				Values:        values,
				Embeddings:    res.Embeddings,
				Usage:         res.Usage,
			})
			result = res
			return nil
		})
		if err != nil {
			return nil, err
		}
		// TS 0f2281e: reject responses whose count does not match the values.
		if err := validateEmbeddingCount(result.Embeddings, values); err != nil {
			return nil, err
		}
		return result, nil
	}

	if !hasEmbeddingLimit && !hasInputByteLimit {
		result, err := callModel(ctx, opts.Inputs, opts.ProviderOptions)
		if err != nil {
			return nil, false, err
		}
		return &EmbedManyResult{
			Embeddings:       result.Embeddings,
			Usage:            result.Usage,
			Warnings:         warningsOrEmpty(result.Warnings),
			ProviderMetadata: result.ProviderMetadata,
			Responses:        embeddingResponsesOrPlaceholder(result.Responses),
		}, embeddingUsageAbsent(result.Usage), nil
	}

	valueChunks := splitByEmbeddingLimits(opts.Inputs, maxEmbeddingsPerCall, maxInputBytesPerCall)
	transformer, _ := model.(provider.EmbeddingModelProviderOptionsTransformer)

	parallelism := 1
	if model.SupportsParallelCalls() {
		parallelism = opts.MaxParallelCalls
		if parallelism < 0 {
			return nil, false, &providererrors.InvalidArgumentError{
				Field:   "chunkSize",
				Value:   parallelism,
				Message: "chunkSize must be greater than 0",
			}
		}
		if parallelism == 0 {
			parallelism = len(valueChunks) // TS default: Infinity
		}
	}

	out := &EmbedManyResult{
		Embeddings: make([][]float64, 0, len(opts.Inputs)),
		Warnings:   []types.Warning{},
		Responses:  []types.EmbeddingResponse{},
	}
	// TS sums usage.tokens over the chunks, with NaN for a chunk without
	// usage (`modelResponse.usage ?? { tokens: NaN }`), so one such chunk
	// makes the total NaN (dropped from telemetry: usageMissing), a reported
	// 0 survives only when every chunk reported usage, and zero chunks give
	// 0. Reported is therefore an AND, true for zero chunks. Tokens keeps
	// the v0.5.2 sum of the reported chunks and never becomes NaN (S6:
	// callers sum and json.Marshal it).
	out.Usage.Reported = true

	nextStartIndex := 0
	for groupStart := 0; groupStart < len(valueChunks); groupStart += parallelism {
		groupEnd := groupStart + parallelism
		if groupEnd > len(valueChunks) {
			groupEnd = len(valueChunks)
		}
		group := valueChunks[groupStart:groupEnd]

		// Resolve per-batch provider options before any call of the group (and
		// before the retry loop) so value/content alignment is fixed per batch
		// and invalid alignment fails before requests are sent.
		groupOptions := make([]map[string]interface{}, len(group))
		for i, chunk := range group {
			startIndex := nextStartIndex
			nextStartIndex += len(chunk)
			groupOptions[i] = opts.ProviderOptions
			if transformer != nil {
				transformed, err := transformer.TransformEmbeddingProviderOptions(ctx, provider.EmbeddingProviderOptionsTransformInput{
					ProviderOptions: opts.ProviderOptions,
					Values:          opts.Inputs,
					StartIndex:      startIndex,
					EndIndex:        startIndex + len(chunk),
				})
				if err != nil {
					return nil, false, err
				}
				groupOptions[i] = transformed
			}
		}

		results := make([]*types.EmbeddingsResult, len(group))
		if len(group) == 1 {
			res, err := callModel(ctx, group[0], groupOptions[0])
			if err != nil {
				return nil, false, err
			}
			results[0] = res
		} else {
			// TS Promise.all rejects with the first failure in time, not
			// the lowest batch index, as soon as it happens. The siblings
			// are not cancelled (TS does not abort them either): they run
			// to completion on their own (bounded by ctx) and their results
			// are dropped. The channel is buffered so they never block.
			type batchOutcome struct {
				index  int
				result *types.EmbeddingsResult
				err    error
			}
			outcomes := make(chan batchOutcome, len(group))
			for i := range group {
				i := i
				var res *types.EmbeddingsResult
				var err error
				guard.Go("embedding model", func() { res, err = callModel(ctx, group[i], groupOptions[i]) }, func(fault *guard.Fault) {
					failure := faultErr(fault)
					if failure != nil {
						res, err = nil, failure
					}
					outcomes <- batchOutcome{index: i, result: res, err: err}
				})
			}
			for range group {
				o := <-outcomes
				if o.err != nil {
					return nil, false, o.err
				}
				results[o.index] = o.result
			}
		}

		for _, result := range results {
			out.Embeddings = append(out.Embeddings, result.Embeddings...)
			out.Warnings = append(out.Warnings, result.Warnings...)
			out.Responses = append(out.Responses, embeddingResponsesOrPlaceholder(result.Responses)...)
			if embeddingUsageAbsent(result.Usage) {
				usageMissing = true
			}
			out.Usage.Tokens += result.Usage.Tokens
			out.Usage.InputTokens += result.Usage.InputTokens
			out.Usage.TotalTokens += result.Usage.TotalTokens
			out.Usage.Reported = out.Usage.Reported && result.Usage.Reported
			out.ProviderMetadata = mergeEmbeddingProviderMetadata(out.ProviderMetadata, result.ProviderMetadata)
		}
	}

	return out, usageMissing, nil
}

// embeddingUsageAbsent reports whether a model call sent no usage (TS
// `usage` undefined): the provider did not mark it Reported and every
// counter is zero. A v0.5.2 custom model that leaves Reported false but
// fills a counter reported usage.
func embeddingUsageAbsent(u types.EmbeddingUsage) bool {
	return !u.Reported && u.Tokens == 0 && u.InputTokens == 0 && u.TotalTokens == 0
}

// embeddingResponsesOrPlaceholder keeps one response entry per model call
// (TS pushes `response` even when a provider returns none).
func embeddingResponsesOrPlaceholder(responses []types.EmbeddingResponse) []types.EmbeddingResponse {
	if len(responses) == 0 {
		return []types.EmbeddingResponse{{}}
	}
	return responses
}

// mergeEmbeddingProviderMetadata shallow-merges metadata per provider key,
// later calls overriding earlier ones (TS embedMany chunked path).
func mergeEmbeddingProviderMetadata(dst, src map[string]interface{}) map[string]interface{} {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]interface{}, len(src))
	}
	for providerName, metadata := range src {
		srcMap, srcOK := metadata.(map[string]interface{})
		dstMap, dstOK := dst[providerName].(map[string]interface{})
		if !srcOK || !dstOK {
			if srcOK {
				cp := make(map[string]interface{}, len(srcMap))
				for k, v := range srcMap {
					cp[k] = v
				}
				dst[providerName] = cp
			} else {
				dst[providerName] = metadata
			}
			continue
		}
		merged := make(map[string]interface{}, len(dstMap)+len(srcMap))
		for k, v := range dstMap {
			merged[k] = v
		}
		for k, v := range srcMap {
			merged[k] = v
		}
		dst[providerName] = merged
	}
	return dst
}

func validateEmbeddingCount(embeddings [][]float64, values []string) error {
	if len(embeddings) != len(values) {
		data := embeddings
		if data == nil {
			data = [][]float64{}
		}
		return providererrors.NewInvalidResponseDataError(data,
			fmt.Sprintf("Expected %d embeddings, but received %d.", len(values), len(embeddings)))
	}
	return nil
}

// splitByEmbeddingLimits splits values into batches that respect both the
// per-call embedding count and the cumulative UTF-8 byte budget. A single
// value larger than the byte budget is sent by itself. Limits <= 0 mean
// "unlimited" (Go interface convention; TS uses Infinity).
func splitByEmbeddingLimits(values []string, maxEmbeddingsPerCall, maxInputBytesPerCall int) [][]string {
	if len(values) == 0 {
		return [][]string{}
	}
	var chunks [][]string
	var current []string
	currentBytes := 0
	for _, value := range values {
		inputBytes := len(value) // Go strings are UTF-8 encoded
		if len(current) > 0 &&
			((maxEmbeddingsPerCall > 0 && len(current) >= maxEmbeddingsPerCall) ||
				(maxInputBytesPerCall > 0 && currentBytes+inputBytes > maxInputBytesPerCall)) {
			chunks = append(chunks, current)
			current = nil
			currentBytes = 0
		}
		current = append(current, value)
		currentBytes += inputBytes
	}
	return append(chunks, current)
}
