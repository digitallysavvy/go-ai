package bedrock

import (
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func r102clsaProvider() *Provider {
	return New(Config{Region: "us-east-1", AWSAccessKeyID: "a", AWSSecretAccessKey: "b"})
}

func r102clsaChat(v interface{}) (map[string]interface{}, error) {
	m := NewLanguageModel(r102clsaProvider(), "amazon.nova-pro-v1:0")
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}
	if v != nil {
		opts.ProviderOptions = map[string]interface{}{"amazonBedrock": v}
	}
	args, err := m.getArgs(opts)
	if err != nil {
		return nil, err
	}
	return args.Body, nil
}

func r102clsaImage(v interface{}) (map[string]interface{}, error) {
	m := NewImageModel(r102clsaProvider(), "amazon.nova-canvas-v1:0")
	opts := &provider.ImageGenerateOptions{Prompt: "p"}
	if v != nil {
		opts.ProviderOptions = map[string]interface{}{"amazonBedrock": v}
	}
	body, _, err := m.buildRequestBody(opts)
	return body, err
}

func r102clsaRerank(v interface{}) (map[string]interface{}, error) {
	m := NewRerankingModel(r102clsaProvider(), "amazon.rerank-v1:0")
	opts := &provider.RerankOptions{Query: "q", Documents: []string{"a"}}
	if v != nil {
		opts.ProviderOptions = map[string]interface{}{"amazonBedrock": v}
	}
	return m.buildRequestBody(opts)
}

func r102clsaIsArgError(err error) bool {
	var ia *providererrors.InvalidArgumentError
	return errors.As(err, &ia)
}

// S14: every key of the Bedrock option schemas is z.optional(), never
// nullish: an explicit null fails like any other wrong type.
func TestR102clsaExplicitNullOptionIsRejected(t *testing.T) {
	for name, opts := range map[string]map[string]interface{}{
		"structuredOutputMode":         {"structuredOutputMode": nil},
		"serviceTier":                  {"serviceTier": nil},
		"additionalModelRequestFields": {"additionalModelRequestFields": nil},
		"anthropicBeta":                {"anthropicBeta": nil},
		"requestMetadata":              {"requestMetadata": nil},
		"reasoningConfig":              {"reasoningConfig": nil},
		"reasoningConfig.type":         {"reasoningConfig": map[string]interface{}{"type": nil}},
		"reasoningConfig.budgetTokens": {"reasoningConfig": map[string]interface{}{"budgetTokens": nil}},
		"reasoningConfig.effort":       {"reasoningConfig": map[string]interface{}{"maxReasoningEffort": nil}},
		"reasoningConfig.display":      {"reasoningConfig": map[string]interface{}{"display": nil}},
	} {
		if _, err := r102clsaChat(opts); !r102clsaIsArgError(err) {
			t.Errorf("chat %s: err = %v, want InvalidArgumentError", name, err)
		}
	}
	if err := validateChatProviderOptions(map[string]interface{}{"anthropic": map[string]interface{}{"disableParallelToolUse": nil}}); !r102clsaIsArgError(err) {
		t.Errorf("anthropic disableParallelToolUse: %v", err)
	}
	if err := validateChatProviderOptions(map[string]interface{}{"anthropic": map[string]interface{}{"structuredOutputMode": nil}}); !r102clsaIsArgError(err) {
		t.Errorf("anthropic structuredOutputMode: %v", err)
	}
	for _, key := range []string{"dimensions", "normalize", "embeddingDimension", "embeddingPurpose", "inputType", "truncate", "outputDimension"} {
		if err := validateEmbeddingProviderOptions(map[string]interface{}{"amazonBedrock": map[string]interface{}{key: nil}}); !r102clsaIsArgError(err) {
			t.Errorf("embedding %s: %v", key, err)
		}
	}
	for _, key := range []string{"quality", "negativeText", "cfgScale", "style", "taskType", "maskPrompt", "outPaintingMode", "similarityStrength"} {
		if _, err := r102clsaImage(map[string]interface{}{key: nil}); !r102clsaIsArgError(err) {
			t.Errorf("image %s: %v", key, err)
		}
	}
	for _, key := range []string{"nextToken", "additionalModelRequestFields"} {
		if _, err := r102clsaRerank(map[string]interface{}{key: nil}); !r102clsaIsArgError(err) {
			t.Errorf("rerank %s: %v", key, err)
		}
	}
	// A null namespace is absent (parseProviderOptions: providerOptions[name] == null).
	if _, err := r102clsaChat(map[string]interface{}(nil)); err != nil {
		t.Errorf("null namespace: %v", err)
	}
}

