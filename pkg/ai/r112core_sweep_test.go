package ai

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r112coreSweepPanic struct{}

func (r112coreSweepPanic) MarshalJSON() ([]byte, error) { panic("r112core marshaler panic") }

// r112coreSweepPanickers are caller values whose own MarshalJSON panics,
// directly, as a struct member, and nested in a map / slice.
func r112coreSweepPanickers() map[string]interface{} {
	return map[string]interface{}{
		"direct":     r112coreSweepPanic{},
		"member":     struct{ P r112coreSweepPanic }{},
		"nested":     map[string]interface{}{"a": []interface{}{r112coreSweepPanic{}}},
		"ptr-member": &struct{ P *r112coreSweepPanic }{P: &r112coreSweepPanic{}},
	}
}

// A caller value whose MarshalJSON panics is an error (or "not null" / a plain
// value) at every json.Marshal site of this package, never a crash of the
// caller's goroutine.
func TestR112coreCallerMarshalerPanics(t *testing.T) {
	ctx := context.Background()
	for name, v := range r112coreSweepPanickers() {
		check := func(site string, err error) {
			t.Helper()
			if err == nil {
				t.Errorf("%s/%s: no error for a value that cannot be encoded", site, name)
			}
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: PANIC %v", name, r)
				}
			}()
			_, err := SignToolApproval([]byte("k"), "a", "c", "n", v)
			check("SignToolApproval", err)
			_, err = VerifyToolApprovalSignature([]byte("k"), "sig", "a", "c", "n", v)
			if err == nil {
				// An unverifiable input is a failed verification, not a pass.
				ok, _ := VerifyToolApprovalSignature([]byte("k"), "sig", "a", "c", "n", v)
				if ok {
					t.Errorf("verify/%s: a value that cannot be encoded verified", name)
				}
			}
			_, err = GetRealtimeToolDefinitions([]types.Tool{{Name: "x", Parameters: v}})
			check("GetRealtimeToolDefinitions", err)
			if _, isMap := v.(map[string]interface{}); !isMap { // a map is returned as is
				_, err = toArgumentsMap(v)
				check("toArgumentsMap", err)
			}
			_, err = decodeToolInput[map[string]interface{}](v)
			check("decodeToolInput", err)
			_, err = outputValueAs[map[string]interface{}](v)
			check("outputValueAs", err)
			_, err = DefaultToolCallRepair(ctx, types.ToolCall{Arguments: map[string]interface{}{"a": v}}, errors.New("x"))
			check("DefaultToolCallRepair", err)
			if isUIJSONNull(v) {
				t.Errorf("isUIJSONNull/%s: reported null", name)
			}
			preparedBatchToolDefinition(&types.Tool{Name: "x", Parameters: v})
			preparedBatchToolDefinition(&types.Tool{Name: "x", Parameters: map[string]interface{}{}, ProviderOptions: map[string]interface{}{"a": v}})
			_, _ = FingerprintTools([]types.Tool{{Name: "x", Parameters: map[string]interface{}{"a": v}}})
			// A tool output is converted for the model; an unencodable one
			// must not crash the conversion.
			_, _ = ConvertToModelMessages(ctx, []UIMessage{{ID: "1", Role: "assistant", Parts: []UIMessagePart{&ToolUIPart{
				Type: "tool-x", ToolCallID: "c", State: ToolStateOutputAvailable, Input: map[string]interface{}{}, Output: map[string]interface{}{"a": v},
			}}}})
			_ = SafeValidateUIMessages(ctx, ValidateUIMessagesOptions{Messages: []UIMessage{{ID: "1", Role: "user", Metadata: v, Parts: []UIMessagePart{&TextUIPart{Text: "hi"}}}}})
		}()
	}
	// non-finite stays an error where encoding/json rejects it.
	if _, err := SignToolApproval([]byte("k"), "a", "c", "n", struct{ X float64 }{math.NaN()}); err == nil {
		t.Error("NaN member signed")
	}
}
