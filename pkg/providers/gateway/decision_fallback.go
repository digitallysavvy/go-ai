package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"unicode/utf16"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Bounds for DecisionFallbackCondition trees. Mirror TS
// DECISION_FALLBACK_MAX_CONDITION_DEPTH /
// DECISION_FALLBACK_MAX_CONDITIONS_PER_LIST /
// DECISION_FALLBACK_MAX_QUESTION_LENGTH
// (packages/gateway/src/gateway-provider-options.ts).
const (
	DecisionFallbackMaxConditionDepth    = 5
	DecisionFallbackMaxConditionsPerList = 20
	DecisionFallbackMaxQuestionLength    = 256
)

// DecisionFallbackCondition is a condition on the primary model's
// answers, used to decide whether to rerun a decision against a
// conditional fallback model. Exactly one of the following combinations
// must be set: (Question + ConfidenceBelow), (Question +
// ProbabilityBetween), Any, All, or AtLeast. Groups (Any/All/AtLeast) nest
// at most DecisionFallbackMaxConditionDepth levels deep. Mirrors TS
// DecisionFallbackCondition.
type DecisionFallbackCondition struct {
	// Question narrows the condition to a specific question ID. Used with
	// ConfidenceBelow or ProbabilityBetween. When left empty, ConfidenceBelow
	// checks every Choice and Score question and ProbabilityBetween checks
	// every Boolean question (TS #21625).
	Question string

	// ConfidenceBelow triggers the fallback when the named question's
	// answer confidence is below this value (0-1). Used with Question.
	ConfidenceBelow *float64

	// ProbabilityBetween triggers the fallback when the named question's
	// answer probability falls within [min, max] (each 0-1, min <= max).
	// Used with Question.
	ProbabilityBetween *[2]float64

	// Any triggers the fallback when any nested condition matches.
	Any []DecisionFallbackCondition

	// All triggers the fallback when every nested condition matches.
	All []DecisionFallbackCondition

	// AtLeast triggers the fallback when at least AtLeast.Count nested
	// conditions match.
	AtLeast *DecisionFallbackAtLeast
}

// DecisionFallbackAtLeast is the payload for
// DecisionFallbackCondition.AtLeast.
type DecisionFallbackAtLeast struct {
	Count      int
	Conditions []DecisionFallbackCondition
}

// GatewayModelFallback is a single entry in GatewayProviderOptions.Models:
// either a plain fallback model ID (When nil) or -- as the first entry
// only, and only for decision requests -- a conditional fallback that
// reruns the decision against Model when When matches the primary
// answers. Mirrors TS GatewayModelFallback.
type GatewayModelFallback struct {
	Model string
	When  *DecisionFallbackCondition
}

// GatewayModel returns a plain (non-conditional) fallback model entry.
func GatewayModel(modelID string) GatewayModelFallback {
	return GatewayModelFallback{Model: modelID}
}

// GatewayConditionalModelFallback returns a conditional decision
// fallback entry. When present in GatewayProviderOptions.Models it must be
// the first entry; every other entry must be a plain GatewayModel.
func GatewayConditionalModelFallback(modelID string, when DecisionFallbackCondition) GatewayModelFallback {
	return GatewayModelFallback{Model: modelID, When: &when}
}

func (f GatewayModelFallback) toWire() interface{} {
	if f.When == nil {
		return f.Model
	}
	return map[string]interface{}{
		"model": f.Model,
		"when":  f.When.toWire(),
	}
}

// MarshalJSON encodes a GatewayModelFallback the way TS's
// GatewayModelFallback union serializes: a plain fallback (When == nil) as
// a bare model-ID string, a conditional fallback as {"model", "when"}.
// GatewayProviderOptions.Models itself goes through toMap()/toWire() when
// building a request body, but this makes []GatewayModelFallback also
// round-trip correctly through a direct json.Marshal (e.g. a config file
// that embeds GatewayProviderOptions).
func (f GatewayModelFallback) MarshalJSON() ([]byte, error) {
	return jsonstr.StdMarshal(f.toWire())
}

