package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

const (
	codexDecideOpenAIChoice = `{"type":"choice","name":"team","choice":"billing","confidence":0.6,"probabilities":[{"value":"billing","probability":0.34},{"value":"technical","probability":0.33},{"value":"other","probability":0.32}]}`
	codexDecideOpenAIScore  = `{"type":"score","name":"severity","score":0.98,"confidence":0.79,"probabilities":[{"value":0,"probability":0.08},{"value":1,"probability":0.86},{"value":2,"probability":0.06}]}`
	codexDecideOpenAIRefund = `{"type":"predicate","name":"refund","probability":0.96}`
	codexDecideOpenAIUsage  = `{"input_tokens":387,"output_tokens":3,"total_tokens":390,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens_details":{"reasoning_tokens":0}}`
)

func codexDecideOpenAIQuestions() map[string]provider.DecisionQuestion {
	return map[string]provider.DecisionQuestion{
		"team": {
			Type: "choice", Instructions: "Route the ticket.",
			Criteria: map[string]any{"billing": "Charges", "technical": "Bugs", "other": nil},
		},
		"severity": {Type: "score", Instructions: "Rate severity.", Criteria: []any{"Low", "Medium", "High"}},
		"refund":   {Type: "boolean", Instructions: "Is a refund requested?"},
	}
}

func codexDecideNativeModel(t *testing.T, answers ...string) (provider.DecisionModel, *[]string) {
	t.Helper()
	var urls []string
	body := `{"answers":[` + strings.Join(answers, ",") + `],"model":"gpt-6-luna-resolved","usage":` + codexDecideOpenAIUsage + `}`
	client := &http.Client{Transport: r91genRoundTripper(func(r *http.Request) (*http.Response, error) {
		urls = append(urls, r.URL.String())
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r,
		}, nil
	})}
	p := openai.New(openai.Config{APIKey: "test", HTTPClient: client})
	model, err := p.DecisionModel("gpt-6-luna")
	if err != nil {
		t.Fatal(err)
	}
	return model, &urls
}

// TS: packages/ai/src/decide/openai-decisions.test.ts :: decides native Decisions answers through core with rounded distributions and confidence intact
func TestCodexDecideNativeOpenAIAnswers(t *testing.T) {
	model, urls := codexDecideNativeModel(t, codexDecideOpenAIChoice, codexDecideOpenAIScore, codexDecideOpenAIRefund)
	result, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: map[string]any{"ticket": "Charged twice."}, Questions: codexDecideOpenAIQuestions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "request URLs", *urls, []string{"https://api.openai.com/v1/decisions"})
	codexDecideEqual(t, "answers", result.Answers, map[string]provider.DecisionAnswer{
		"team":     {Type: "choice", Choice: "billing", Probabilities: map[string]float64{"billing": 0.34, "technical": 0.33, "other": 0.32}},
		"severity": {Type: "score", Score: ptrFloat(0.98), Probabilities: map[string]float64{"0": 0.08, "1": 0.86, "2": 0.06}},
		"refund":   {Type: "boolean", Probability: ptrFloat(0.96)},
	})
	const expectedMetadata = `{"openai":{"confidence":{"team":0.6,"severity":0.79},"usage":` + codexDecideOpenAIUsage + `}}`
	var want, got any
	if err := json.Unmarshal([]byte(expectedMetadata), &want); err != nil {
		t.Fatal(err)
	}
	metadata, err := json.Marshal(result.ProviderMetadata)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(metadata, &got); err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "provider metadata", got, want)
	input, output, total, precision := 387, 3, 390, 2
	codexDecideEqual(t, "usage", result.Usage, DecideUsage{InputTokens: &input, OutputTokens: &output, TotalTokens: &total})
	codexDecideEqual(t, "response model", result.Response.ModelID, "gpt-6-luna-resolved")
	codexDecideEqual(t, "rounding", result.Rounding, &provider.DecisionRounding{ProbabilityDecimals: &precision, ScoreDecimals: &precision})
}

