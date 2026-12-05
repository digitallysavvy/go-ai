package gateway

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// TS getUnsupportedField reads extractApiCallResponse of any APICallError,
// including the "Invalid JSON response" error of a 2xx whose body fails the
// success schema: an unsupported-field body behind status 200 is the same
// ExtractionUnsupportedFieldTypeError.
func TestR100provgExtractionUnsupportedFieldOn2xxSchemaFailure(t *testing.T) {
	s := newPort2provgServer(t, port2provgErrBody(`{"message":"Unsupported field type.","type":"invalid_request_error","param":{"name":"AI_ExtractionUnsupportedFieldTypeError","fieldId":"total","fieldType":"number"}}`))
	s.status = 200
	_, err := s.model().DoExtract(context.Background(), provider.ExtractionCallOptions{State: port2provgText("x"), Fields: port2provgFields})
	var ufe *providererrors.ExtractionUnsupportedFieldTypeError
	if !errors.As(err, &ufe) || ufe.FieldID != "total" || ufe.FieldType != "number" || ufe.Provider != "gateway" {
		t.Fatalf("err = %T %v", err, err)
	}
}

// A 2xx whose body fails the success schema for any other reason is not an
// unsupported-field error.
func TestR100provgExtractionOther2xxSchemaFailureIsNotUnsupportedField(t *testing.T) {
	s := newPort2provgServer(t, `{"answers":5}`)
	_, err := s.model().DoExtract(context.Background(), provider.ExtractionCallOptions{State: port2provgText("x"), Fields: port2provgFields})
	var ufe *providererrors.ExtractionUnsupportedFieldTypeError
	if err == nil || errors.As(err, &ufe) {
		t.Fatalf("err = %T %v", err, err)
	}
}

// TS validates provider option keys in their insertion order, so the first
// error is the first key the caller wrote. An ordered container keeps that
// order; a plain Go map has none and is checked in sorted order.
func TestR100provgLiveProviderOptionsKeyOrder(t *testing.T) {
	m := &RealtimeModelLive{provider: &Provider{}, modelID: "openai/gpt-live-1"}
	build := func(openai interface{}) string {
		_, err := m.BuildSessionConfigForIntent(provider.RealtimeSessionConfig{ProviderOptions: map[string]interface{}{"openai": openai}}, provider.RealtimeSessionIntentConversation)
		if err == nil {
			t.Fatal("expected an error")
		}
		return err.Error()
	}
	ordered := func(keys ...string) providerutils.OrderedMap {
		return providerutils.OrderedMap{Keys: keys, Vals: map[string]interface{}{"voice": nil, "store": nil, "extra": true}}
	}
	if got := build(ordered("voice", "store")); got != "voice must be { id: string } with a nonempty id." {
		t.Errorf("voice first: %q", got)
	}
	if got := build(ordered("store", "voice")); got != "store must be a boolean." {
		t.Errorf("store first: %q", got)
	}
	if got := build(ordered("voice", "extra")); got != "voice must be { id: string } with a nonempty id." {
		t.Errorf("voice before unknown option: %q", got)
	}
	if got := build(ordered("extra", "voice")); got != "'AI Gateway Live OpenAI option: extra' functionality not supported." {
		t.Errorf("unknown option first: %q", got)
	}
	// A plain map has no order: sorted keys.
	if got := build(map[string]interface{}{"voice": nil, "store": nil}); got != "store must be a boolean." {
		t.Errorf("plain map: %q", got)
	}
}