// UnmarshalJSON accepts either shape TS's GatewayModelFallback union
// allows: a bare model-ID string (the common case -- GatewayModel-style
// plain fallbacks), or a {"model", "when"} object (a
// GatewayConditionalModelFallback). This is the ergonomic counterpart to
// GatewayModel/GatewayConditionalModelFallback: existing JSON such as
// {"models": ["a", "b"]} unmarshals straight into []GatewayModelFallback
// without callers having to wrap every entry.
func (f *GatewayModelFallback) UnmarshalJSON(data []byte) error {
	var plain string
	if err := json.Unmarshal(data, &plain); err == nil {
		*f = GatewayModelFallback{Model: plain}
		return nil
	}

	var wire struct {
		Model string          `json:"model"`
		When  json.RawMessage `json:"when"`
	}
	// Caller input: keys match exactly, as the zod object does.
	if err := json.Unmarshal(jsonexact.Filter(data, &wire), &wire); err != nil {
		return fmt.Errorf("gateway: GatewayModelFallback must be a model-ID string or a {model, when} object: %w", err)
	}
	// TS conditionalModelFallbackSchema is a strict { model, when } object:
	// any other key (a wrong-case "Model" included) is an error, not dropped.
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err == nil {
		for k := range members {
			if k != "model" && k != "when" {
				return fmt.Errorf("gateway: unrecognized key %q in GatewayModelFallback", k)
			}
		}
	}
	if wire.Model == "" {
		return errors.New("gateway: GatewayModelFallback.model is required")
	}
	// TS conditionalModelFallbackSchema: `when` is required (a bare model ID
	// is the string form), and null is not a condition.
	if len(wire.When) == 0 || string(wire.When) == "null" {
		return errors.New(`gateway: GatewayModelFallback.when is required in the {model, when} object form (use a model-ID string for a plain fallback)`)
	}
	cond, err := unmarshalDecisionFallbackCondition(wire.When)
	if err != nil {
		return err
	}
	result := GatewayModelFallback{Model: wire.Model, When: &cond}
	*f = result
	return nil
}

// unmarshalDecisionFallbackCondition decodes a raw JSON "when" condition
// into a DecisionFallbackCondition tree. It mirrors the shapes
// validateDecisionFallbackCondition accepts structurally, but performs no
// bounds checking itself -- validateGatewayDecisionModelsOption still
// runs at request time and is the source of truth for limits/error
// messages.
func unmarshalDecisionFallbackCondition(data []byte) (DecisionFallbackCondition, error) {
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		return DecisionFallbackCondition{}, fmt.Errorf("gateway: invalid decision fallback condition: %w", err)
	}
	return decisionFallbackConditionFromMap(m)
}

