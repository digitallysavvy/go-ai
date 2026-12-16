package bedrock_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
)

// Port of packages/amazon-bedrock/src/region-validation.test.ts, which runs
// the same three cases against the runtime, anthropic and mantle providers.
// The TS fetch mock is an http.Client over a counting transport. Go
// difference: an empty region option means unset (documented), so the TS input
// '' cannot be an invalid region and is not run; 'region\n' is run.

type tsrvTransport struct {
	mu   sync.Mutex
	urls []string
}

func (r *tsrvTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	// scheme://host/path from the parts: the runtime provider's request URL is Opaque, so URL.String() has no host
	r.urls = append(r.urls, req.URL.Scheme+"://"+req.URL.Host+req.URL.RequestURI())
	r.mu.Unlock()
	return nil, errors.New("captured")
}

func (r *tsrvTransport) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.urls)
}

type tsrvFactory struct {
	name string
	// model builds the model of the provider created with the options.
	model func(region, baseURL string, client *http.Client) (provider.LanguageModel, error)
}

func tsrvFactories() []tsrvFactory {
	return []tsrvFactory{
		{"runtime", func(region, baseURL string, c *http.Client) (provider.LanguageModel, error) {
			return bedrock.New(bedrock.Config{Region: region, APIKey: "test-key", BaseURL: baseURL, HTTPClient: c}).LanguageModel("test-model")
		}},
		{"anthropic", func(region, baseURL string, c *http.Client) (provider.LanguageModel, error) {
			return bedrockanthropic.New(bedrockanthropic.Config{Region: region, BearerToken: "test-key", BaseURL: baseURL, HTTPClient: c}).LanguageModel("test-model")
		}},
		{"mantle", func(region, baseURL string, c *http.Client) (provider.LanguageModel, error) {
			return mantle.CreateBedrockMantle(mantle.ProviderSettings{Region: region, APIKey: "test-key", BaseURL: baseURL, HTTPClient: c}).LanguageModel("test-model")
		}},
	}
}

func tsrvClearEndpointEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_BEDROCK_RUNTIME", "AWS_ENDPOINT_URL_BEDROCK_AGENT_RUNTIME", "AWS_REGION", "AWS_DEFAULT_REGION"} {
		t.Setenv(k, "")
	}
}

// generate builds the model and makes one DoGenerate call; a failure to build
// the model is the call's failure too (TS wraps both in Promise.resolve().then).
func tsrvGenerate(f tsrvFactory, region, baseURL string, rt *tsrvTransport, prompt types.Prompt) error {
	m, err := f.model(region, baseURL, &http.Client{Transport: rt})
	if err != nil {
		return err
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt})
	return err
}

var tsrvHello = types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}

func tsrvIsRegionError(t *testing.T, err error) {
	t.Helper()
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "region" {
		t.Fatalf("error = %T %v, want InvalidArgumentError on region", err, err)
	}
}

func TestTSPortRegionValidation(t *testing.T) {
	for _, f := range tsrvFactories() {
		f := f
		// TS: packages/amazon-bedrock/src/region-validation.test.ts :: ${name} region validation > rejects %j before fetching
		t.Run(f.name+"/rejects before fetching", func(t *testing.T) {
			for _, region := range []string{"evil.example.com/#", "user@internal:8080/#", "us-east-1/../..", "us east 1", "region\n"} {
				tsrvClearEndpointEnv(t)
				rt := &tsrvTransport{}
				err := tsrvGenerate(f, region, "", rt, tsrvHello)
				tsrvIsRegionError(t, err)
				if rt.count() != 0 {
					t.Fatalf("region %q: fetch called %d times", region, rt.count())
				}
			}
		})
		// TS: packages/amazon-bedrock/src/region-validation.test.ts :: ${name} region validation > uses the environment region
		t.Run(f.name+"/uses the environment region", func(t *testing.T) {
			tsrvClearEndpointEnv(t)
			t.Setenv("AWS_REGION", "user@internal/#")
			rt := &tsrvTransport{}
			err := tsrvGenerate(f, "", "", rt, types.Prompt{})
			tsrvIsRegionError(t, err)
			if rt.count() != 0 {
				t.Fatalf("fetch called %d times", rt.count())
			}
		})
		// TS: packages/amazon-bedrock/src/region-validation.test.ts :: ${name} region validation > sends to a custom endpoint regardless of unused region %j
		t.Run(f.name+"/custom endpoint with unused region", func(t *testing.T) {
			for _, region := range []string{"us-east-1", "not a region"} {
				tsrvClearEndpointEnv(t)
				rt := &tsrvTransport{}
				err := tsrvGenerate(f, region, "https://proxy.example/v1", rt, types.Prompt{})
				if err == nil || !strings.Contains(err.Error(), "captured") {
					t.Fatalf("region %q: error = %v, want the captured transport error", region, err)
				}
				if rt.count() == 0 || !strings.Contains(rt.urls[0], "https://proxy.example/v1") {
					t.Fatalf("region %q: urls = %v", region, rt.urls)
				}
			}
		})
	}
}