// S14 for the part-level options (text, image, file parts and reasoning).
func TestR102clsaExplicitNullPartOptionIsRejected(t *testing.T) {
	for name, po := range map[string]map[string]interface{}{
		"guardContent":           {"amazonBedrock": map[string]interface{}{"guardContent": nil}},
		"guardContentQualifiers": {"amazonBedrock": map[string]interface{}{"guardContentQualifiers": nil}},
	} {
		if _, _, err := bedrockTextGuardContentOptions(po); !r102clsaIsArgError(err) {
			t.Errorf("text %s: %v", name, err)
		}
	}
	if _, err := bedrockImageGuardContentOptions(map[string]interface{}{"bedrock": map[string]interface{}{"guardContent": nil}}); !r102clsaIsArgError(err) {
		t.Errorf("image guardContent: %v", err)
	}
	if _, err := bedrockCitationsEnabled(map[string]interface{}{"amazonBedrock": map[string]interface{}{"citations": nil}}); !r102clsaIsArgError(err) {
		t.Errorf("citations: %v", err)
	}
	for _, key := range []string{"signature", "redactedData", "redactedContent"} {
		_, _, _, _, _, _, err := bedrockReasoningMetadata(types.ReasoningContent{ProviderOptions: map[string]interface{}{"amazonBedrock": map[string]interface{}{key: nil}}})
		if !r102clsaIsArgError(err) {
			t.Errorf("reasoning %s: %v", key, err)
		}
	}
	// A null namespace is absent.
	if _, _, err := bedrockTextGuardContentOptions(map[string]interface{}{"amazonBedrock": nil}); err != nil {
		t.Errorf("null namespace: %v", err)
	}
}

// Class A.
func TestR102clsaNilOptionsAreAbsent(t *testing.T) {
	wantC, _ := r102clsaChat(nil)
	wantI, _ := r102clsaImage(nil)
	wantR, _ := r102clsaRerank(nil)
	for name, v := range map[string]interface{}{
		"typed nil model ptr":  (*ModelOptions)(nil),
		"typed nil image ptr":  (*ImageModelOptions)(nil),
		"typed nil rerank ptr": (*RerankingOptions)(nil),
		"typed nil embed ptr":  (*EmbeddingOptions)(nil),
		"nil map":              map[string]interface{}(nil),
		"nil str map":          map[string]string(nil),
		"zero model ptr":       &ModelOptions{},
		"zero rerank ptr":      &RerankingOptions{},
	} {
		if got, err := r102clsaChat(v); err != nil || !reflect.DeepEqual(got, wantC) {
			t.Errorf("chat %s: %v, %v", name, got, err)
		}
		if got, err := r102clsaImage(v); err != nil || !reflect.DeepEqual(got, wantI) {
			t.Errorf("image %s: %v, %v", name, got, err)
		}
		if got, err := r102clsaRerank(v); err != nil || !reflect.DeepEqual(got, wantR) {
			t.Errorf("rerank %s: %v, %v", name, got, err)
		}
		if err := validateEmbeddingProviderOptions(providerutils.NormalizeOptionsJSON(map[string]interface{}{"amazonBedrock": v})); err != nil {
			t.Errorf("embed %s: %v", name, err)
		}
	}
}

// Class B: the schemas read exact keys; another case is an unknown key.
func TestR102clsaKeysAreCaseSensitive(t *testing.T) {
	wantI, _ := r102clsaImage(nil)
	if got, err := r102clsaImage(map[string]interface{}{"Quality": "premium", "CfgScale": 7.0, "TaskType": "INPAINTING"}); err != nil || !reflect.DeepEqual(got, wantI) {
		t.Errorf("image: %v, %v", got, err)
	}
	wantR, _ := r102clsaRerank(nil)
	if got, err := r102clsaRerank(map[string]interface{}{"NextToken": "t", "AdditionalModelRequestFields": map[string]interface{}{"a": 1}}); err != nil || !reflect.DeepEqual(got, wantR) {
		t.Errorf("rerank: %v, %v", got, err)
	}
	if got := bedrockEmbeddingOptions(map[string]interface{}{"amazonBedrock": map[string]interface{}{"InputType": "clustering", "Truncate": "END"}}); got != nil && !reflect.DeepEqual(*got, EmbeddingOptions{}) {
		t.Errorf("embedding: %+v", got)
	}
}