func decisionFallbackConditionFromMap(m map[string]interface{}) (DecisionFallbackCondition, error) {
	switch {
	case m["confidenceBelow"] != nil:
		if err := onlyConditionKeys(m, "question", "confidenceBelow"); err != nil {
			return DecisionFallbackCondition{}, err
		}
		question, err := conditionQuestion(m)
		if err != nil {
			return DecisionFallbackCondition{}, err
		}
		v, ok := toFloat64(m["confidenceBelow"])
		if !ok {
			return DecisionFallbackCondition{}, errors.New("gateway: confidenceBelow must be a number")
		}
		return DecisionFallbackCondition{Question: question, ConfidenceBelow: &v}, nil

	case m["probabilityBetween"] != nil:
		if err := onlyConditionKeys(m, "question", "probabilityBetween"); err != nil {
			return DecisionFallbackCondition{}, err
		}
		question, err := conditionQuestion(m)
		if err != nil {
			return DecisionFallbackCondition{}, err
		}
		arr, ok := toInterfaceSlice(m["probabilityBetween"])
		if !ok || len(arr) != 2 {
			return DecisionFallbackCondition{}, errors.New("gateway: probabilityBetween must be a two-element array")
		}
		minV, ok1 := toFloat64(arr[0])
		maxV, ok2 := toFloat64(arr[1])
		if !ok1 || !ok2 {
			return DecisionFallbackCondition{}, errors.New("gateway: probabilityBetween values must be numbers")
		}
		pb := [2]float64{minV, maxV}
		return DecisionFallbackCondition{Question: question, ProbabilityBetween: &pb}, nil

	case m["any"] != nil:
		if err := onlyConditionKeys(m, "any"); err != nil {
			return DecisionFallbackCondition{}, err
		}
		list, err := decisionFallbackConditionListFromValue(m["any"])
		if err != nil {
			return DecisionFallbackCondition{}, err
		}
		return DecisionFallbackCondition{Any: list}, nil

	case m["all"] != nil:
		if err := onlyConditionKeys(m, "all"); err != nil {
			return DecisionFallbackCondition{}, err
		}
		list, err := decisionFallbackConditionListFromValue(m["all"])
		if err != nil {
			return DecisionFallbackCondition{}, err
		}
		return DecisionFallbackCondition{All: list}, nil

	case m["atLeast"] != nil:
		if err := onlyConditionKeys(m, "atLeast"); err != nil {
			return DecisionFallbackCondition{}, err
		}
		atLeast, ok := m["atLeast"].(map[string]interface{})
		if !ok {
			return DecisionFallbackCondition{}, errors.New("gateway: atLeast must be an object")
		}
		if err := onlyConditionKeys(atLeast, "count", "conditions"); err != nil {
			return DecisionFallbackCondition{}, err
		}
		countF, ok := toFloat64(atLeast["count"])
		if !ok {
			return DecisionFallbackCondition{}, errors.New("gateway: atLeast.count must be a number")
		}
		list, err := decisionFallbackConditionListFromValue(atLeast["conditions"])
		if err != nil {
			return DecisionFallbackCondition{}, err
		}
		if countF != math.Trunc(countF) || math.IsInf(countF, 0) || math.IsNaN(countF) || math.Abs(countF) > math.MaxInt32 {
			return DecisionFallbackCondition{}, errors.New("gateway: atLeast.count must be an integer")
		}
		return DecisionFallbackCondition{AtLeast: &DecisionFallbackAtLeast{Count: int(countF), Conditions: list}}, nil

	default:
		return DecisionFallbackCondition{}, errors.New("gateway: unrecognized decision fallback condition shape")
	}
}

// conditionQuestion reads the optional `question` of a direct condition: a
// present value that is not a string is an error (TS z.string()), not a
// condition that silently checks every question.
func conditionQuestion(m map[string]interface{}) (string, error) {
	raw, present := m["question"]
	if !present {
		return "", nil
	}
	question, ok := raw.(string)
	if !ok {
		return "", errors.New("gateway: condition question must be a string")
	}
	return question, nil
}

// onlyConditionKeys is the strict-object check of the TS condition schemas
// (z.catchall(..., z.never())): a key outside allowed is an error, as is a
// condition that mixes shapes.
func onlyConditionKeys(m map[string]interface{}, allowed ...string) error {
	for k := range m {
		ok := false
		for _, a := range allowed {
			if k == a {
				ok = true
				break
			}
		}
		if !ok {
			return fmt.Errorf("gateway: unrecognized key %q in decision fallback condition", k)
		}
	}
	return nil
}

func decisionFallbackConditionListFromValue(v interface{}) ([]DecisionFallbackCondition, error) {
	arr, ok := toInterfaceSlice(v)
	if !ok {
		return nil, errors.New("gateway: condition list must be an array")
	}
	out := make([]DecisionFallbackCondition, len(arr))
	for i, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("gateway: condition[%d] must be an object", i)
		}
		c, err := decisionFallbackConditionFromMap(m)
		if err != nil {
			return nil, err
		}
		out[i] = c
	}
	return out, nil
}

