package errors

import (
	stderrors "errors"
	"reflect"
	"testing"
)

func TestTSPortCodexSmallDecisionAndExtractionErrors(t *testing.T) {
	// TS: packages/ai/src/error/decision-refusal-error.test.ts :: DecisionRefusalError > identifies the refused questions and model
	t.Run("DecisionRefusal", func(t *testing.T) {
		var err error = &DecisionRefusalError{QuestionIDs: []string{"precursor"}, Provider: "openai.decisions", ModelID: "gpt-6-luna"}
		var typed *DecisionRefusalError
		if !IsDecisionRefusalError(err) || !stderrors.As(err, &typed) {
			t.Fatalf("error = %T, want *DecisionRefusalError", err)
		}
		const want = `Decision model "gpt-6-luna" from provider "openai.decisions" refused question "precursor".`
		if !reflect.DeepEqual(typed.QuestionIDs, []string{"precursor"}) || typed.Provider != "openai.decisions" || typed.ModelID != "gpt-6-luna" || err.Error() != want {
			t.Errorf("error = %+v, want %q and original question/model metadata", typed, want)
		}
	})

	// TS: packages/ai/src/error/decision-refusal-error.test.ts :: DecisionRefusalError > lists every refused question
	t.Run("MultipleRefusals", func(t *testing.T) {
		err := &DecisionRefusalError{QuestionIDs: []string{"precursor", "yield"}, Provider: "openai.decisions", ModelID: "gpt-6-luna"}
		const want = `Decision model "gpt-6-luna" from provider "openai.decisions" refused questions "precursor", "yield".`
		if got := err.Error(); got != want {
			t.Errorf("message = %q, want %q", got, want)
		}
	})

	// TS: packages/ai/src/error/decision-refusal-error.test.ts :: DecisionRefusalError > rejects values without the marker: %s
	t.Run("RejectNonRefusals", func(t *testing.T) {
		for _, err := range []error{nil, stderrors.New("Unrelated error"), stderrors.New("AI_DecisionRefusalError")} {
			if IsDecisionRefusalError(err) {
				t.Errorf("misidentified %v (%T) as a decision refusal", err, err)
			}
		}
	})

	options := DecisionUnsupportedQuestionTypeError{QuestionID: "requestsRefund", QuestionType: "boolean", Provider: "test.decision", ModelID: "test-model"}
	// TS: packages/ai/src/error/decision-unsupported-question-type-error.test.ts :: DecisionUnsupportedQuestionTypeError > identifies the unsupported question and model
	t.Run("UnsupportedQuestion", func(t *testing.T) {
		var err error = &options
		var typed *DecisionUnsupportedQuestionTypeError
		if !IsDecisionUnsupportedQuestionTypeError(err) || !stderrors.As(err, &typed) {
			t.Fatalf("error = %T, want *DecisionUnsupportedQuestionTypeError", err)
		}
		const want = `Question "requestsRefund" has type "boolean", which is not supported by provider "test.decision" and model "test-model".`
		if typed.QuestionID != "requestsRefund" || typed.QuestionType != "boolean" || typed.Provider != "test.decision" || typed.ModelID != "test-model" || err.Error() != want {
			t.Errorf("error = %+v, want %q and original question/model metadata", typed, want)
		}
	})

	// TS: packages/ai/src/error/decision-unsupported-question-type-error.test.ts :: DecisionUnsupportedQuestionTypeError > accepts a provider-specific message
	t.Run("PreserveCustomMessage", func(t *testing.T) {
		err := options
		err.Message = "This model cannot return a probability for a boolean question."
		if got := err.Error(); got != "This model cannot return a probability for a boolean question." {
			t.Errorf("message = %q", got)
		}
	})

	// TS: packages/ai/src/error/decision-unsupported-question-type-error.test.ts :: DecisionUnsupportedQuestionTypeError > rejects values without the marker: %s
	t.Run("RejectUnrelatedQuestionErrors", func(t *testing.T) {
		for _, err := range []error{nil, stderrors.New("error"), stderrors.New("Unrelated error"), stderrors.New("AI_DecisionUnsupportedQuestionTypeError")} {
			if IsDecisionUnsupportedQuestionTypeError(err) {
				t.Errorf("misidentified %v (%T) as an unsupported question", err, err)
			}
		}
	})

	// TS: packages/ai/src/error/extraction-unsupported-field-type-error.test.ts :: ExtractionUnsupportedFieldTypeError > identifies the unsupported field and model
	t.Run("UnsupportedExtractionField", func(t *testing.T) {
		var err error = &ExtractionUnsupportedFieldTypeError{FieldID: "total", FieldType: "number", Provider: "mock-provider", ModelID: "mock-model-id"}
		var typed *ExtractionUnsupportedFieldTypeError
		if !IsExtractionUnsupportedFieldTypeError(err) || !stderrors.As(err, &typed) {
			t.Fatalf("error = %T, want *ExtractionUnsupportedFieldTypeError", err)
		}
		const want = `Field "total" has type "number", which is not supported by provider "mock-provider" and model "mock-model-id".`
		if typed.FieldID != "total" || typed.FieldType != "number" || typed.Provider != "mock-provider" || typed.ModelID != "mock-model-id" || err.Error() != want {
			t.Errorf("error = %+v, want %q and original field/model metadata", typed, want)
		}
	})
}

func TestTSPortCodexSmallStreamProviderError(t *testing.T) {
	// TS: packages/ai/src/error/stream-provider-error.test.ts :: StreamProviderError > exposes provider metadata and preserves the raw payload
	t.Run("MetadataAndPayload", func(t *testing.T) {
		data := map[string]interface{}{"message": "Overloaded", "type": "overloaded_error", "code": "provider_overloaded"}
		status := 529
		var err error = NewStreamProviderError(data["message"].(string), "", data["type"].(string), data["code"], &status, nil, data)
		var typed *StreamProviderError
		if !IsStreamProviderError(err) || !stderrors.As(err, &typed) {
			t.Fatalf("error = %T, want *StreamProviderError", err)
		}
		if err.Error() != "Overloaded" || typed.Type != "overloaded_error" || typed.Code != "provider_overloaded" ||
			typed.StatusCode == nil || *typed.StatusCode != 529 || !typed.IsRetryable || !reflect.DeepEqual(typed.Data, data) {
			t.Errorf("error = %+v, want exact overload metadata", typed)
		}
		data["probe"] = "same payload"
		if retained, ok := typed.Data.(map[string]interface{}); !ok || retained["probe"] != "same payload" {
			t.Errorf("error data = %#v, want original map", typed.Data)
		}
	})

	// TS: packages/ai/src/error/stream-provider-error.test.ts :: StreamProviderError > uses an explicit retryability value
	t.Run("ExplicitRetryability", func(t *testing.T) {
		status, retry := 503, false
		if err := NewStreamProviderError("Do not retry", "", "", nil, &status, &retry, nil); err.IsRetryable {
			t.Error("503 with explicit false should not be retryable")
		}
	})
}
