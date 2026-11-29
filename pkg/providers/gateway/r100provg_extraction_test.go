package gateway

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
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
