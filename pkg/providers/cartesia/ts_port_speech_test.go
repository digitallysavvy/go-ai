package cartesia

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/cartesia/src/cartesia-error.test.ts :: cartesiaErrorDataSchema > should parse a Cartesia error
func TestTSPortErrorSchemaParsesCartesiaError(t *testing.T) {
	body := `{"error_code":"authentication_failed","title":"Authentication failed","message":"Invalid API key.","request_id":"550e8400-e29b-41d4-a716-446655440000"}`
	err := handleError(&internalhttp.HTTPStatusError{StatusCode: 401, Body: []byte(body)})
	var perr *providererrors.ProviderError
	if !errors.As(err, &perr) {
		t.Fatalf("error = %T", err)
	}
	want := map[string]interface{}{
		"error_code": "authentication_failed", "title": "Authentication failed", "message": "Invalid API key.",
		"request_id": "550e8400-e29b-41d4-a716-446655440000",
	}
	if perr.Message != "Authentication failed: Invalid API key." || perr.ErrorCode != "authentication_failed" || !reflect.DeepEqual(perr.Data, want) {
		t.Fatalf("message=%q code=%q data=%#v", perr.Message, perr.ErrorCode, perr.Data)
	}
}

func tpSpeechModel(t *testing.T) (provider.SpeechModel, *int32) {
	t.Helper()
	var calls int32
	p := newCartesiaTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "audio/mp3")
		_, _ = w.Write(make([]byte, 100))
	})
	m, err := p.SpeechModel(ModelSonic35)
	if err != nil {
		t.Fatal(err)
	}
	return m, &calls
}

func tpSpeechInvalid(t *testing.T, opts *provider.SpeechGenerateOptions) error {
	t.Helper()
	m, calls := tpSpeechModel(t)
	_, err := m.DoGenerate(context.Background(), opts)
	var ia *providererrors.InvalidArgumentError
	if !errors.As(err, &ia) {
		t.Fatalf("error = %T %v, want InvalidArgumentError", err, err)
	}
	if atomic.LoadInt32(calls) != 0 {
		t.Fatal("a request was sent")
	}
	return err
}

// TS: packages/cartesia/src/cartesia-speech-model.test.ts :: CartesiaSpeechModel > doGenerate > should throw when no voice is provided
func TestTSPortSpeechRequiresVoiceMessage(t *testing.T) {
	m, _ := tpSpeechModel(t)
	_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello, world!"})
	if err == nil || !strings.Contains(err.Error(), "Cartesia speech models require a `voice` to be set.") {
		t.Fatalf("error = %v", err)
	}
}

// TS: packages/cartesia/src/cartesia-speech-model.test.ts :: CartesiaSpeechModel > doGenerate > should reject %s before sending a request
func TestTSPortSpeechRejectsInvalidOptions(t *testing.T) {
	rows := []struct {
		name string
		opts map[string]interface{}
	}{
		{"volume below the range", map[string]interface{}{"volume": 0.4}},
		{"volume above the range", map[string]interface{}{"volume": 2.1}},
		{"an unknown emotion", map[string]interface{}{"emotion": "banana"}},
		{"a null volume", map[string]interface{}{"volume": nil}},
		{"a null emotion", map[string]interface{}{"emotion": nil}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			_ = tpSpeechInvalid(t, &provider.SpeechGenerateOptions{Text: "Hello, world!", Voice: "test-voice-id", ProviderOptions: map[string]interface{}{"cartesia": r.opts}})
		})
	}
}

// TS: packages/cartesia/src/cartesia-speech-model.test.ts :: CartesiaSpeechModel > doGenerate > should reject a null pronunciationDictionaryId before sending a request
func TestTSPortSpeechRejectsNullPronunciationDictionary(t *testing.T) {
	_ = tpSpeechInvalid(t, &provider.SpeechGenerateOptions{Text: "Hello, world!", Voice: "test-voice-id",
		ProviderOptions: map[string]interface{}{"cartesia": map[string]interface{}{"pronunciationDictionaryId": nil}}})
}

// TS: packages/cartesia/src/cartesia-speech-model.test.ts :: CartesiaSpeechModel > doGenerate > rejects a null %s before sending a request
func TestTSPortSpeechRejectsNullLocaleNormalization(t *testing.T) {
	for _, opt := range []string{"locale", "normalization"} {
		t.Run(opt, func(t *testing.T) {
			_ = tpSpeechInvalid(t, &provider.SpeechGenerateOptions{Text: "Hello, world!", Voice: "test-voice-id",
				ProviderOptions: map[string]interface{}{"cartesia": map[string]interface{}{opt: nil}}})
		})
	}
}

// TS: packages/cartesia/src/cartesia-speech-model.test.ts :: CartesiaSpeechModel > doGenerate > rejects conflicting provider locale and language before sending a request
func TestTSPortSpeechRejectsLocaleLanguageConflict(t *testing.T) {
	err := tpSpeechInvalid(t, &provider.SpeechGenerateOptions{Text: "Hello, world!", Voice: "test-voice-id",
		ProviderOptions: map[string]interface{}{"cartesia": map[string]interface{}{"locale": "en-GB", "language": "en"}}})
	var ia *providererrors.InvalidArgumentError
	_ = errors.As(err, &ia)
	if ia.Field != "providerOptions" || ia.Message != "providerOptions.cartesia.locale cannot be combined with providerOptions.cartesia.language" {
		t.Fatalf("field=%q message=%q", ia.Field, ia.Message)
	}
}
