package ai

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

// DecideUsage reports token usage for an ExperimentalDecide call.
type DecideUsage struct {
	InputTokens  *int
	OutputTokens *int
	TotalTokens  *int
}

// DecideResponse carries response metadata for an ExperimentalDecide call.
type DecideResponse struct {
	ID        string
	Timestamp time.Time
	ModelID   string
	Headers   map[string]string
	Body      interface{}
}

// DecideOnStartEvent is emitted before calling the decision model.
type DecideOnStartEvent struct {
	// CallID is a unique identifier for this decide call.
	CallID string
	// OperationID is the canonical operation name ("ai.decide").
	OperationID string
	// RuntimeContext is the user-defined runtime context passed via options.
	RuntimeContext interface{}
	Provider       string
	ModelID        string
	State          interface{}
	Questions      map[string]provider.DecisionQuestion
	// MaxOutputTokens is the maximum number of output tokens requested.
	MaxOutputTokens *int
	// Reasoning is the reasoning effort requested.
	Reasoning       *types.ReasoningLevel
	MaxRetries      int
	Headers         map[string]string
	ProviderOptions map[string]interface{}
}

// DecideOnEndEvent is emitted after the decide operation completes
// successfully.
type DecideOnEndEvent struct {
	DecideOnStartEvent
	Answers          map[string]provider.DecisionAnswer
	Usage            DecideUsage
	Warnings         []types.Warning
	Rounding         *provider.DecisionRounding
	ProviderMetadata map[string]interface{}
	Response         DecideResponse
}

// DecideResult is returned by ExperimentalDecide.
type DecideResult struct {
	// Answers has exactly one typed answer per question, keyed by question ID.
	Answers          map[string]provider.DecisionAnswer
	Usage            DecideUsage
	Warnings         []types.Warning
	Rounding         *provider.DecisionRounding
	ProviderMetadata map[string]interface{}
	Response         DecideResponse
}

// DecideOptions are options for ExperimentalDecide.
type DecideOptions struct {
	// Model is a provider.DecisionModel instance (or a deprecated
	// provider.EvaluationModel), or a string ID resolved via DecisionProvider,
	// then Provider, then the SetDefaultProvider provider, then the AI
	// Gateway.
	Model interface{}

	// DecisionProvider resolves a string Model ID to a DecisionModel. It
	// takes precedence over Provider. When both are nil and Model is a
	// string, resolution falls back to the SetDefaultProvider provider, then
	// the AI Gateway (mirrors TypeScript:
	// `(globalThis.AI_SDK_DEFAULT_PROVIDER ?? gateway).decisionModel(id)`).
	DecisionProvider provider.DecisionModelProvider

	// Provider resolves a string Model ID through the pre-rename
	// EvaluationModel factory. It is used only when DecisionProvider is nil;
	// a value that also implements provider.DecisionModelProvider is resolved
	// through DecisionModel (TS `decisionModel ?? evaluationModel`).
	//
	// Deprecated: use DecisionProvider.
	Provider provider.EvaluationModelProvider //nolint:staticcheck // v0.5.2 field type, kept for compatibility

	// State is the shared state: a string, a JSON object
	// (map[string]interface{}), or an ordered []provider.DecisionStatePart of
	// text, file, and json parts. For compatibility with the pre-multimodal
	// API, a JSON array ([]interface{}) is accepted and sent as one json part.
	State interface{}

	// Questions maps question ID -> question.
	Questions map[string]provider.DecisionQuestion

	// QuestionOrder and CriteriaOrder optionally carry the insertion order
	// of Questions and of each choice question's criteria keys (Go maps are
	// unordered; TS objects are not). They are forwarded to the model, which
	// uses them where it sends the questions in order. Nil keeps sorted order.
	QuestionOrder []string
	CriteriaOrder map[string][]string

	// MaxOutputTokens is the maximum number of output tokens for models that
	// support it. Must be an integer >= 1.
	MaxOutputTokens *int

	// Reasoning is the reasoning effort for models that support it.
	// Language-model adapters default to none.
	Reasoning *types.ReasoningLevel

	// MaxRetries is the maximum number of retries for transient provider
	// failures. Defaults to 2.
	MaxRetries      *int
	Headers         map[string]string
	ProviderOptions map[string]interface{}

	// ExperimentalDownload downloads the URL-backed file parts of State. It
	// is required for them: without it a remote file fails with a
	// DownloadError, and the call never falls back to the default
	// downloader (TS experimental_download). Use CreateDownload with a
	// DNS-protected transport for untrusted URLs.
	ExperimentalDownload DownloadFunction

	Telemetry             *TelemetrySettings
	ExperimentalTelemetry *TelemetrySettings

	// RuntimeContext is user-defined runtime context for this call. Treat as
	// immutable.
	RuntimeContext interface{}

	// OnStart is called when the decide operation begins.
	OnStart func(DecideOnStartEvent)
	// OnEnd is called when the decide operation completes successfully.
	OnEnd func(DecideOnEndEvent)
}

