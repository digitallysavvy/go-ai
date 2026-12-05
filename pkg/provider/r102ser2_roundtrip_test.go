package provider_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
	"github.com/digitallysavvy/go-ai/pkg/providers/googlevertex"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const r102ser2RTSecret = "R102S2-RT-SECRET"

// r102ser2RoundTrip serializes a model, sends it through JSON like a workflow
// boundary, deserializes it, serializes it again and returns both configs.
func r102ser2RoundTrip(t *testing.T, model provider.LanguageModel) (first, second map[string]interface{}) {
	t.Helper()
	s1, err := provider.SerializeModel(model)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), r102ser2RTSecret) {
		t.Fatalf("credential in serialized model: %s", data)
	}
	var wire provider.SerializedModel
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	restored, err := provider.DeserializeModel(wire)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := provider.SerializeModel(restored)
	if err != nil {
		t.Fatal(err)
	}
	data2, _ := json.Marshal(s2.Config)
	var again map[string]interface{}
	_ = json.Unmarshal(data2, &again)
	return wire.Config, again
}

func r102ser2AssertNested(t *testing.T, first, second map[string]interface{}, key, field string, want float64) {
	t.Helper()
	nested, _ := first[key].(map[string]interface{})
	if nested == nil || nested[field] != want {
		t.Fatalf("%s lost in the serialized config: %v", key, first)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("config changed over a round trip:\nfirst  %v\nsecond %v", first, second)
	}
}

func TestR102ser2RoundTripKeepsNestedSettings(t *testing.T) {
	t.Run("googlevertex ToolResultDownloads", func(t *testing.T) {
		p, err := googlevertex.New(googlevertex.Config{
			Project: "proj", Location: "us-central1", AccessToken: r102ser2RTSecret,
			Headers:             map[string]string{"X-Team": "a", "x-functions-key": r102ser2RTSecret},
			ToolResultDownloads: googlevertex.ToolResultDownloadsConfig{MaxBytes: 12345},
		})
		if err != nil {
			t.Fatal(err)
		}
		model, err := p.LanguageModel("gemini-2.5-flash")
		if err != nil {
			t.Fatal(err)
		}
		first, second := r102ser2RoundTrip(t, model)
		r102ser2AssertNested(t, first, second, "ToolResultDownloads", "MaxBytes", 12345)
		if first["Project"] != "proj" || first["Location"] != "us-central1" {
			t.Fatalf("settings lost: %v", first)
		}
		if h, _ := first["headers"].(map[string]interface{}); h["X-Team"] != "a" || len(h) != 1 {
			t.Fatalf("headers = %v", first["headers"])
		}
	})
	t.Run("openai BatchResultDownloads", func(t *testing.T) {
		p := openai.New(openai.Config{APIKey: r102ser2RTSecret, BatchResultDownloads: providerutils.BatchResultDownloads{MaxLineBytes: 4096}})
		model, err := p.LanguageModel("gpt-4o")
		if err != nil {
			t.Fatal(err)
		}
		first, second := r102ser2RoundTrip(t, model)
		r102ser2AssertNested(t, first, second, "BatchResultDownloads", "MaxLineBytes", 4096)
	})
	t.Run("anthropic BatchResultDownloads", func(t *testing.T) {
		p := anthropic.New(anthropic.Config{APIKey: r102ser2RTSecret, BatchResultDownloads: providerutils.BatchResultDownloads{MaxLineBytes: 4096}})
		model, err := p.LanguageModel("claude-sonnet-4-5")
		if err != nil {
			t.Fatal(err)
		}
		first, second := r102ser2RoundTrip(t, model)
		r102ser2AssertNested(t, first, second, "BatchResultDownloads", "MaxLineBytes", 4096)
	})
	t.Run("google BatchResultDownloads", func(t *testing.T) {
		p := google.New(google.Config{APIKey: r102ser2RTSecret, BatchResultDownloads: providerutils.BatchResultDownloads{MaxLineBytes: 4096}})
		model, err := p.LanguageModel("gemini-2.5-flash")
		if err != nil {
			t.Fatal(err)
		}
		first, second := r102ser2RoundTrip(t, model)
		r102ser2AssertNested(t, first, second, "BatchResultDownloads", "MaxLineBytes", 4096)
	})
	t.Run("gateway BatchResultDownloads", func(t *testing.T) {
		p, err := gateway.New(gateway.Config{APIKey: r102ser2RTSecret, BatchResultDownloads: providerutils.BatchResultDownloads{MaxLineBytes: 4096}})
		if err != nil {
			t.Fatal(err)
		}
		model, err := p.LanguageModel("openai/gpt-4o")
		if err != nil {
			t.Fatal(err)
		}
		first, second := r102ser2RoundTrip(t, model)
		r102ser2AssertNested(t, first, second, "BatchResultDownloads", "MaxLineBytes", 4096)
	})
}

// A nested credential struct (AWS credentials) never travels, the rest does.
func TestR102ser2NestedAWSCredentialsDropped(t *testing.T) {
	cfg := bedrockanthropic.Config{
		Region: "eu-west-1",
		Credentials: &bedrockanthropic.AWSCredentials{
			AccessKeyID: "AKIAABCDEFGHIJKLMNOP", SecretAccessKey: r102ser2RTSecret, SessionToken: r102ser2RTSecret,
		},
	}
	got := provider.SerializableConfig(cfg)
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), r102ser2RTSecret) || strings.Contains(string(b), "AKIA") {
		t.Fatalf("credential in %s", b)
	}
	if got["Region"] != "eu-west-1" {
		t.Fatalf("Region lost: %s", b)
	}
	// Even through a harmless name, the fields of the struct are credentials.
	type holder struct {
		Cloud *bedrockanthropic.AWSCredentials
	}
	b, _ = json.Marshal(provider.SerializableConfig(holder{cfg.Credentials}))
	if strings.Contains(string(b), r102ser2RTSecret) || strings.Contains(string(b), "AKIA") {
		t.Fatalf("credential in %s", b)
	}
}