// Class C: the typed structs put into providerOptions give the request their
// map twins do.
func TestR102clsaTypedStructEqualsMap(t *testing.T) {
	ti, err1 := r102clsaImage(&ImageModelOptions{Quality: "premium", NegativeText: "n", CfgScale: 7, CfgScaleSet: true, Style: "PHOTOREALISM", TaskType: "TEXT_IMAGE", SimilarityStrength: 0.5, SimilarityStrengthSet: true})
	mi, err2 := r102clsaImage(map[string]interface{}{"quality": "premium", "negativeText": "n", "cfgScale": 7, "style": "PHOTOREALISM", "taskType": "TEXT_IMAGE", "similarityStrength": 0.5})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(ti, mi) {
		t.Fatalf("image typed %v (%v)\nmap   %v (%v)", ti, err1, mi, err2)
	}
	if reflect.DeepEqual(ti, mustImageBody(t)) {
		t.Fatalf("typed image options ignored: %v", ti)
	}
	// cfgScale 0 is a given value (CfgScaleSet), as in the map form.
	tz, err1 := r102clsaImage(&ImageModelOptions{CfgScale: 0, CfgScaleSet: true})
	mz, err2 := r102clsaImage(map[string]interface{}{"cfgScale": 0})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(tz, mz) {
		t.Fatalf("image zero typed %v (%v)\nmap   %v (%v)", tz, err1, mz, err2)
	}

	next := "tok"
	tr, err1 := r102clsaRerank(&RerankingOptions{NextToken: &next, AdditionalModelRequestFields: map[string]interface{}{"a": 1.0}})
	mr, err2 := r102clsaRerank(map[string]interface{}{"nextToken": "tok", "additionalModelRequestFields": map[string]interface{}{"a": 1.0}})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(tr, mr) || tr["nextToken"] != "tok" {
		t.Fatalf("rerank typed %v (%v)\nmap   %v (%v)", tr, err1, mr, err2)
	}
	// An empty additionalModelRequestFields object that was set is sent.
	te, err1 := r102clsaRerank(&RerankingOptions{AdditionalModelRequestFields: map[string]interface{}{}, AdditionalModelRequestFieldsSet: true})
	me, err2 := r102clsaRerank(map[string]interface{}{"additionalModelRequestFields": map[string]interface{}{}})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(te, me) {
		t.Fatalf("rerank empty typed %v (%v)\nmap   %v (%v)", te, err1, me, err2)
	}

	budget, yes := 2048, true
	tc, err1 := r102clsaChat(&ModelOptions{ReasoningConfig: &ReasoningConfig{Type: "enabled", BudgetTokens: &budget}, ServiceTier: "flex", AdditionalModelRequestFields: map[string]interface{}{"k": "v"}, StructuredOutputMode: "jsonTool", DisableParallelToolUse: &yes})
	mc, err2 := r102clsaChat(map[string]interface{}{"reasoningConfig": map[string]interface{}{"type": "enabled", "budgetTokens": 2048}, "serviceTier": "flex", "additionalModelRequestFields": map[string]interface{}{"k": "v"}, "structuredOutputMode": "jsonTool", "disableParallelToolUse": true})
	if err1 != nil || err2 != nil || !reflect.DeepEqual(tc, mc) {
		t.Fatalf("chat typed %v (%v)\nmap   %v (%v)", tc, err1, mc, err2)
	}

	// The same validation errors.
	_, typedErr := r102clsaImage(&ImageModelOptions{Quality: "bogus"})
	_, mapErr := r102clsaImage(map[string]interface{}{"quality": "bogus"})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("image typed %v, map %v", typedErr, mapErr)
	}
	_, typedErr = r102clsaChat(&ModelOptions{ServiceTier: "bogus"})
	_, mapErr = r102clsaChat(map[string]interface{}{"serviceTier": "bogus"})
	if typedErr == nil || mapErr == nil || typedErr.Error() != mapErr.Error() {
		t.Fatalf("chat typed %v, map %v", typedErr, mapErr)
	}
}

func mustImageBody(t *testing.T) map[string]interface{} {
	t.Helper()
	body, err := r102clsaImage(nil)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