// ExperimentalDecide decides typed questions against one shared state.
// Experimental: may change in patch releases.
func ExperimentalDecide(ctx context.Context, opts DecideOptions) (*DecideResult, error) {
	model, err := resolveDecisionModel(opts.Model, decisionResolver(opts))
	if err == nil {
		model, err = checkDecisionModelVersion(model)
	}
	if err != nil {
		return nil, err
	}

	if opts.MaxOutputTokens != nil && *opts.MaxOutputTokens < 1 {
		return nil, &providererrors.InvalidArgumentError{
			Field:   "maxOutputTokens",
			Message: "maxOutputTokens must be >= 1",
			Value:   *opts.MaxOutputTokens,
		}
	}
	// TS takes any JSON array or object: typed Go containers ([]string
	// score levels, map[string]string options) are read as their JSON form.
	opts.Questions = provider.DecisionQuestionsJSON(opts.Questions)
	// TS decide destructures `providerOptions = {}`: the model and the
	// lifecycle events see an empty object, so the gateway sends
	// `"providerOptions":{}` when the caller passed none.
	if opts.ProviderOptions == nil {
		opts.ProviderOptions = map[string]interface{}{}
	}
	if err := validateDecisionInput(opts.State, opts.Questions, opts.QuestionOrder); err != nil {
		return nil, err
	}

	supported := make(map[string]struct{}, len(model.SupportedQuestionTypes()))
	for _, t := range model.SupportedQuestionTypes() {
		supported[t] = struct{}{}
	}
	for _, id := range orderedQuestionIDs(opts.Questions, opts.QuestionOrder) {
		q := opts.Questions[id]
		if _, ok := supported[q.Type]; !ok {
			return nil, &providererrors.DecisionUnsupportedQuestionTypeError{
				QuestionID:   id,
				QuestionType: q.Type,
				Provider:     model.Provider(),
				ModelID:      model.ModelID(),
			}
		}
	}

	if err := validateMaxRetries(opts.MaxRetries); err != nil {
		return nil, err
	}
	resolvedMaxRetries := preparedMaxRetries(opts.MaxRetries)

	telemetrySettings := effectiveTelemetrySettings(opts.Telemetry, opts.ExperimentalTelemetry)

	callID := newCallID()
	startEvent := DecideOnStartEvent{
		CallID:          callID,
		OperationID:     "ai.decide",
		RuntimeContext:  opts.RuntimeContext,
		Provider:        model.Provider(),
		ModelID:         model.ModelID(),
		State:           opts.State,
		Questions:       opts.Questions,
		MaxOutputTokens: opts.MaxOutputTokens,
		Reasoning:       opts.Reasoning,
		MaxRetries:      resolvedMaxRetries,
		Headers:         opts.Headers,
		ProviderOptions: opts.ProviderOptions,
	}

	// Root "ai.decide" span. Mirrors TypeScript's restricted telemetry
	// dispatcher (packages/ai/src/decide/restricted-telemetry-dispatcher.ts):
	// decide's onStart/onEnd are routed to
	// experimental_onDecideStart/End instead of the generic dispatcher used
	// by generateText/embed/etc, so registered integrations decide how (and
	// whether) to create spans — core never touches OTel directly.
	telemetryStartEvent := telemetry.DecideStartEvent{
		Settings:       telemetrySettings,
		CallID:         callID,
		OperationID:    "ai.decide",
		ModelProvider:  model.Provider(),
		ModelID:        model.ModelID(),
		RuntimeContext: telemetryRuntimeContext(telemetrySettings, opts.RuntimeContext),
		State:          opts.State,
		Questions:      opts.Questions,
		MaxRetries:     resolvedMaxRetries,
		Headers:        opts.Headers,
		// TS DecideStartEvent maxOutputTokens / reasoning / providerOptions.
		MaxOutputTokens: opts.MaxOutputTokens,
		Reasoning:       opts.Reasoning,
		ProviderOptions: opts.ProviderOptions,
	}
	// TS notify([onStart, telemetry.onStart]) starts the user callback
	// first; OnStart takes no context, so nothing depends on the span.
	if opts.OnStart != nil {
		_ = guard.Call("callback", func() { opts.OnStart(startEvent) })
	}
	ctx = telemetry.FireOnDecideStart(ctx, telemetryStartEvent)

	headers := version.WithUserAgentSuffix(opts.Headers, version.UserAgent())

	// Resolve file URLs to inline data; the model-call events and the model
	// see the prepared parts (mirrors prepareDecisionState in decide.ts).
	preparedState, err := prepareDecisionState(ctx, opts.State, opts.ExperimentalDownload)
	if err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, Error: err, CallID: callID})
		return nil, err
	}

	// Nested "ai.decide.doDecide" model-call event, wrapping the whole
	// retry loop for the underlying model call, mirrors the modelCallEvent
	// notify pair (experimental_onDecisionModelCallStart/End) in decide.ts.
	telemetry.FireOnDecisionModelCallStart(ctx, telemetry.DecisionModelCallStartEvent{
		Settings:      telemetrySettings,
		CallID:        callID,
		OperationID:   "ai.decide.doDecide",
		ModelProvider: model.Provider(),
		ModelID:       model.ModelID(),
		State:         preparedState,
		Questions:     opts.Questions,
	})

	var result *provider.DecisionResult
	err = withEmbedRetry(ctx, resolvedMaxRetries, func(callCtx context.Context) error {
		// TS abortSignal?.throwIfAborted() before every attempt: it throws
		// signal.reason (context.Cause).
		if err := context.Cause(callCtx); err != nil {
			return err
		}
		res, callErr := model.DoDecide(callCtx, provider.DecisionCallOptions{
			State:           preparedState,
			Questions:       opts.Questions,
			QuestionOrder:   opts.QuestionOrder,
			CriteriaOrder:   opts.CriteriaOrder,
			MaxOutputTokens: opts.MaxOutputTokens,
			Reasoning:       opts.Reasoning,
			Headers:         headers,
			ProviderOptions: opts.ProviderOptions,
		})
		if callErr != nil {
			return callErr
		}
		result = res
		return nil
	})
	if err != nil {
		// experimental_onDecisionModelCallEnd is never notified on this
		// path (mirrors decide.ts); the registered integration is
		// responsible for defensively closing any nested span it opened at
		// OnDecisionModelCallStart when it receives this CallID.
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, Error: err, CallID: callID})
		return nil, err
	}

	// TS abortSignal?.throwIfAborted() after the model call (signal.reason).
	if err := context.Cause(ctx); err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, Error: err, CallID: callID})
		return nil, err
	}

	if result == nil {
		// TS reads result.answers right here, so a model that resolves
		// without a result fails the call (a TypeError there) instead of
		// crashing it.
		err := fmt.Errorf("decision model %s/%s returned no result", model.Provider(), model.ModelID())
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, Error: err, CallID: callID})
		return nil, err
	}
	if err := validateDecisionAnswers(opts.Questions, opts.QuestionOrder, result.Answers, result.Rounding); err != nil {
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, Error: err, CallID: callID})
		return nil, err
	}

	// Refusals are valid answers for the model but not for the caller: fail
	// without retrying, before the model-call end event (mirrors decide.ts).
	// TS Object.keys(questions) order: QuestionOrder, then the rest sorted.
	var refused []string
	for _, id := range orderedQuestionIDs(opts.Questions, opts.QuestionOrder) {
		if result.Answers[id].Type == "refusal" {
			refused = append(refused, id)
		}
	}
	if len(refused) > 0 {
		err := &providererrors.DecisionRefusalError{QuestionIDs: refused, Provider: model.Provider(), ModelID: model.ModelID()}
		telemetry.FireOnError(ctx, telemetry.TelemetryErrorEvent{Settings: telemetrySettings, Error: err, CallID: callID})
		return nil, err
	}

	usage := DecideUsage{}
	if result.Usage != nil {
		usage.InputTokens = result.Usage.InputTokens
		usage.OutputTokens = result.Usage.OutputTokens
		if result.Usage.InputTokens != nil && result.Usage.OutputTokens != nil {
			total := *result.Usage.InputTokens + *result.Usage.OutputTokens
			usage.TotalTokens = &total
		}
	}

	var modelResponseID, modelResponseModelID string
	if result.Response != nil {
		modelResponseID = result.Response.ID
		modelResponseModelID = result.Response.ModelID
	}

	// Mirrors experimental_onDecisionModelCallEnd: ai.decision.answers is
	// output-gated; usage and providerMetadata are unconditional. The usage
	// is the model's as returned (TS `{...modelCallEvent, ...result}`): the
	// total is added only for the decide end event and the result.
	telemetry.FireOnDecisionModelCallEnd(ctx, telemetry.DecisionModelCallEndEvent{
		DecisionModelCallStartEvent: telemetry.DecisionModelCallStartEvent{
			Settings:      telemetrySettings,
			CallID:        callID,
			OperationID:   "ai.decide.doDecide",
			ModelProvider: model.Provider(),
			ModelID:       model.ModelID(),
			State:         preparedState,
			Questions:     opts.Questions,
		},
		Answers:          result.Answers,
		Usage:            telemetryUsageFromDecideUsage(DecideUsage{InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens}),
		ProviderMetadata: result.ProviderMetadata,
		ResponseID:       modelResponseID,
		ResponseModelID:  modelResponseModelID,
		Warnings:         result.Warnings,
		Rounding:         nilIfNilPtr(result.Rounding),
		Response:         nilIfNilPtr(result.Response),
	})

	logModelWarnings(result.Warnings, model.Provider(), model.ModelID())

	response := DecideResponse{ModelID: model.ModelID(), Timestamp: time.Now()}
	if result.Response != nil {
		if result.Response.ID != "" {
			response.ID = result.Response.ID
		}
		if !result.Response.Timestamp.IsZero() {
			response.Timestamp = result.Response.Timestamp
		}
		if result.Response.ModelID != "" {
			response.ModelID = result.Response.ModelID
		}
		response.Headers = result.Response.Headers
		response.Body = result.Response.Body
	}

	evalResult := &DecideResult{
		Answers:          result.Answers,
		Usage:            usage,
		Warnings:         warningsOrEmpty(result.Warnings),
		Rounding:         result.Rounding,
		ProviderMetadata: result.ProviderMetadata,
		Response:         response,
	}

	// TS notify([onEnd, telemetry.onEnd]): the user callback first.
	if opts.OnEnd != nil {
		endEvent := DecideOnEndEvent{
			DecideOnStartEvent: startEvent,
			Answers:            evalResult.Answers,
			Usage:              evalResult.Usage,
			Warnings:           evalResult.Warnings,
			Rounding:           evalResult.Rounding,
			ProviderMetadata:   evalResult.ProviderMetadata,
			Response:           evalResult.Response,
		}
		_ = guard.Call("callback", func() { opts.OnEnd(endEvent) })
	}

	// Mirrors onDecideOperationEnd: ai.decision.answers is also recorded
	// on the root span, output-gated, and the root span is ended.
	// The end event carries every start field (TS `{ ...startEvent,
	// ...decisionResult }`), including state, questions, maxRetries, headers.
	telemetry.FireOnDecideEnd(ctx, telemetry.DecideEndEvent{
		DecideStartEvent: telemetryStartEvent,
		Answers:          evalResult.Answers,
		Usage:            telemetryUsageFromDecideUsage(evalResult.Usage),
		Warnings:         evalResult.Warnings,
		Rounding:         nilIfNilPtr(evalResult.Rounding),
		ProviderMetadata: evalResult.ProviderMetadata,
		Response:         evalResult.Response,
	})

	return evalResult, nil
}