// TS: packages/ai/src/decide/openai-decisions.test.ts :: allows the declared score rounding when validating a two-level distribution
func TestCodexDecideNativeOpenAITwoLevelRounding(t *testing.T) {
	model, _ := codexDecideNativeModel(t, `{"type":"score","name":"severity","score":0.5,"probabilities":[{"value":0,"probability":0.51},{"value":1,"probability":0.49}]}`)
	result, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: "A billing issue with a workaround.",
		Questions: map[string]provider.DecisionQuestion{
			"severity": {Type: "score", Instructions: "Rate severity.", Criteria: []any{"Low", "High"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	codexDecideEqual(t, "answer", result.Answers["severity"], provider.DecisionAnswer{
		Type: "score", Score: ptrFloat(0.5), Probabilities: map[string]float64{"0": 0.51, "1": 0.49},
	})
}

// TS: packages/ai/src/decide/openai-decisions.test.ts :: rejects invalid native semantics without returning partial results
func TestCodexDecideNativeOpenAIInvalidAnswers(t *testing.T) {
	withoutRetries := 0
	for _, tc := range []struct {
		name, choice, score string
	}{
		{"wrong type", `{"type":"predicate","name":"team","probability":0.5}`, codexDecideOpenAIScore},
		{"unknown choice", strings.Replace(codexDecideOpenAIChoice, `"choice":"billing"`, `"choice":"unknown"`, 1), codexDecideOpenAIScore},
		{"wrong argmax", `{"type":"choice","name":"team","choice":"technical","confidence":0.6,"probabilities":[{"value":"billing","probability":0.35},{"value":"technical","probability":0.33},{"value":"other","probability":0.32}]}`, codexDecideOpenAIScore},
		{"incomplete distribution", `{"type":"choice","name":"team","choice":"billing","confidence":0.6,"probabilities":[{"value":"billing","probability":1}]}`, codexDecideOpenAIScore},
		{"wrong score mean", codexDecideOpenAIChoice, strings.Replace(codexDecideOpenAIScore, `"score":0.98`, `"score":1.5`, 1)},
		{"score outside range", codexDecideOpenAIChoice, strings.Replace(codexDecideOpenAIScore, `"score":0.98`, `"score":3`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model, _ := codexDecideNativeModel(t, tc.choice, tc.score, codexDecideOpenAIRefund)
			result, err := ExperimentalDecide(t.Context(), DecideOptions{
				Model: model, State: "Ticket", Questions: codexDecideOpenAIQuestions(), MaxRetries: &withoutRetries,
			})
			var invalid *providererrors.InvalidResponseDataError
			if !errors.As(err, &invalid) || result != nil {
				t.Errorf("expected InvalidResponseDataError without a result, got %v, %v", result, err)
			}
		})
	}
}

// TS: packages/ai/src/decide/openai-decisions.test.ts :: rejects a native refusal with a refusal error without retrying
func TestCodexDecideNativeOpenAIRefusal(t *testing.T) {
	model, urls := codexDecideNativeModel(t, codexDecideOpenAIChoice, codexDecideOpenAIScore, `{"type":"refusal","name":"refund"}`)
	_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "Ticket", Questions: codexDecideOpenAIQuestions()})
	var refusal *providererrors.DecisionRefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("expected DecisionRefusalError, got %v", err)
	}
	codexDecideEqual(t, "refused IDs", refusal.QuestionIDs, []string{"refund"})
	codexDecideEqual(t, "request count", len(*urls), 1)
}

type codexDecideModelCalls struct {
	provider.DecisionModel
	calls int
}

func (m *codexDecideModelCalls) DoDecide(ctx context.Context, options provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	m.calls++
	return m.DecisionModel.DoDecide(ctx, options)
}

// TS: packages/ai/src/decide/unsupported-box.test.ts :: rejects box questions in %s before downloading files or calling the provider
func TestCodexDecideUnsupportedBoxBeforeDownloading(t *testing.T) {
	factories := map[string]func(*http.Client) (provider.DecisionModel, error){
		"openai": func(client *http.Client) (provider.DecisionModel, error) {
			return openai.New(openai.Config{APIKey: "test", HTTPClient: client}).DecisionModel("test")
		},
		"google": func(client *http.Client) (provider.DecisionModel, error) {
			return google.New(google.Config{APIKey: "test", HTTPClient: client}).DecisionModel("test")
		},
		"gateway": func(client *http.Client) (provider.DecisionModel, error) {
			p, err := gateway.New(gateway.Config{APIKey: "test", HTTPClient: client})
			if err != nil {
				return nil, err
			}
			return p.DecisionModel("test")
		},
	}
	for name, factory := range factories {
		t.Run(name, func(t *testing.T) {
			requests, downloads := 0, 0
			client := &http.Client{Transport: r91genRoundTripper(func(*http.Request) (*http.Response, error) {
				requests++
				return nil, errors.New("unexpected provider request")
			})}
			model, err := factory(client)
			if err != nil {
				t.Fatal(err)
			}
			spy := &codexDecideModelCalls{DecisionModel: model}
			_, err = ExperimentalDecide(t.Context(), DecideOptions{
				Model: spy, State: []provider.DecisionStatePart{codexDecideFilePart("image/png", "https://example.com/cat.png")}, Questions: boxQuestions,
				ExperimentalDownload: func(context.Context, []DownloadRequest) ([]*DownloadResult, error) {
					downloads++
					return nil, errors.New("unexpected download")
				},
			})
			var unsupported *providererrors.DecisionUnsupportedQuestionTypeError
			if !errors.As(err, &unsupported) {
				t.Errorf("expected DecisionUnsupportedQuestionTypeError, got %v", err)
			}
			if spy.calls != 0 || requests != 0 || downloads != 0 {
				t.Errorf("model calls = %d, provider requests = %d, downloads = %d, want all zero", spy.calls, requests, downloads)
			}
		})
	}
}
