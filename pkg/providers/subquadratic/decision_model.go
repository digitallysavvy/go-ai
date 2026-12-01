package subquadratic

import (
	"context"
	"encoding/base64"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// decisionProviderName is the provider ID of SubQ decision models.
const decisionProviderName = "subquadratic.decision"

// supportedImageMediaTypes are the image media types the SubQ API accepts.
var supportedImageMediaTypes = []string{"image/jpeg", "image/png", "image/webp"}

// DecisionModel implements provider.DecisionModel for the SubQ Decisions API.
// Mirrors TS DecisionSubquadraticModel: boolean questions are sent as SubQ's
// "noul" type, images travel as {mediaType, base64} entries of a top-level
// images array (inline base64 data only), and per-question confidence and
// score legends are returned in ProviderMetadata["subquadratic"].
type DecisionModel struct {
	provider *Provider
	modelID  string
}

var _ provider.DecisionModel = (*DecisionModel)(nil)

// Format implements fmt.Formatter so that no verb prints the provider's
// credential through the model's unexported fields.
func (m DecisionModel) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "subquadratic.DecisionModel{ModelID:%q}", m.modelID)
}

// NewDecisionModel creates a SubQ decision model.
func NewDecisionModel(p *Provider, modelID string) *DecisionModel {
	return &DecisionModel{provider: p, modelID: modelID}
}

// SpecificationVersion returns "v4".
func (m *DecisionModel) SpecificationVersion() string { return "v4" }

// Provider returns "subquadratic.decision".
func (m *DecisionModel) Provider() string { return decisionProviderName }

// ModelID returns the model ID.
func (m *DecisionModel) ModelID() string { return m.modelID }

// SupportedQuestionTypes reports choice, score and boolean (no box).
func (m *DecisionModel) SupportedQuestionTypes() []string {
	return []string{"choice", "score", "boolean"}
}