// nilIfNilPtr gives a nil interface for a nil pointer, so a telemetry
// field typed interface{} is nil where TS's is undefined.
func nilIfNilPtr[T any](p *T) interface{} {
	if p == nil {
		return nil
	}
	return p
}

func telemetryUsageFromDecideUsage(u DecideUsage) telemetry.TelemetryUsage {
	toInt64 := func(v *int) *int64 {
		if v == nil {
			return nil
		}
		out := int64(*v)
		return &out
	}
	return telemetry.TelemetryUsage{
		InputTokens:  toInt64(u.InputTokens),
		OutputTokens: toInt64(u.OutputTokens),
		TotalTokens:  toInt64(u.TotalTokens),
	}
}

// decisionResolver picks the provider that resolves a string Model:
// DecisionProvider, else the deprecated Provider, else nil (the AI Gateway).
func decisionResolver(opts DecideOptions) provider.DecisionModelProvider {
	if opts.DecisionProvider != nil {
		return opts.DecisionProvider
	}
	if opts.Provider != nil { //nolint:staticcheck // deprecated compatibility path
		return provider.AdaptEvaluationModelProvider(opts.Provider) //nolint:staticcheck // deprecated compatibility path
	}
	return nil
}

// ResolveDecisionModel resolves a decision model the way ExperimentalDecide
// does for DecideOptions.Model with no DecisionProvider or Provider: an
// instance (or a deprecated provider.EvaluationModel, adapted) is checked
// (specification version "v4") and returned, a string ID goes to the
// SetDefaultProvider provider, then the AI Gateway. The registry and custom
// providers use it for their aliases. Experimental.
func ResolveDecisionModel(model interface{}) (provider.DecisionModel, error) {
	m, err := resolveDecisionModel(model, nil)
	if err != nil {
		return nil, err
	}
	return checkDecisionModelVersion(m)
}

