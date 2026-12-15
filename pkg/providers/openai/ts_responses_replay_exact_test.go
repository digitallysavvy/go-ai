package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// The normal replays can equate null and absent keys. Check the body sent to
// the existing replay server and the result returned to the runner as well.
func checkResponsesReplay(t *testing.T, title, base string, model provider.LanguageModel, client *http.Client, want map[string]interface{}) provider.LanguageModel {
	t.Helper()
	var calls atomic.Int64
	var failed atomic.Bool
	report := func(err error) {
		failed.Store(true)
		t.Errorf("%s: %v", title, err)
	}
	next := client.Transport
	client.Transport = r101integRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Body == nil {
			err := errors.New("missing Responses request body")
			report(err)
			return nil, err
		}
		body, readErr := io.ReadAll(r.Body)
		if err := errors.Join(readErr, r.Body.Close()); err != nil {
			report(fmt.Errorf("reading Responses request: %w", err))
			return nil, err
		}
		if r.Method != http.MethodPost || r.URL.String() != base+"/responses" {
			err := fmt.Errorf("sent %s %s, want POST %s/responses", r.Method, r.URL, base)
			report(err)
			return nil, err
		}
		if err := compareResponsesReplayBody(body, want); err != nil {
			report(fmt.Errorf("sent request: %w", err))
		}
		replayRequest := r.Clone(r.Context())
		replayRequest.Body = io.NopCloser(bytes.NewReader(body))
		return next.RoundTrip(replayRequest)
	})
	return responsesReplayModel{LanguageModel: model, check: func(res *types.GenerateResult, err error) bool {
		if n := calls.Load(); n != 1 {
			report(fmt.Errorf("sent %d requests, want one", n))
		}
		if err != nil {
			report(fmt.Errorf("DoGenerate: %w", err))
			return false
		}
		if err := compareResponsesReplayResult(res, want); err != nil {
			report(err)
		}
		return !failed.Load()
	}}
}

type responsesReplayModel struct {
	provider.LanguageModel
	check func(*types.GenerateResult, error) bool
}

func (m responsesReplayModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	res, err := m.LanguageModel.DoGenerate(ctx, opts)
	if ok := m.check(res, err); !ok && err == nil {
		// Let the runner fail the individual case as well as the suite.
		err = errors.New("exact Responses replay assertion failed")
	}
	return res, err
}

func compareResponsesReplayBody(raw []byte, want map[string]interface{}) error {
	var got map[string]interface{}
	if err := json.Unmarshal(raw, &got); err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		expected, _ := json.Marshal(want)
		return fmt.Errorf("body = %s, want %s", raw, expected)
	}
	return nil
}

func compareResponsesReplayResult(res *types.GenerateResult, want map[string]interface{}) error {
	if res == nil {
		return errors.New("missing Responses result")
	}
	raw, err := json.Marshal(res.RawRequest)
	if err != nil {
		return err
	}
	if err := compareResponsesReplayBody(raw, want); err != nil {
		return fmt.Errorf("returned request: %w", err)
	}
	wantWarnings := []types.Warning{{Type: "unsupported", Feature: "logprobs", Details: responsesLogprobWarningDetails}}
	if !reflect.DeepEqual(res.Warnings, wantWarnings) {
		return fmt.Errorf("warnings = %#v, want %#v", res.Warnings, wantWarnings)
	}
	return nil
}

func TestOpenAIResponsesReasoningLogprobDeltaExact(t *testing.T) {
	// These literal actuals deliberately do not use the delta to build the
	// bodies or warnings the comparator must accept.
	for _, tc := range []struct{ model, body string }{
		{"gpt-5.5", `{"model":"gpt-5.5","input":[{"role":"user","content":[{"type":"input_text","text":"Hello"}]}],"reasoning":{"effort":"low","summary":"detailed"}}`},
		{"gpt-5", `{"model":"gpt-5","input":[{"role":"user","content":[{"type":"input_text","text":"Hello"}]}]}`},
	} {
		t.Run(tc.model, func(t *testing.T) {
			want := responsesCorrectedBody(t, tc.model)
			var body map[string]interface{}
			if err := json.Unmarshal([]byte(tc.body), &body); err != nil {
				t.Fatal(err)
			}
			warning := types.Warning{Type: "unsupported", Feature: "logprobs", Details: "logprobs is not supported for reasoning models"}
			res := types.GenerateResult{RawRequest: body, Warnings: []types.Warning{warning}}
			if err := compareResponsesReplayBody([]byte(tc.body), want); err != nil {
				t.Fatalf("corrected HTTP body: %v", err)
			}
			if err := compareResponsesReplayResult(&res, want); err != nil {
				t.Fatalf("corrected result: %v", err)
			}
			for name, change := range map[string]func(map[string]interface{}){
				"old logprobs": func(b map[string]interface{}) {
					b["top_logprobs"] = 5
					b["include"] = []string{"message.output_text.logprobs"}
				},
				"null top_logprobs": func(b map[string]interface{}) { b["top_logprobs"] = nil },
				"null include":      func(b map[string]interface{}) { b["include"] = nil },
				"empty include":     func(b map[string]interface{}) { b["include"] = []string{} },
				"missing input":     func(b map[string]interface{}) { delete(b, "input") },
				"extra field":       func(b map[string]interface{}) { b["stream"] = false },
				"extra null field":  func(b map[string]interface{}) { b["temperature"] = nil },
				"wrong model":       func(b map[string]interface{}) { b["model"] = "gpt-4o" },
			} {
				t.Run(name, func(t *testing.T) {
					changed := maps.Clone(body)
					change(changed)
					raw, err := json.Marshal(changed)
					if err != nil {
						t.Fatal(err)
					}
					if compareResponsesReplayBody(raw, want) == nil {
						t.Error("accepted wrong HTTP body")
					}
					wrong := res
					wrong.RawRequest = changed
					if compareResponsesReplayResult(&wrong, want) == nil {
						t.Error("accepted wrong returned body")
					}
				})
			}
			for name, warnings := range map[string][]types.Warning{
				"empty warning list": {},
				"duplicate warning":  {warning, warning},
				"extra warning":      {warning, {Type: "other", Details: "unrelated"}},
				"wrong warning type": {{Type: "other", Feature: warning.Feature, Details: warning.Details}},
				"wrong feature":      {{Type: warning.Type, Feature: "temperature", Details: warning.Details}},
				"wrong details":      {{Type: warning.Type, Feature: warning.Feature, Details: "unrelated"}},
				"extra warning field": {{
					Type: warning.Type, Feature: warning.Feature, Details: warning.Details, Message: "unrelated",
				}},
			} {
				t.Run(name, func(t *testing.T) {
					wrong := res
					wrong.Warnings = warnings
					if compareResponsesReplayResult(&wrong, want) == nil {
						t.Error("accepted wrong warnings")
					}
				})
			}
		})
	}
}