// DoDecide decides every question against the same state in one request.
func (m *DecisionModel) DoDecide(ctx context.Context, opts provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	if err := providerutils.CheckOptionCycle("subquadratic", opts.ProviderOptions["subquadratic"]); err != nil {
		return nil, err
	}
	// Typed Go containers in Instructions / Criteria take their JSON form
	// (TS providers always receive JSON).
	opts.Questions = provider.DecisionQuestionsJSON(opts.Questions)
	ids := opts.QuestionIDs()
	if len(ids) == 0 || len(ids) > maxQuestions {
		return nil, providererrors.NewArgumentError("questions", fmt.Sprintf("SubQ decisions support 1 to %d questions per request.", maxQuestions), nil)
	}

	questions := providerutils.OrderedMap{Keys: ids, Vals: make(map[string]interface{}, len(ids))}
	for _, id := range ids {
		q := opts.Questions[id]
		if q.Type == "box" {
			return nil, &providererrors.UnsupportedFunctionalityError{Functionality: "SubQ decision Box questions"}
		}
		if q.Instructions == nil {
			return nil, providererrors.NewArgumentError(fmt.Sprintf("questions.%s.instructions", id), "SubQ decision questions require instructions.", nil)
		}
		wire := providerutils.OrderedMap{Keys: []string{"type", "instructions"}, Vals: map[string]interface{}{"instructions": q.Instructions}}
		switch q.Type {
		case "boolean":
			wire.Vals["type"] = "noul"
			if q.Criteria != nil {
				wire.Keys = append(wire.Keys, "criteria")
				wire.Vals["criteria"] = q.Criteria
			}
		case "choice":
			options, _ := q.Criteria.(map[string]interface{})
			if len(options) < minChoiceOptions || len(options) > maxChoiceOptions {
				return nil, providererrors.NewArgumentError(fmt.Sprintf("questions.%s.criteria", id), fmt.Sprintf("SubQ Choice questions support %d to %d options.", minChoiceOptions, maxChoiceOptions), nil)
			}
			wire.Vals["type"] = "choice"
			criteria := q.Criteria
			if order := opts.CriteriaOrder[id]; len(order) > 0 {
				criteria = providerutils.OrderedMap{Keys: provider.OrderedKeys(options, order), Vals: options}
			}
			wire.Keys = append(wire.Keys, "criteria")
			wire.Vals["criteria"] = criteria
		case "score":
			levels, _ := q.Criteria.([]interface{})
			if len(levels) < minScoreLevels || len(levels) > maxScoreLevels {
				return nil, providererrors.NewArgumentError(fmt.Sprintf("questions.%s.criteria", id), fmt.Sprintf("SubQ Score questions support %d to %d levels.", minScoreLevels, maxScoreLevels), nil)
			}
			wire.Vals["type"] = "score"
			wire.Keys = append(wire.Keys, "criteria")
			wire.Vals["criteria"] = q.Criteria
		default:
			return nil, &providererrors.DecisionUnsupportedQuestionTypeError{
				QuestionID: id, QuestionType: q.Type, Provider: m.Provider(), ModelID: m.modelID,
			}
		}
		questions.Vals[id] = wire
	}

	state, images, err := convertToSubquadraticState(provider.DecisionStateParts(opts.State))
	if err != nil {
		return nil, err
	}

	// TS builds the headers (loadApiKey) inside the postJsonToApi call, after
	// the request has been validated.
	headers, err := m.provider.resolveHeaders(ctx)
	if err != nil {
		return nil, err
	}
	headers = internalhttp.MergeHeaders(headers, opts.Headers)

	body := providerutils.OrderedMap{Keys: []string{"model", "state"}, Vals: map[string]interface{}{"model": m.modelID, "state": state}}
	if len(images) > 0 {
		body.Keys = append(body.Keys, "images")
		body.Vals["images"] = images
	}
	body.Keys = append(body.Keys, "questions")
	body.Vals["questions"] = questions

	var response subquadraticDecisionResponse
	httpResp, err := m.provider.client.DoJSONResponse(ctx, internalhttp.Request{
		Method:           http.MethodPost,
		Path:             "/systemone",
		Body:             body,
		Headers:          headers,
		ValidateResponse: validateDecisionResponse,
	}, &response)
	if err != nil {
		return nil, decisionHTTPError(err)
	}

	var rawBody interface{}
	_ = jsonexact.Unmarshal(httpResp.Body, &rawBody)

	wrongAnswers := len(response.Answers) != len(ids)
	for _, id := range ids {
		if _, ok := response.Answers[id]; !ok {
			wrongAnswers = true
		}
	}
	if wrongAnswers {
		return nil, providererrors.NewInvalidResponseDataError(rawBody, "SubQ must return exactly one answer for every question.")
	}

	// Go maps carry no order; sort the answers.
	answerIDs := make([]string, 0, len(response.Answers))
	for id := range response.Answers {
		answerIDs = append(answerIDs, id)
	}
	sort.Strings(answerIDs)

	answers := make(map[string]provider.DecisionAnswer, len(answerIDs))
	confidence := map[string]interface{}{}
	legend := map[string]interface{}{}
	for _, id := range answerIDs {
		a := response.Answers[id]
		switch a.Type {
		case "noul":
			p := *a.Noul
			answers[id] = provider.DecisionAnswer{Type: "boolean", Probability: &p}
		case "choice":
			answers[id] = provider.DecisionAnswer{Type: "choice", Choice: *a.Choice, Probabilities: a.Probabilities}
		case "score":
			s := *a.Score
			answers[id] = provider.DecisionAnswer{Type: "score", Score: &s, Probabilities: a.Probabilities}
			if a.Legend != nil {
				legend[id] = a.Legend
			}
		}
		if a.Type != "noul" && a.Confidence != nil {
			confidence[id] = *a.Confidence
		}
	}

	var usage *provider.DecisionUsage
	if response.Usage != nil {
		usage = &provider.DecisionUsage{
			InputTokens:  tokenCount(response.Usage.InputTokens),
			OutputTokens: tokenCount(response.Usage.OutputTokens),
		}
	}

	var warnings []types.Warning
	if opts.MaxOutputTokens != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "maxOutputTokens"})
	}
	if opts.Reasoning != nil {
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "reasoning"})
	}
	// Go-typed literals read like their JSON form (OVC-01).
	if raw, ok := providerutils.NormalizeOptionsJSON(opts.ProviderOptions)["subquadratic"].(map[string]interface{}); ok {
		keys := make([]string, 0, len(raw))
		for k := range raw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "providerOptions.subquadratic." + k})
		}
	}

	modelID := m.modelID
	// TS `response.model ?? this.modelId`: only null or absent falls back.
	if response.Model != nil {
		modelID = *response.Model
	}
	return &provider.DecisionResult{
		Answers:          answers,
		Usage:            usage,
		Warnings:         warnings,
		ProviderMetadata: map[string]interface{}{"subquadratic": map[string]interface{}{"confidence": confidence, "legend": legend}},
		Response: &provider.DecisionResponseInfo{
			ModelID: modelID,
			Headers: lowerHeaders(providerutils.ExtractHeaders(httpResp.Headers)),
			Body:    rawBody,
		},
	}, nil
}