// resolveDecisionModel resolves model (a provider.DecisionModel instance
// or a string ID) using resolver, falling back to the AI Gateway when
// resolver is nil and model is a string, through the SetDefaultProvider
// provider when one is set. Mirrors TypeScript's resolveDecisionModel.
func resolveDecisionModel(model interface{}, resolver provider.DecisionModelProvider) (provider.DecisionModel, error) {
	switch v := model.(type) {
	case provider.DecisionModel:
		if v == nil {
			return nil, &providererrors.InvalidArgumentError{Field: "model", Message: "model is required"}
		}
		return v, nil
	case provider.EvaluationModel: //nolint:staticcheck // deprecated compatibility path
		// Deprecated pre-rename model (DoEvaluate): adapt it, like TS's
		// legacy-model adapter in resolveDecisionModel.
		if v == nil {
			return nil, &providererrors.InvalidArgumentError{Field: "model", Message: "model is required"}
		}
		return provider.AdaptEvaluationModel(v), nil //nolint:staticcheck // deprecated compatibility path
	case string:
		if resolver == nil {
			defaultResolver, err := defaultDecisionResolver(v)
			if err != nil {
				return nil, err
			}
			resolver = defaultResolver
		}
		if resolver == nil {
			gw, err := gateway.Gateway()
			if err != nil {
				return nil, fmt.Errorf("failed to resolve the default AI Gateway provider for decision: %w", err)
			}
			resolver = gw
		}
		resolved, err := resolver.DecisionModel(v)
		if err != nil {
			return nil, err
		}
		if resolved == nil {
			// TS: NoSuchModelError({ modelId, modelType: 'decisionModel' }).
			return nil, providererrors.NewNoSuchModelError(v, "decisionModel")
		}
		return resolved, nil
	case nil:
		return nil, &providererrors.InvalidArgumentError{Field: "model", Message: "model is required"}
	default:
		return nil, &providererrors.InvalidArgumentError{
			Field:   "model",
			Message: "model must be a provider.DecisionModel instance or a string ID",
		}
	}
}