func (c DecisionFallbackCondition) toWire() map[string]interface{} {
	switch {
	case c.ConfidenceBelow != nil:
		w := map[string]interface{}{"confidenceBelow": *c.ConfidenceBelow}
		if c.Question != "" {
			w["question"] = c.Question
		}
		return w
	case c.ProbabilityBetween != nil:
		w := map[string]interface{}{"probabilityBetween": []interface{}{c.ProbabilityBetween[0], c.ProbabilityBetween[1]}}
		if c.Question != "" {
			w["question"] = c.Question
		}
		return w
	case c.Any != nil:
		return map[string]interface{}{"any": conditionsToWire(c.Any)}
	case c.All != nil:
		return map[string]interface{}{"all": conditionsToWire(c.All)}
	case c.AtLeast != nil:
		return map[string]interface{}{"atLeast": map[string]interface{}{
			"count":      c.AtLeast.Count,
			"conditions": conditionsToWire(c.AtLeast.Conditions),
		}}
	default:
		return map[string]interface{}{}
	}
}

func conditionsToWire(conditions []DecisionFallbackCondition) []interface{} {
	out := make([]interface{}, len(conditions))
	for i, c := range conditions {
		out[i] = c.toWire()
	}
	return out
}

// validateGatewayDecisionProviderOptions validates the "gateway" entry of
// a decision call's providerOptions, mirroring TS
// gatewayDecisionProviderOptionsSchema (only the "models" key is
// constrained; every other key passes through via the schema's
// `.catchall(z.unknown())`). Returns nil when there is nothing to
// validate (gatewayOptions is null, or has no "models" key); a namespace
// that is not an object fails, as the TS schema does.
func validateGatewayDecisionProviderOptions(gatewayOptions interface{}) error {
	// TS validates the JSON value: Go-typed containers ([]string,
	// []map[string]interface{}, a GatewayProviderOptions value, ...) are
	// checked in their JSON form.
	gatewayOptions = providerutils.NormalizeOptionsJSON(map[string]interface{}{"gateway": gatewayOptions})["gateway"]
	if gatewayOptions == nil {
		return nil // TS parseProviderOptions: a null namespace is no options
	}
	m, ok := gatewayOptions.(map[string]interface{})
	if !ok {
		// TS z.catchall(z.object(...)) rejects a non-object namespace.
		return providererrors.NewArgumentError("providerOptions", "invalid gateway provider options", errors.New("expected an object"))
	}
	modelsRaw, ok := m["models"]
	if !ok {
		return nil
	}
	if err := validateGatewayDecisionModelsOption(modelsRaw); err != nil {
		// TS parseProviderOptions: argument providerOptions, message
		// "invalid gateway provider options", the schema failure as cause.
		return providererrors.NewArgumentError("providerOptions", "invalid gateway provider options", err)
	}
	return nil
}

// validateGatewayDecisionModelsOption mirrors TS
// gatewayModelFallbacksSchema: an array of strings and/or at most one
// conditional fallback object, which -- if present -- must be the first
// entry.
func validateGatewayDecisionModelsOption(value interface{}) error {
	list, ok := value.([]interface{})
	if !ok {
		return errors.New("models must be an array")
	}
	conditionalIndex := -1
	for i, entry := range list {
		switch e := entry.(type) {
		case string:
			continue
		case map[string]interface{}:
			if conditionalIndex == -1 {
				conditionalIndex = i
			} else {
				return errors.New("models supports at most one conditional decision fallback")
			}
			if err := validateConditionalModelFallback(e); err != nil {
				return err
			}
		default:
			return fmt.Errorf("models[%d] must be a string or a conditional fallback object", i)
		}
	}
	if conditionalIndex > 0 {
		return errors.New("a conditional decision fallback must be the first models entry")
	}
	return nil
}