// image is one entry of the request's top-level images array.
type image struct {
	MediaType string `json:"mediaType"`
	Base64    string `json:"base64"`
}

// convertToSubquadraticState is TS convertToSubquadraticState: text and JSON
// parts become the state, image files become {mediaType, base64} entries of
// the images array (SubQ reads them from there, so they are not part of the
// state). A single string, object or array state value is sent as is,
// anything else joined as text, and a state with no text or JSON is null.
func convertToSubquadraticState(parts []provider.DecisionStatePart) (interface{}, []image, error) {
	var values []interface{}
	var images []image
	for _, part := range parts {
		switch part.Type {
		case "text":
			values = append(values, part.Text)
		case "json":
			values = append(values, part.Value)
		case "file":
			img, err := subquadraticImage(part)
			if err != nil {
				return nil, nil, err
			}
			images = append(images, img)
		}
	}

	if len(values) == 0 {
		return nil, images, nil
	}
	texts := make([]string, len(values))
	native := false
	for i, value := range values {
		if s, ok := value.(string); ok {
			texts[i] = s
			native = len(values) == 1
			continue
		}
		encoded, err := jsonstr.Marshal(value)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to encode decision state: %w", err)
		}
		texts[i] = string(encoded)
		// typeof object and not null: the JSON form starts with { or [.
		native = len(values) == 1 && len(texts[i]) > 0 && (texts[i][0] == '{' || texts[i][0] == '[')
	}
	if native {
		return values[0], images, nil
	}
	return strings.Join(texts, "\n"), images, nil
}

// subquadraticImage converts one file part to an images entry. Only inline
// image data is accepted: a URL, a provider file reference, text or a stream
// is rejected, so a caller URL is never fetched or forwarded.
func subquadraticImage(part provider.DecisionStatePart) (image, error) {
	file := part.File
	if file == nil {
		return image{}, &providererrors.UnsupportedFunctionalityError{Functionality: "SubQ decision file input: undefined"}
	}
	declared := file.MediaType
	if declared == "" {
		declared = file.MimeType
	}
	if declared == "" {
		declared = file.FileData.MediaType
	}
	kind := declared
	if slash := strings.IndexByte(declared, '/'); slash >= 0 {
		kind = declared[:slash]
	}
	if kind != "image" {
		return image{}, &providererrors.UnsupportedFunctionalityError{Functionality: "SubQ decision file media type: " + declared}
	}
	if dataType := fileDataType(file); dataType != types.FileDataTypeData {
		return image{}, &providererrors.UnsupportedFunctionalityError{Functionality: "SubQ decision file input: " + string(dataType)}
	}

	// A base64 string is sent unchanged; bytes are encoded.
	raw := file.FileData.Data
	if len(raw) == 0 {
		raw = file.Data
	}
	payload := file.FileData.DataString
	if payload == "" {
		payload = base64.StdEncoding.EncodeToString(raw)
	}

	mediaType := declared
	if slash := strings.IndexByte(declared, '/'); slash < 0 || slash == len(declared)-1 || declared[slash+1:] == "*" {
		var detected string
		var ok bool
		if file.FileData.DataString != "" {
			var err error
			if detected, ok, err = fileutil.DetectMediaTypeSignatureBase64(file.FileData.DataString, kind); err != nil {
				return image{}, err
			}
		} else {
			detected, ok = fileutil.DetectMediaTypeSignature(raw, kind)
		}
		if !ok {
			detected = ""
		}
		mediaType = detected
	}
	supported := false
	for _, candidate := range supportedImageMediaTypes {
		if candidate == mediaType {
			supported = true
		}
	}
	if mediaType == "" || !supported {
		shown := mediaType
		if shown == "" {
			shown = declared
		}
		return image{}, &providererrors.UnsupportedFunctionalityError{Functionality: "SubQ decision image media type: " + shown}
	}
	return image{MediaType: mediaType, Base64: payload}, nil
}

