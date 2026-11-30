package ai

import (
	"reflect"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// schemaOrNil returns nil for a schema that is no schema (a nil interface, a
// typed nil pointer, or a wrapper that holds no validator) and s otherwise.
// A typed nil wrapper is no schema in every method (the pkg/schema rule); the
// object and output entry points call Validator() on the value they hold, and
// a nil Validator() has no methods to call.
func schemaOrNil(s schema.Schema) schema.Schema {
	if s == nil {
		return nil
	}
	if rv := reflect.ValueOf(s); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	if v := s.Validator(); v == nil {
		return nil
	} else if rv := reflect.ValueOf(v); rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	return s
}

// requiredSchemaError is the error an Output holding no schema reports, the
// error generateObject gives for object and array output without one.
func requiredSchemaError(message string) error {
	return &providererrors.InvalidArgumentError{Field: "schema", Message: message}
}