// --- Validation (mirrors TypeScript's decide/validate-decision.ts) ---

func isDecisionRecord(value interface{}) (map[string]interface{}, bool) {
	m, ok := value.(map[string]interface{})
	return m, ok
}

// isJSONCompatible reports whether value is JSON-compatible. The optional
// argument is the set of containers already found compatible (decisionJSONRef
// with done set): a value that shares one container by many paths (a Go
// caller can build one) is checked once per container, not once per path. A
// caller passes none.
func isJSONCompatible(value interface{}, memo ...map[decisionJSONRef]bool) bool {
	if value == nil {
		return true
	}
	var done map[decisionJSONRef]bool
	if len(memo) > 0 {
		done = memo[0]
	} else {
		done = map[decisionJSONRef]bool{}
	}
	switch v := value.(type) {
	case string, bool:
		return true
	case float32:
		return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	case []interface{}:
		key := decisionJSONRef{ptr: reflect.ValueOf(v).Pointer(), len: len(v), done: true}
		if len(v) > 0 && done[key] {
			return true
		}
		for _, item := range v {
			if !isJSONCompatible(item, done) {
				return false
			}
		}
		if len(v) > 0 {
			done[key] = true
		}
		return true
	case map[string]interface{}:
		key := decisionJSONRef{ptr: reflect.ValueOf(v).Pointer(), len: -1, done: true}
		if len(v) > 0 && done[key] {
			return true
		}
		for _, item := range v {
			if !isJSONCompatible(item, done) {
				return false
			}
		}
		if len(v) > 0 {
			done[key] = true
		}
		return true
	default:
		return false
	}
}