// fileDataType is the kind of data a file part carries: the tagged FileData
// type, or, when it is unset, the kind of the legacy field that is set (data
// when none is).
func fileDataType(file *types.FileContent) types.FileDataType {
	if t := file.FileData.Type; t != "" {
		return t
	}
	switch {
	case file.URL != "" || file.FileData.URL != "":
		return types.FileDataTypeURL
	case file.Reference != "" || len(file.FileData.Reference) > 0:
		return types.FileDataTypeReference
	case file.Text != "" || file.FileData.Text != "":
		return types.FileDataTypeText
	}
	return types.FileDataTypeData
}

// tokenCount maps a usage count to the integral Go usage field: truncated
// toward zero and clamped to the int range.
func tokenCount(v *float64) *int {
	if v == nil {
		return nil
	}
	f := math.Trunc(*v)
	var n int
	switch {
	case f >= math.MaxInt:
		n = math.MaxInt
	case f <= math.MinInt:
		n = math.MinInt
	default:
		n = int(f)
	}
	return &n
}

// subquadraticDecisionResponse is the decoded successful response (validated
// by decisionResponseNode first).
type subquadraticDecisionResponse struct {
	Model   *string                       `json:"model"`
	Answers map[string]subquadraticAnswer `json:"answers"`
	Usage   *struct {
		InputTokens  *float64 `json:"input_tokens"`
		OutputTokens *float64 `json:"output_tokens"`
	} `json:"usage"`
}

type subquadraticAnswer struct {
	Type          string                 `json:"type"`
	Noul          *float64               `json:"noul"`
	Choice        *string                `json:"choice"`
	Score         *float64               `json:"score"`
	Probabilities map[string]float64     `json:"probabilities"`
	Confidence    *float64               `json:"confidence"`
	Legend        map[string]interface{} `json:"legend"`
}

// decisionResponseNode is TS subquadraticDecisionResponseSchema.
var decisionResponseNode = func() zodlite.Node {
	probability := zodlite.Max(zodlite.Min(zodlite.Number, 0), 1)
	nullishProbability := zodlite.Nullish(probability)
	probabilities := zodlite.RecordOf(probability)
	return zodlite.Object(
		zodlite.F("model", zodlite.Nullish(zodlite.String)),
		zodlite.F("answers", zodlite.RecordOf(zodlite.Disc(map[string]zodlite.Node{
			"noul": zodlite.Typed("noul", zodlite.F("noul", probability)),
			"choice": zodlite.Typed("choice",
				zodlite.F("choice", zodlite.String), zodlite.F("probabilities", probabilities), zodlite.F("confidence", nullishProbability)),
			"score": zodlite.Typed("score",
				zodlite.F("score", zodlite.Number), zodlite.F("probabilities", probabilities),
				zodlite.F("confidence", nullishProbability), zodlite.F("legend", zodlite.Nullish(zodlite.RecordOf(zodlite.JSON)))),
		}))),
		zodlite.F("usage", zodlite.Nullish(zodlite.Object(
			zodlite.F("input_tokens", zodlite.Nullish(zodlite.Number)),
			zodlite.F("output_tokens", zodlite.Nullish(zodlite.Number))))),
	)
}()

// validateDecisionResponse is createJsonResponseHandler(
// subquadraticDecisionResponseSchema): a body that does not match is an
// APICallError "Invalid JSON response".
func validateDecisionResponse(statusCode int, headers http.Header, body []byte) error {
	var value interface{}
	err := jsonexact.Unmarshal(body, &value)
	if err == nil {
		if bad := zodlite.Validate(decisionResponseNode, body, value); bad != nil {
			err = bad
		}
	}
	if err == nil {
		return nil
	}
	return providerutils.InvalidJSONResponseError(decisionProviderName, statusCode, headers, body, err)
}

// lowerHeaders lowercases header names, as TS response headers are.
func lowerHeaders(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[strings.ToLower(k)] = v
	}
	return out
}