// validateConditionalModelFallback mirrors TS conditionalModelFallbackSchema:
// a strict { model, when } object. Per TS commit e6a7996c12, model is
// validated with z.string().min(1) -- no maximum length.
func validateConditionalModelFallback(entry map[string]interface{}) error {
	for k := range entry {
		if k != "model" && k != "when" {
			return fmt.Errorf("unrecognized key %q in conditional model fallback", k)
		}
	}
	modelRaw, ok := entry["model"]
	if !ok {
		return errors.New(`conditional model fallback requires "model"`)
	}
	model, ok := modelRaw.(string)
	if !ok || len(model) < 1 {
		return errors.New(`conditional model fallback "model" must be a non-empty string`)
	}
	whenRaw, ok := entry["when"]
	if !ok {
		return errors.New(`conditional model fallback requires "when"`)
	}
	return validateDecisionFallbackCondition(whenRaw, 1)
}

// validateDecisionFallbackCondition mirrors TS conditionSchema(depth):
// depth starts at 1 for the top-level "when" condition. At
// DecisionFallbackMaxConditionDepth, only direct conditions
// (question+confidenceBelow or question+probabilityBetween) are accepted;
// any/all/atLeast groups are rejected with the depth-limit message
// regardless of their contents.
func validateDecisionFallbackCondition(value interface{}, depth int) error {
	m, ok := value.(map[string]interface{})
	if !ok {
		return errors.New("condition must be an object")
	}

	if isDirectCondition(m) {
		return validateDirectCondition(m)
	}

	if depth >= DecisionFallbackMaxConditionDepth {
		if _, ok := m["any"]; ok {
			return fmt.Errorf("conditions can be nested at most %d levels deep", DecisionFallbackMaxConditionDepth)
		}
		if _, ok := m["all"]; ok {
			return fmt.Errorf("conditions can be nested at most %d levels deep", DecisionFallbackMaxConditionDepth)
		}
		if _, ok := m["atLeast"]; ok {
			return fmt.Errorf("conditions can be nested at most %d levels deep", DecisionFallbackMaxConditionDepth)
		}
		return invalidConditionError(m)
	}

	switch {
	case hasOnlyKey(m, "any"):
		return validateConditionGroup(m["any"], depth+1)
	case hasOnlyKey(m, "all"):
		return validateConditionGroup(m["all"], depth+1)
	case hasOnlyKey(m, "atLeast"):
		return validateAtLeast(m["atLeast"], depth+1)
	default:
		return invalidConditionError(m)
	}
}

// invalidConditionError names the first key (sorted) that no condition shape
// declares, as the TS strict condition objects reject it; a condition made of
// declared keys only is invalid because it mixes shapes or lacks one.
func invalidConditionError(m map[string]interface{}) error {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch k {
		case "question", "confidenceBelow", "probabilityBetween", "any", "all", "atLeast":
		default:
			return fmt.Errorf("unrecognized key %q in decision fallback condition", k)
		}
	}
	return errors.New("invalid condition")
}

// isDirectCondition mirrors TS directConditionSchema: `question` is
// optional (TS #21625 -- a question-less condition checks every matching
// question of the implied type), and exactly one of confidenceBelow /
// probabilityBetween must be present, with no other keys.
func isDirectCondition(m map[string]interface{}) bool {
	_, hasConfidenceBelow := m["confidenceBelow"]
	_, hasProbabilityBetween := m["probabilityBetween"]
	if hasConfidenceBelow == hasProbabilityBetween {
		// Neither or both set: not a valid direct condition.
		return false
	}
	wantLen := 1
	if _, hasQuestion := m["question"]; hasQuestion {
		wantLen = 2
	}
	return len(m) == wantLen
}

func hasOnlyKey(m map[string]interface{}, key string) bool {
	if len(m) != 1 {
		return false
	}
	_, ok := m[key]
	return ok
}