// isSerializableDecisionJSON reports whether value has only finite numbers
// and no cycles (TS isSerializableJSON, validate-decision.ts 19-38: the JSON
// constraints types cannot express). Go values have no array holes. Values
// that are referenced more than once without forming a cycle are allowed.
// Other value kinds are left to the structural checks below.
func isSerializableDecisionJSON(value interface{}) bool {
	return serializableDecisionJSON(value, map[decisionJSONRef]bool{})
}

// decisionJSONRef identifies a map or slice value on the ancestor path. A
// slice is identified by its first element and length, so a shorter view of
// the same array is a different value.
type decisionJSONRef struct {
	ptr uintptr
	len int
	// done marks a container whose check finished clean (never on the path):
	// a shared container is then checked once, not once per path.
	done bool
}

func serializableDecisionJSON(value interface{}, ancestors map[decisionJSONRef]bool) bool {
	switch v := value.(type) {
	case float32:
		return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case []interface{}:
		if len(v) == 0 {
			return true
		}
		key := decisionJSONRef{ptr: reflect.ValueOf(v).Pointer(), len: len(v)}
		doneKey := decisionJSONRef{ptr: key.ptr, len: key.len, done: true}
		if ancestors[doneKey] {
			return true
		}
		if ancestors[key] {
			return false
		}
		ancestors[key] = true
		defer delete(ancestors, key)
		for _, item := range v {
			if !serializableDecisionJSON(item, ancestors) {
				return false
			}
		}
		ancestors[doneKey] = true
	case map[string]interface{}:
		if v == nil {
			return true
		}
		key := decisionJSONRef{ptr: reflect.ValueOf(v).Pointer(), len: -1}
		doneKey := decisionJSONRef{ptr: key.ptr, len: -1, done: true}
		if ancestors[doneKey] {
			return true
		}
		if ancestors[key] {
			return false
		}
		ancestors[key] = true
		defer delete(ancestors, key)
		for _, item := range v {
			if !serializableDecisionJSON(item, ancestors) {
				return false
			}
		}
		ancestors[doneKey] = true
	}
	return true
}

// decisionStateJSON is the JSON content of a decision state: the values of
// its json parts, or the state itself (TS validateDecisionInput stateJSON).
func decisionStateJSON(state interface{}) interface{} {
	parts, ok := state.([]provider.DecisionStatePart)
	if !ok {
		return state
	}
	values := make([]interface{}, 0, len(parts))
	for _, part := range parts {
		if part.Type == "json" {
			values = append(values, part.Value)
		}
	}
	return values
}

const (
	invalidDecisionStateJSONMessage    = "JSON content must not contain non-finite numbers, cycles, or array holes"
	invalidDecisionQuestionJSONMessage = "instructions and criteria must not contain non-finite numbers, cycles, or array holes"
)

// isDecisionInput reports whether value is a JSON-compatible string,
// map[string]interface{}, or []interface{} (mirrors TypeScript's isInput).
func isDecisionInput(value interface{}) bool {
	switch value.(type) {
	case string:
		return true
	case []interface{}, map[string]interface{}:
		return isJSONCompatible(value)
	default:
		return false
	}
}

// invalidDecisionInput is TS invalidInput: the rejected argument is the
// error's value.
func invalidDecisionInput(field string, value interface{}, message string) error {
	return &providererrors.InvalidArgumentError{Field: field, Value: value, Message: message}
}

