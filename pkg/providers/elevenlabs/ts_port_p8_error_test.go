package elevenlabs

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func p8Decode(t *testing.T, s string) interface{} {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TS elevenlabsErrorDataSchema: the parsed value equals the body.
func TestP8TSElevenLabsErrorDataSchema(t *testing.T) {
	cases := []struct{ name, body string }{
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsErrorDataSchema > should parse ElevenLabs resource exhausted error
		{"resource exhausted", `
{"error":{"message":"{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n","code":429}}
`},
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsErrorDataSchema > should keep the request id of an object detail in the parsed data
		{"object detail request id", `{"detail":{"type":"authentication_error","code":"invalid_api_key","message":"API key must be exactly 51 characters, got 6.","status":"invalid_api_key_length","request_id":"req_test_401","param":"api_key"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := elevenlabsErrorData([]byte(tc.body)), p8Decode(t, tc.body); !reflect.DeepEqual(got, want) {
				t.Fatalf("data = %#v, want %#v", got, want)
			}
		})
	}
}

// TS elevenlabsFailedResponseHandler: message, status and data of the
// APICallError for each detail shape.
func TestP8TSElevenLabsFailedResponseHandler(t *testing.T) {
	cases := []struct {
		name, body, message string
		status              int
		checkData           bool
	}{
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsFailedResponseHandler > should use the message and code of an object detail
		{"object detail with code", `{"detail":{"type":"not_found","code":"voice_not_found","message":"A voice with voice_id 'x' was not found.","status":"voice_not_found","request_id":"req_test_404"}}`,
			"A voice with voice_id 'x' was not found. (voice_not_found)", 404, true},
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsFailedResponseHandler > should use the message of an object detail without a code
		{"object detail without code", `{"detail":{"code":null,"status":"invalid_content","message":"File is corrupted. Please ensure it is playable audio.","param":null}}`,
			"File is corrupted. Please ensure it is playable audio.", 400, false},
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsFailedResponseHandler > should join the location and message of each array detail issue
		{"array detail", `{"detail":[{"type":"missing","loc":["body","text"],"msg":"Field required","input":null},{"type":"less_than_equal","loc":["body","voice_settings","stability",0],"msg":"Input should be less than or equal to 1"},{"msg":"Request is invalid"}]}`,
			"body.text: Field required; body.voice_settings.stability.0: Input should be less than or equal to 1; Request is invalid", 422, true},
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsFailedResponseHandler > should use a string detail
		{"string detail", `{"detail":"Not authenticated"}`, "Not authenticated", 401, true},
		// TS: packages/elevenlabs/src/elevenlabs-error.test.ts :: elevenlabsFailedResponseHandler > should use the message of a legacy error object
		{"legacy error object", `{"error":{"message":"Quota exceeded","code":429}}`, "Quota exceeded", 429, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := handleTranscriptionError(&internalhttp.HTTPStatusError{StatusCode: tc.status, Body: []byte(tc.body)})
			var pe *providererrors.ProviderError
			if !errors.As(err, &pe) || pe.Message != tc.message || pe.StatusCode != tc.status {
				t.Fatalf("err = %#v", err)
			}
			if tc.checkData && !reflect.DeepEqual(pe.Data, p8Decode(t, tc.body)) {
				t.Fatalf("data = %#v", pe.Data)
			}
		})
	}
}