func validateDirectCondition(m map[string]interface{}) error {
	if q, hasQuestion := m["question"]; hasQuestion {
		question, ok := q.(string)
		if !ok || len(question) < 1 || len(utf16.Encode([]rune(question))) > DecisionFallbackMaxQuestionLength {
			return fmt.Errorf("condition question must be between 1 and %d characters", DecisionFallbackMaxQuestionLength)
		}
	}
	if cb, ok := m["confidenceBelow"]; ok {
		v, ok := toFloat64(cb)
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			return errors.New("confidenceBelow must be a finite number between 0 and 1")
		}
		return nil
	}
	pb, ok := m["probabilityBetween"]
	if !ok {
		return errors.New("invalid condition")
	}
	arr, ok := toInterfaceSlice(pb)
	if !ok || len(arr) != 2 {
		return errors.New("probabilityBetween must be a two-element array")
	}
	minV, ok1 := toFloat64(arr[0])
	maxV, ok2 := toFloat64(arr[1])
	if !ok1 || !ok2 || math.IsNaN(minV) || math.IsInf(minV, 0) || math.IsNaN(maxV) || math.IsInf(maxV, 0) || minV < 0 || minV > 1 || maxV < 0 || maxV > 1 {
		return errors.New("probabilityBetween values must be finite numbers between 0 and 1")
	}
	if minV > maxV {
		return errors.New("probabilityBetween minimum must be less than or equal to maximum")
	}
	return nil
}

func validateConditionGroup(value interface{}, nextDepth int) error {
	arr, ok := value.([]interface{})
	if !ok {
		return errors.New("condition list must be an array")
	}
	if len(arr) < 1 || len(arr) > DecisionFallbackMaxConditionsPerList {
		return fmt.Errorf("condition list must contain between 1 and %d entries", DecisionFallbackMaxConditionsPerList)
	}
	for _, c := range arr {
		if err := validateDecisionFallbackCondition(c, nextDepth); err != nil {
			return err
		}
	}
	return nil
}

func validateAtLeast(value interface{}, nextDepth int) error {
	m, ok := value.(map[string]interface{})
	if !ok {
		return errors.New("atLeast must be an object")
	}
	for k := range m {
		if k != "count" && k != "conditions" {
			return fmt.Errorf("unrecognized key %q in atLeast", k)
		}
	}
	countRaw, ok := m["count"]
	if !ok {
		return errors.New("atLeast requires count")
	}
	countF, ok := toFloat64(countRaw)
	if !ok || countF != math.Trunc(countF) || countF < 1 {
		return errors.New("atLeast count must be an integer >= 1")
	}
	conditionsRaw, ok := m["conditions"]
	if !ok {
		return errors.New("atLeast requires conditions")
	}
	arr, ok := conditionsRaw.([]interface{})
	if !ok || len(arr) < 1 || len(arr) > DecisionFallbackMaxConditionsPerList {
		return fmt.Errorf("atLeast conditions must contain between 1 and %d entries", DecisionFallbackMaxConditionsPerList)
	}
	if int(countF) > len(arr) {
		return errors.New("atLeast count cannot exceed the number of conditions")
	}
	for _, c := range arr {
		if err := validateDecisionFallbackCondition(c, nextDepth); err != nil {
			return err
		}
	}
	return nil
}

// toInterfaceSlice accepts the common shapes a "probabilityBetween" pair
// may arrive in: []interface{} (raw provider options / JSON-decoded) or
// []float64 (Go-typed construction via our own toWire()).
func toInterfaceSlice(v interface{}) ([]interface{}, bool) {
	switch s := v.(type) {
	case []interface{}:
		return s, true
	case []float64:
		out := make([]interface{}, len(s))
		for i, f := range s {
			out[i] = f
		}
		return out, true
	default:
		return nil, false
	}
}

func toFloat64(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}