// validateDecisionInput mirrors TypeScript's validateDecisionInput.
//
// TS b6b9dcaec7 dropped the input checks its types guarantee; Go types do
// not guarantee them, so Go keeps them (with their texts) after the
// serializable-JSON checks TS kept, which run first and so also keep the
// structural checks from recursing into a cycle.
func validateDecisionInput(state interface{}, questions map[string]provider.DecisionQuestion, order []string) error {
	if !isSerializableDecisionJSON(decisionStateJSON(state)) {
		return invalidDecisionInput("state", state, invalidDecisionStateJSONMessage)
	}
	if err := validateDecisionState(state); err != nil {
		return err
	}
	if len(questions) == 0 {
		return invalidDecisionInput("questions", questions, "must be a nonempty question map")
	}

	for _, id := range orderedQuestionIDs(questions, order) {
		q := questions[id]
		field := fmt.Sprintf("questions.%s", id)
		if !isSerializableDecisionJSON(q.Instructions) || !isSerializableDecisionJSON(q.Criteria) {
			return invalidDecisionInput(field, q, invalidDecisionQuestionJSONMessage)
		}
		// Instructions may be omitted (nil) for every question type when the
		// provider supports it (TS #23470; box since c70adf670b, whose
		// DecisionModelV4Question types box instructions `?: ... | null`).
		if q.Instructions != nil && !isDecisionInput(q.Instructions) {
			return invalidDecisionInput(field, q, "instructions must be a JSON-compatible string, object, or array")
		}

		switch q.Type {
		case "box":
			// A box question has instructions only (TS `continue`).
		case "choice":
			criteria, ok := isDecisionRecord(q.Criteria)
			if !ok || len(criteria) == 0 {
				return invalidDecisionInput(field, q, "choice criteria must be a nonempty option map")
			}
			for _, v := range criteria {
				if v != nil && !isDecisionInput(v) {
					return invalidDecisionInput(field, q, "criteria descriptions must be JSON-compatible strings, objects, arrays, or null")
				}
			}
		case "score":
			criteria, ok := q.Criteria.([]interface{})
			if !ok || len(criteria) == 0 {
				return invalidDecisionInput(field, q, "score criteria must contain at least one ordered level")
			}
			for _, v := range criteria {
				if v != nil && !isDecisionInput(v) {
					return invalidDecisionInput(field, q, "criteria descriptions must be JSON-compatible strings, objects, arrays, or null")
				}
			}
		case "boolean":
			if q.Instructions == nil {
				criteria, ok := isDecisionRecord(q.Criteria)
				described := false
				if ok {
					for _, v := range criteria {
						if v != nil {
							described = true
							break
						}
					}
				}
				if !described {
					return invalidDecisionInput(field, q, "boolean questions require instructions or at least one non-null criterion")
				}
			}
			if q.Criteria != nil {
				criteria, ok := isDecisionRecord(q.Criteria)
				if !ok {
					return invalidDecisionInput(field, q, "boolean criteria may only describe true and false")
				}
				// TS checks every key before any description.
				for k := range criteria {
					if k != "true" && k != "false" {
						return invalidDecisionInput(field, q, "boolean criteria may only describe true and false")
					}
				}
				for _, v := range criteria {
					if v != nil && !isDecisionInput(v) {
						return invalidDecisionInput(field, q, "criteria descriptions must be JSON-compatible strings, objects, arrays, or null")
					}
				}
			}
		default:
			return invalidDecisionInput(field, q, "question type must be choice, score, boolean, or box")
		}
	}
	return nil
}

const decisionTolerance = 1e-6

func invalidDecisionAnswer(answers interface{}, message string) error {
	return providererrors.NewInvalidResponseDataError(answers, message)
}

func isDecisionProbability(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

func decisionRoundingError(decimals *int, answers interface{}) (float64, error) {
	if decimals == nil {
		return 0, nil
	}
	if *decimals < 0 || *decimals > 15 {
		return 0, invalidDecisionAnswer(answers, "Decision rounding decimals must be integers between 0 and 15.")
	}
	return 0.5 * math.Pow(10, -float64(*decimals)), nil
}

func validateDecisionDistribution(dist map[string]float64, keys []string, answers interface{}, id string, roundingErr float64) error {
	keySet := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		keySet[k] = struct{}{}
	}
	if len(dist) != len(keySet) {
		return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" must have a complete distribution of finite probabilities in [0, 1].", id))
	}
	var sum float64
	for k, p := range dist {
		if _, ok := keySet[k]; !ok || !isDecisionProbability(p) {
			return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" must have a complete distribution of finite probabilities in [0, 1].", id))
		}
		sum += p
	}
	if math.Abs(sum-1) > decisionTolerance+float64(len(keys))*roundingErr {
		return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" probabilities must sum to 1 within the declared rounding precision.", id))
	}
	return nil
}

