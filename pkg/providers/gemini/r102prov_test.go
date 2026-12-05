package gemini

import "testing"

// googleLanguageModelOptions (google-language-model-options.ts at 3435be9d27):
// every key is `.optional()`, none nullish, so a key present with null fails at
// every depth, and so does a null array item. tsReject marks the zod outcome.
func TestR102provLanguageOptionNullsFollowZod(t *testing.T) {
	type M = map[string]interface{}
	type L = []interface{}
	cases := []struct {
		name     string
		opts     M
		tsReject bool
	}{
		{"responseModalities", M{"responseModalities": nil}, true},
		{"thinkingConfig", M{"thinkingConfig": nil}, true},
		{"thinkingBudget", M{"thinkingConfig": M{"thinkingBudget": nil}}, true},
		{"includeThoughts", M{"thinkingConfig": M{"includeThoughts": nil}}, true},
		{"thinkingLevel", M{"thinkingConfig": M{"thinkingLevel": nil}}, true},
		{"cachedContent", M{"cachedContent": nil}, true},
		{"structuredOutputs", M{"structuredOutputs": nil}, true},
		{"safetySettings", M{"safetySettings": nil}, true},
		{"safetySettings null item", M{"safetySettings": L{nil}}, true},
		{"safety category null", M{"safetySettings": L{M{"category": nil, "threshold": "OFF"}}}, true},
		{"safety threshold null", M{"safetySettings": L{M{"category": "HARM_CATEGORY_HARASSMENT", "threshold": nil}}}, true},
		{"threshold", M{"threshold": nil}, true},
		{"audioTimestamp", M{"audioTimestamp": nil}, true},
		{"labels", M{"labels": nil}, true},
		{"labels value", M{"labels": M{"a": nil}}, true},
		{"mediaResolution", M{"mediaResolution": nil}, true},
		{"imageConfig", M{"imageConfig": nil}, true},
		{"aspectRatio", M{"imageConfig": M{"aspectRatio": nil}}, true},
		{"imageSize", M{"imageConfig": M{"imageSize": nil}}, true},
		{"personGeneration", M{"imageConfig": M{"personGeneration": nil}}, true},
		{"prominentPeople", M{"imageConfig": M{"prominentPeople": nil}}, true},
		{"imageOutputOptions", M{"imageConfig": M{"imageOutputOptions": nil}}, true},
		{"mimeType", M{"imageConfig": M{"imageOutputOptions": M{"mimeType": nil}}}, true},
		{"compressionQuality", M{"imageConfig": M{"imageOutputOptions": M{"compressionQuality": nil}}}, true},
		{"retrievalConfig", M{"retrievalConfig": nil}, true},
		{"latLng", M{"retrievalConfig": M{"latLng": nil}}, true},
		{"latitude", M{"retrievalConfig": M{"latLng": M{"latitude": nil, "longitude": 1}}}, true},
		{"longitude", M{"retrievalConfig": M{"latLng": M{"latitude": 1, "longitude": nil}}}, true},
		{"streamFunctionCallArguments", M{"streamFunctionCallArguments": nil}, true},
		{"serviceTier", M{"serviceTier": nil}, true},
		{"continuationToken", M{"continuationToken": nil}, true},
		{"sharedRequestType", M{"sharedRequestType": nil}, true},
		{"requestType", M{"requestType": nil}, true},
		{"absent keys", M{"thinkingConfig": M{}, "imageConfig": M{"imageOutputOptions": M{}}, "retrievalConfig": M{}}, false},
		{"unknown nested key null is stripped", M{"thinkingConfig": M{"other": nil}}, false},
	}
	for _, c := range cases {
		err := checkLanguageModelOptions(c.opts)
		if (err != nil) != c.tsReject {
			t.Errorf("%s: zod rejects=%v, Go error=%v", c.name, c.tsReject, err)
		}
	}
}
