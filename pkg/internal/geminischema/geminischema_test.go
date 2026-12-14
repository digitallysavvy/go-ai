package geminischema

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
)

// Expected verdicts follow the TS schemas, not this package's output:
//   - chunkSchema:            packages/google/src/google-language-model.ts:2121-2150
//   - responseSchema:         packages/google/src/google-language-model.ts:2065-2096
//   - content / part schemas: google-language-model.ts:1947-2007 (a part is a
//     union whose LAST member has only optional keys, so any object part that
//     no earlier member claims still passes)
//   - usage / safety / grounding / url-context schemas: lines 1858-2063
//   - in-stream error object: packages/google/src/google-error.ts:10-15
//     (`code` is required but nullable)
// An invalid frame must yield the TS TypeValidationError text (non-empty,
// starting with "Type validation failed: Value: "); a valid or non-JSON frame
// yields "".

type frameCase struct {
	name string
	in   string
	// stream / generate: whether the frame is valid for Response (chunk) and
	// GenerateResponse. Most frames agree; the `error` key and strict content
	// are where they differ.
	streamOK   bool
	generateOK bool
}

func both(name, in string, ok bool) frameCase { return frameCase{name, in, ok, ok} }

var frameCases = []frameCase{
	// --- valid
	both("empty object", `{}`, true),
	both("unknown top-level keys are stripped", `{"modelVersion":"x","extra":[1,2]}`, true),
	both("text candidate", `{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3},"responseId":"r1"}`, true),
	both("empty text part", `{"candidates":[{"content":{"parts":[{"text":""}]}}]}`, true),
	both("null text", `{"candidates":[{"content":{"parts":[{"text":null}]}}]}`, true),
	both("null candidates", `{"candidates":null}`, true),
	both("empty candidates", `{"candidates":[]}`, true),
	both("candidate without content", `{"candidates":[{"finishReason":"SAFETY"}]}`, true),
	both("null content", `{"candidates":[{"content":null}]}`, true),
	both("content without parts", `{"candidates":[{"content":{"role":"model"}}]}`, true),
	both("null parts", `{"candidates":[{"content":{"parts":null}}]}`, true),
	both("function call", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":{"a":1}},"thoughtSignature":"sig"}]}}]}`, true),
	both("function call with partial args", `{"candidates":[{"content":{"parts":[{"functionCall":{"id":"1","partialArgs":[{"jsonPath":"$.a","stringValue":"x","willContinue":true},{"jsonPath":"$.b","numberValue":1},{"jsonPath":"$.c","boolValue":false},{"jsonPath":"$.d","nullValue":null}],"willContinue":false}}]}}]}`, true),
	both("function call args any type", `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":"raw"}}]}}]}`, true),
	both("inline data", `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"AAAA"},"thought":true}]}}]}`, true),
	both("tool call", `{"candidates":[{"content":{"parts":[{"toolCall":{"toolType":"GOOGLE_SEARCH_WEB","args":{"q":1},"id":"t1"}}]}}]}`, true),
	both("tool response", `{"candidates":[{"content":{"parts":[{"toolResponse":{"toolType":"GOOGLE_SEARCH_WEB","response":null,"id":"t1"}}]}}]}`, true),
	both("executable code and result", `{"candidates":[{"content":{"parts":[{"executableCode":{"language":"PYTHON","code":"1+1"}},{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":null}}]}}]}`, true),
	// last union member has only optional keys: a part no earlier member
	// claims still passes, its bad key stripped (TS "order matters" note).
	both("malformed functionCall falls through to last member", `{"candidates":[{"content":{"parts":[{"functionCall":5}]}}]}`, true),
	both("malformed inlineData falls through", `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":1}}]}}]}`, true),
	both("empty part object", `{"candidates":[{"content":{"parts":[{}]}}]}`, true),
	both("thought part", `{"candidates":[{"content":{"parts":[{"text":"t","thought":true,"thoughtSignature":null}]}}]}`, true),
	both("safety ratings", `{"candidates":[{"safetyRatings":[{"category":"HARM_CATEGORY_X","probability":"LOW","probabilityScore":0.1,"severity":"HARM_SEVERITY_LOW","severityScore":0.2,"blocked":false},{}]}]}`, true),
	both("usage with details", `{"usageMetadata":{"cachedContentTokenCount":1,"thoughtsTokenCount":2,"toolUsePromptTokenCount":3,"trafficType":"ON_DEMAND","serviceTier":"standard","promptTokensDetails":[{"modality":"TEXT","tokenCount":3,"extra":true}],"cacheTokensDetails":null,"candidatesTokensDetails":[],"toolUsePromptTokensDetails":[{"modality":"IMAGE","tokenCount":0}],"unknown":1}}`, true),
	both("prompt feedback", `{"promptFeedback":{"blockReason":"SAFETY","safetyRatings":[{"category":"c"}]}}`, true),
	both("url context metadata", `{"candidates":[{"urlContextMetadata":{"urlMetadata":[{"retrievedUrl":"https://a.example","urlRetrievalStatus":"URL_RETRIEVAL_STATUS_SUCCESS"}]}}]}`, true),
	// 36df944722 (#25816): failed retrievals may omit the status or return null.
	both("urlMetadata missing status", `{"candidates":[{"content":{"parts":[{"text":"Unable to retrieve the page."}]},"finishReason":"STOP","urlContextMetadata":{"urlMetadata":[{"retrievedUrl":"https://example.com/weather"}]}}]}`, true),
	both("urlMetadata null status", `{"candidates":[{"urlContextMetadata":{"urlMetadata":[{"retrievedUrl":"https://example.com/weather","urlRetrievalStatus":null}]}}]}`, true),
	both("url context metadata null list", `{"candidates":[{"urlContextMetadata":{"urlMetadata":null}}]}`, true),
	both("full grounding metadata", `{"candidates":[{"groundingMetadata":{"webSearchQueries":["a"],"imageSearchQueries":null,"retrievalQueries":[],"searchEntryPoint":{"renderedContent":"<div/>"},"groundingChunks":[{"web":{"uri":"https://a.example","title":null}},{"image":{"sourceUri":"s","imageUri":"i","title":"t","domain":"d"}},{"retrievedContext":{"uri":null,"text":"x","fileSearchStore":"fs","customMetadata":[{"key":"k","stringValue":"v","numericValue":1.5,"stringListValue":{"values":["a","b"]}},{"key":"k2","stringListValue":{"values":null}}]}},{"maps":{"uri":"u","title":"t","text":"x","placeId":"p"}},{}],"groundingSupports":[{"segment":{"startIndex":0,"endIndex":5,"text":"hello"},"segment_text":"hello","groundingChunkIndices":[0,1],"supportChunkIndices":[0],"confidenceScores":[0.5],"confidenceScore":[0.7]},{}],"retrievalMetadata":{"webDynamicRetrievalScore":0.3}}}]}`, true),
	both("retrievalMetadata any object", `{"candidates":[{"groundingMetadata":{"retrievalMetadata":{"webDynamicRetrievalScore":"high","other":1}}}]}`, true),
	both("retrievalMetadata empty object", `{"candidates":[{"groundingMetadata":{"retrievalMetadata":{}}}]}`, true),
	both("retrievalMetadata null", `{"candidates":[{"groundingMetadata":{"retrievalMetadata":null}}]}`, true),
	both("whitespace around frame", " \n{\"responseId\":\"r\"}\t", true),
	both("non-JSON text is not this schema's concern", `not json`, true),
	both("empty string is not JSON", ``, true),
	both("truncated JSON is not this schema's concern", `{"candidates":[`, true),

	// --- invalid
	both("top-level array", `[]`, false),
	both("top-level null", `null`, false),
	both("top-level string", `"x"`, false),
	both("top-level number", `1`, false),
	both("candidates not an array", `{"candidates":{}}`, false),
	both("candidate not an object", `{"candidates":[1]}`, false),
	both("finishReason number", `{"candidates":[{"finishReason":1}]}`, false),
	both("finishMessage number", `{"candidates":[{"finishMessage":false}]}`, false),
	both("continuationToken number", `{"candidates":[{"continuationToken":1}]}`, false),
	both("parts not an array", `{"candidates":[{"content":{"parts":{}}}]}`, false),
	both("part not an object", `{"candidates":[{"content":{"parts":["text"]}}]}`, false),
	both("part null", `{"candidates":[{"content":{"parts":[null]}}]}`, false),
	both("text not a string", `{"candidates":[{"content":{"parts":[{"text":5}]}}]}`, false),
	both("thought not a bool", `{"candidates":[{"content":{"parts":[{"text":"x","thought":"yes"}]}}]}`, false),
	both("thoughtSignature not a string", `{"candidates":[{"content":{"parts":[{"text":"x","thoughtSignature":1}]}}]}`, false),
	both("executableCode language number", `{"candidates":[{"content":{"parts":[{"executableCode":{"language":1,"code":"x"}}]}}]}`, false),
	both("codeExecutionResult output number", `{"candidates":[{"content":{"parts":[{"codeExecutionResult":{"outcome":"o","output":3}}]}}]}`, false),
	both("content is a string", `{"candidates":[{"content":"x"}]}`, false),
	both("content is an array", `{"candidates":[{"content":[]}]}`, false),
	both("safety probabilityScore string", `{"candidates":[{"safetyRatings":[{"probabilityScore":"high"}]}]}`, false),
	both("safety blocked string", `{"candidates":[{"safetyRatings":[{"blocked":"no"}]}]}`, false),
	both("safety ratings not an array", `{"candidates":[{"safetyRatings":{}}]}`, false),
	both("usage count string", `{"usageMetadata":{"promptTokenCount":"1"}}`, false),
	both("usage not an object", `{"usageMetadata":[]}`, false),
	both("token detail missing tokenCount", `{"usageMetadata":{"promptTokensDetails":[{"modality":"TEXT"}]}}`, false),
	both("token detail missing modality", `{"usageMetadata":{"cacheTokensDetails":[{"tokenCount":1}]}}`, false),
	both("token detail not an array", `{"usageMetadata":{"candidatesTokensDetails":{}}}`, false),
	both("trafficType number", `{"usageMetadata":{"trafficType":1}}`, false),
	both("promptFeedback blockReason number", `{"promptFeedback":{"blockReason":1}}`, false),
	both("promptFeedback not an object", `{"promptFeedback":"x"}`, false),
	both("urlMetadata status number", `{"candidates":[{"urlContextMetadata":{"urlMetadata":[{"retrievedUrl":"u","urlRetrievalStatus":1}]}}]}`, false),
	both("urlMetadata missing url", `{"candidates":[{"urlContextMetadata":{"urlMetadata":[{"urlRetrievalStatus":"s"}]}}]}`, false),
	both("grounding web missing uri", `{"candidates":[{"groundingMetadata":{"groundingChunks":[{"web":{"title":"t"}}]}}]}`, false),
	both("grounding image missing imageUri", `{"candidates":[{"groundingMetadata":{"groundingChunks":[{"image":{"sourceUri":"s"}}]}}]}`, false),
	both("grounding customMetadata missing key", `{"candidates":[{"groundingMetadata":{"groundingChunks":[{"retrievedContext":{"customMetadata":[{"stringValue":"v"}]}}]}}]}`, false),
	both("grounding numericValue string", `{"candidates":[{"groundingMetadata":{"groundingChunks":[{"retrievedContext":{"customMetadata":[{"key":"k","numericValue":"1"}]}}]}}]}`, false),
	both("grounding webSearchQueries number element", `{"candidates":[{"groundingMetadata":{"webSearchQueries":[1]}}]}`, false),
	both("grounding confidenceScores string", `{"candidates":[{"groundingMetadata":{"groundingSupports":[{"confidenceScores":["a"]}]}}]}`, false),
	both("grounding segment startIndex string", `{"candidates":[{"groundingMetadata":{"groundingSupports":[{"segment":{"startIndex":"0"}}]}}]}`, false),
	both("retrievalMetadata not an object", `{"candidates":[{"groundingMetadata":{"retrievalMetadata":5}}]}`, false),
	both("searchEntryPoint missing renderedContent", `{"candidates":[{"groundingMetadata":{"searchEntryPoint":{}}}]}`, false),
	both("responseId number", `{"responseId":1}`, false),

	// --- the two schemas differ
	// chunkSchema has `error` (google-error.ts:10-15); responseSchema has no
	// such key, so zod strips an `error` of any shape.
	{"error frame", `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`, true, true},
	{"error frame null code", `{"error":{"code":null,"message":"m","status":"S","details":[1,{"a":2}]}}`, true, true},
	{"error null", `{"error":null}`, true, true},
	{"error missing code", `{"error":{"message":"m","status":"S"}}`, false, true},
	{"error missing message", `{"error":{"code":1,"status":"S"}}`, false, true},
	{"error missing status", `{"error":{"code":1,"message":"m"}}`, false, true},
	{"error code string", `{"error":{"code":"1","message":"m","status":"S"}}`, false, true},
	{"error details not an array", `{"error":{"code":1,"message":"m","status":"S","details":{}}}`, false, true},
	{"error not an object", `{"error":"boom"}`, false, true},
	// responseSchema content: getContentSchema().nullish().or(z.object({}).strict()).
	// A content that is not an object fails both union members.
	{"content is a number", `{"candidates":[{"content":5}]}`, false, false},
}

func TestValidationMessageStream(t *testing.T) {
	for _, tt := range frameCases {
		t.Run(tt.name, func(t *testing.T) {
			got := ValidationMessage(tt.in)
			if tt.streamOK {
				if got != "" {
					t.Fatalf("ValidationMessage(%s) = %q, want valid", tt.in, got)
				}
				return
			}
			assertTypeValidationFailed(t, got, tt.in)
		})
	}
}

func TestGenerateValidationMessage(t *testing.T) {
	for _, tt := range frameCases {
		t.Run(tt.name, func(t *testing.T) {
			got := GenerateValidationMessage(tt.in)
			if tt.generateOK {
				if got != "" {
					t.Fatalf("GenerateValidationMessage(%s) = %q, want valid", tt.in, got)
				}
				return
			}
			assertTypeValidationFailed(t, got, tt.in)
		})
	}
}

func assertTypeValidationFailed(t *testing.T, got, in string) {
	t.Helper()
	if !strings.HasPrefix(got, "Type validation failed: Value: ") || !strings.Contains(got, "\nError message: [") {
		t.Fatalf("frame %s: message %q is not a TypeValidationError", in, got)
	}
}

// The exact TS error text for the failures an operator sees most: zod v4
// "invalid_type" issues carry the full path into the frame.
func TestValidationMessageExactText(t *testing.T) {
	tests := []struct {
		name, in, wantIssues string
	}{
		{
			"finishReason number",
			`{"candidates":[{"finishReason":1}]}`,
			"[\n  {\n    \"expected\": \"string\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"candidates\",\n      0,\n      \"finishReason\"\n    ],\n    \"message\": \"Invalid input: expected string, received number\"\n  }\n]",
		},
		{
			"top-level array",
			`[]`,
			"[\n  {\n    \"expected\": \"object\",\n    \"code\": \"invalid_type\",\n    \"path\": [],\n    \"message\": \"Invalid input: expected object, received array\"\n  }\n]",
		},
		{
			"missing error code is received undefined",
			`{"error":{"message":"m","status":"S"}}`,
			"[\n  {\n    \"expected\": \"number\",\n    \"code\": \"invalid_type\",\n    \"path\": [\n      \"error\",\n      \"code\"\n    ],\n    \"message\": \"Invalid input: expected number, received undefined\"\n  }\n]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ValidationMessage(tt.in)
			if want := "Type validation failed: Value: " + zodlite.CompactJSON(tt.in) + ".\nError message: " + tt.wantIssues; got != want {
				t.Fatalf("got\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// A union reports its members' issues together; a part that matches no
// member and is not an object lists all of them.
func TestPartUnionReportsInvalidUnion(t *testing.T) {
	got := zodlite.IssueText(ValidationMessage(`{"candidates":[{"content":{"parts":[{"text":5}]}}]}`))
	for _, want := range []string{`"code": "invalid_union"`, `"candidates"`, `"parts"`, `"message": "Invalid input"`} {
		if !strings.Contains(got, want) {
			t.Errorf("issue text lacks %s:\n%s", want, got)
		}
	}
}

func TestSchemaVariablesAreWired(t *testing.T) {
	if Response == nil || GenerateResponse == nil {
		t.Fatal("exported schemas are nil")
	}
	if got := zodlite.ValidationMessage(Response, `{"error":{"message":1}}`); got == "" {
		t.Fatal("Response must validate the in-stream error object")
	}
	if got := zodlite.ValidationMessage(GenerateResponse, `{"error":{"message":1}}`); got != "" {
		t.Fatalf("GenerateResponse must ignore an error key, got %q", got)
	}
}

// Every frame the stream decoder sees is validated, so a large one must not
// blow up: 20k parts is valid, and one bad part at the end is found.
func TestLargeFrames(t *testing.T) {
	part := `{"text":"x"}`
	good := `{"candidates":[{"content":{"parts":[` + strings.Repeat(part+",", 20000) + part + `]}}]}`
	if got := ValidationMessage(good); got != "" {
		t.Fatalf("large valid frame rejected: %.200s", got)
	}
	bad := strings.Replace(good, `]}}]}`, `,{"text":1}]}}]}`, 1)
	if got := ValidationMessage(bad); got == "" {
		t.Fatal("bad trailing part not detected")
	}
}

// TS promptFeedback also declares `blockReasonMessage: z.string().nullish()`
// (google-language-model.ts:2083-2089 and 2139-2145), so a non-string value
// fails validation there.
func TestPromptFeedbackBlockReasonMessageIsValidated(t *testing.T) {
	// PKGTESTS-1 (low, round 110): TS chunkSchema / responseSchema declare
	// promptFeedback.blockReasonMessage: z.string().nullish()
	// (google-language-model.ts 2086, 2142); a non-string is rejected like the
	// other mistyped promptFeedback members.
	for _, c := range []struct{ in, sibling string }{
		{`{"promptFeedback":{"blockReasonMessage":5}}`, `{"promptFeedback":{"blockReason":5}}`},
		{`{"promptFeedback":{"blockReasonMessage":true}}`, `{"promptFeedback":{"blockReason":true}}`},
		{`{"promptFeedback":{"blockReasonMessage":{}}}`, `{"promptFeedback":{"blockReason":{}}}`},
	} {
		for name, f := range map[string]func(string) string{"chunk": ValidationMessage, "generate": GenerateValidationMessage} {
			got := f(c.in)
			if got == "" || !strings.Contains(got, "blockReasonMessage") {
				t.Fatalf("%s %s: got %q, want a type error naming blockReasonMessage", name, c.in, got)
			}
			// same wording as a mistyped sibling member
			if want := strings.ReplaceAll(f(c.sibling), "blockReason", "blockReasonMessage"); got != want {
				t.Fatalf("%s %s: %q, want %q", name, c.in, got, want)
			}
		}
	}
	// ordinary values decode as before
	for _, ok := range []string{
		`{"promptFeedback":{"blockReasonMessage":"text"}}`,
		`{"promptFeedback":{"blockReasonMessage":null}}`,
		`{"promptFeedback":{"blockReason":"SAFETY"}}`,
		`{"promptFeedback":{}}`,
	} {
		if got, got2 := ValidationMessage(ok), GenerateValidationMessage(ok); got != "" || got2 != "" {
			t.Fatalf("%s rejected: %q / %q", ok, got, got2)
		}
	}
}