// validateDecisionAnswers mirrors TypeScript's validateDecisionAnswers.
func validateDecisionAnswers(questions map[string]provider.DecisionQuestion, order []string, answers map[string]provider.DecisionAnswer, rounding *provider.DecisionRounding) error {
	var probError, scoreError float64
	var err error
	if rounding != nil {
		probError, err = decisionRoundingError(rounding.ProbabilityDecimals, answers)
		if err != nil {
			return err
		}
		scoreError, err = decisionRoundingError(rounding.ScoreDecimals, answers)
		if err != nil {
			return err
		}
	}

	if len(answers) != len(questions) {
		return invalidDecisionAnswer(answers, "Decision must return exactly one answer for every question.")
	}
	for id := range questions {
		if _, ok := answers[id]; !ok {
			return invalidDecisionAnswer(answers, "Decision must return exactly one answer for every question.")
		}
	}

	for _, id := range orderedQuestionIDs(questions, order) {
		q := questions[id]
		answer := answers[id]
		if answer.Type == "refusal" {
			continue
		}
		if answer.Type != q.Type {
			return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" returned an answer with the wrong type.", id))
		}

		switch q.Type {
		case "choice":
			criteria, _ := isDecisionRecord(q.Criteria)
			// TS `typeof answer.choice !== 'string' || !Object.hasOwn(criteria,
			// answer.choice)`: "" is a valid choice when it is an option. A
			// missing choice fails the provider's response parsing (the TS
			// provider schemas require a string).
			if _, ok := criteria[answer.Choice]; !ok {
				return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" selected an unknown option.", id))
			}
			if answer.Probabilities != nil {
				keys := make([]string, 0, len(criteria))
				for k := range criteria {
					keys = append(keys, k)
				}
				if err := validateDecisionDistribution(answer.Probabilities, keys, answers, id, probError); err != nil {
					return err
				}
				selected := answer.Probabilities[answer.Choice]
				for _, p := range answer.Probabilities {
					if p > selected+decisionTolerance+2*probError {
						return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" did not select a highest-probability option.", id))
					}
				}
			}
		case "score":
			criteria, _ := q.Criteria.([]interface{})
			maxScore := float64(len(criteria) - 1)
			if answer.Score == nil || !isFiniteFloat(*answer.Score) || *answer.Score < 0 || *answer.Score > maxScore {
				return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" score must be in [0, %v].", id, maxScore))
			}
			if answer.Probabilities != nil {
				keys := make([]string, len(criteria))
				for i := range criteria {
					keys[i] = strconv.Itoa(i)
				}
				if err := validateDecisionDistribution(answer.Probabilities, keys, answers, id, probError); err != nil {
					return err
				}
				var mean, meanRoundingError float64
				for idxStr, p := range answer.Probabilities {
					idx, _ := strconv.Atoi(idxStr)
					mean += float64(idx) * p
				}
				for i := range keys {
					meanRoundingError += float64(i) * probError
				}
				if math.Abs(mean-*answer.Score) > decisionTolerance+meanRoundingError+scoreError {
					return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" score must equal the probability-weighted mean within the declared rounding precision.", id))
				}
			}
		case "box":
			box := answer.Box
			if box == nil ||
				!isDecisionProbability(box.Left) || !isDecisionProbability(box.Right) ||
				!isDecisionProbability(box.Top) || !isDecisionProbability(box.Bottom) ||
				!(box.Left < box.Right) || !(box.Top < box.Bottom) {
				return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" must return box edges in [0, 1] with left < right and top < bottom.", id))
			}
		case "boolean":
			if answer.Probability == nil || !isDecisionProbability(*answer.Probability) {
				return invalidDecisionAnswer(answers, fmt.Sprintf("Question \"%s\" must return P(true) as a finite probability in [0, 1].", id))
			}
		}
	}
	return nil
}

// orderedQuestionIDs returns the question IDs in TS insertion order as far as
// DecideOptions.QuestionOrder records it, then the rest sorted, so the first
// failing question and refusal lists match TS (Go maps have no order).
func orderedQuestionIDs(questions map[string]provider.DecisionQuestion, order []string) []string {
	return provider.OrderedKeys(questions, order)
}

func isFiniteFloat(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}
