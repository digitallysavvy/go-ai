package providerutils

import (
	"fmt"
	"reflect"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// CheckMessageOptionsEncodable fails a prompt whose message, content-part or
// tool-call provider options / provider metadata hold a value that cannot be
// encoded as JSON (a reference cycle, a MarshalJSON that fails or panics).
// The converters read those options through their JSON form and treated an
// object they could not encode as absent, so the request went out without it
// (or with a default in its place). A func or chan member is omitted, as in
// provider options elsewhere, and does not fail the call.
// CheckToolPartsEncodable runs it, so every converter that checks tool parts
// checks these too.
func CheckMessageOptionsEncodable(messages []types.Message) error {
	check := func(where string, m map[string]interface{}) error {
		if len(m) == 0 {
			return nil
		}
		if _, err := jsonstr.StdMarshalOmittingUnsupported(m); err != nil {
			return providererrors.NewArgumentError("messages", fmt.Sprintf("%s cannot be encoded as JSON: %s", where, err.Error()), err)
		}
		return nil
	}
	for i, msg := range messages {
		if err := check(fmt.Sprintf("messages[%d].providerOptions", i), msg.ProviderOptions); err != nil {
			return err
		}
		for _, tc := range msg.ToolCalls {
			if err := check(fmt.Sprintf("messages[%d] tool call %q providerMetadata", i, tc.ID), tc.ProviderMetadata); err != nil {
				return err
			}
			if err := check(fmt.Sprintf("messages[%d] tool call %q toolMetadata", i, tc.ID), tc.ToolMetadata); err != nil {
				return err
			}
		}
		for j, part := range msg.Content {
			rv := reflect.ValueOf(part)
			// bounded: a part type P *P would otherwise loop for ever
			for n := 0; n < maxPartDerefs && rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface); n++ {
				if rv.IsNil() {
					rv = reflect.Value{}
					break
				}
				rv = rv.Elem()
			}
			if !rv.IsValid() || rv.Kind() != reflect.Struct {
				continue
			}
			for _, name := range []string{"ProviderOptions", "ToolMetadata"} {
				f := rv.FieldByName(name)
				if !f.IsValid() || f.Kind() != reflect.Map || f.IsNil() {
					continue
				}
				m, ok := f.Interface().(map[string]interface{})
				if !ok {
					continue
				}
				if err := check(fmt.Sprintf("messages[%d].content[%d].%s", i, j, lowerFirstASCII(name)), m); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// maxPartDerefs bounds the pointer / interface chain followed to a part's struct.
const maxPartDerefs = 8

func lowerFirstASCII(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]+('a'-'A')) + s[1:]
}
