package azure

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
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// tsPortFakeClient returns an HTTP client whose transport is the given function: no
// test in this file can reach a real host.
func tsPortFakeClient(rt azureRoundTripper) *http.Client { return &http.Client{Transport: rt} }

// TS: packages/azure/src/azure-openai-provider.test.ts :: responses > doGenerate > custom tool > exposes the shared provider-defined custom tool factory
func TestTSPortAzureCustomToolFactory(t *testing.T) {
	tool := NewCustomTool().ToTool("my_tool")
	if tool.Type != types.ToolTypeProviderDefined || tool.ProviderID != "openai.custom" || tool.ProviderExecuted {
		t.Fatalf("custom tool = type %q id %q providerExecuted %v, want provider-defined openai.custom, not provider executed", tool.Type, tool.ProviderID, tool.ProviderExecuted)
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: responses > doGenerate > apply patch tool > should expose a client-executed Azure tool factory
func TestTSPortAzureApplyPatchToolFactory(t *testing.T) {
	tool := ApplyPatch()
	if tool.Type != types.ToolTypeProviderDefined || tool.ProviderID != "openai.apply_patch" {
		t.Fatalf("apply patch tool = type %q id %q", tool.Type, tool.ProviderID)
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: responses > doGenerate > shell tool > should expose the shared Azure shell factory
func TestTSPortAzureShellToolFactory(t *testing.T) {
	tool := Shell()
	if tool.Type != types.ToolTypeProviderDefined || tool.ProviderID != "openai.shell" {
		t.Fatalf("shell tool = type %q id %q", tool.Type, tool.ProviderID)
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: responses > doGenerate > tool search tool > should expose toolSearch as an Azure tool
func TestTSPortAzureToolSearchFactory(t *testing.T) {
	tool := ToolSearch(openaitool.ToolSearchArgs{})
	if tool.Type != types.ToolTypeProviderDefined || tool.ProviderID != "openai.tool_search" {
		t.Fatalf("tool search = type %q id %q", tool.Type, tool.ProviderID)
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: embedding > should expose the aggregate token limit
func TestTSPortAzureEmbeddingAggregateLimit(t *testing.T) {
	p := mustNewProvider(t, Config{ResourceName: "test-resource", APIKey: "k", HTTPClient: tsPortFakeClient(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("no request expected")
	})})
	m, err := p.EmbeddingModel("my-embedding")
	if err != nil {
		t.Fatal(err)
	}
	limited, ok := m.(provider.EmbeddingModelMaxInputBytesPerCall)
	if !ok {
		t.Fatalf("%T does not expose MaxInputBytesPerCall", m)
	}
	if got := limited.MaxInputBytesPerCall(); got != 300_000 {
		t.Fatalf("MaxInputBytesPerCall = %d, want 300000", got)
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: image > image editing capabilities > leaves capabilities unknown for arbitrary deployment names created with %s
func TestTSPortAzureImageCapabilitiesUnknownForFactories(t *testing.T) {
	p := mustNewProvider(t, Config{ResourceName: "test-resource", APIKey: "k", HTTPClient: tsPortFakeClient(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("no request expected")
	})})
	factories := map[string]func(string) (provider.ImageModel, error){"image": p.Image, "imageModel": p.ImageModel}
	for name, factory := range factories {
		for _, deployment := range []string{"gpt-image-production", "dall-e-3"} {
			t.Run(name+"/"+deployment, func(t *testing.T) {
				m, err := factory(deployment)
				if err != nil {
					t.Fatal(err)
				}
				if v := provider.ImageModelSupportsFileInputs(m); v != nil {
					t.Errorf("supportsFileInputs = %v, want unknown", *v)
				}
				if v := provider.ImageModelSupportsMaskInputs(m); v != nil {
					t.Errorf("supportsMaskInputs = %v, want unknown", *v)
				}
			})
		}
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: image > imageModel method > should create the same model as image method
func TestTSPortAzureImageModelAliasMatchesImage(t *testing.T) {
	p := mustNewProvider(t, Config{ResourceName: "test-resource", APIKey: "k"})
	a, err := p.ImageModel("dalle-deployment")
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Image("dalle-deployment")
	if err != nil {
		t.Fatal(err)
	}
	if a.Provider() != b.Provider() || a.ModelID() != b.ModelID() {
		t.Fatalf("ImageModel = %s/%s, Image = %s/%s", a.Provider(), a.ModelID(), b.Provider(), b.ModelID())
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: resourceName validation > rejects %j before sending a request
//
// Go validates the resource name in New (before any model exists), so no
// request can be sent; the transport counts calls. The empty string is the one
// input that differs: TS rejects it, Go reads an empty ResourceName as unset
// (documented difference), so New succeeds and the missing-name error appears
// at request time.
func TestTSPortAzureResourceNameRejectedBeforeRequest(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	client := tsPortFakeClient(func(*http.Request) (*http.Response, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return nil, errors.New("no request expected")
	})
	for _, name := range []string{
		"resource\n", "resource\r", "resource.example", "my_resource", "résource", "-resource", "resource-",
		strings.Repeat("a", 64), "user@internal:8080/#", "169.254.169.254:80/x#", "evil.example.com/#",
	} {
		t.Run(name, func(t *testing.T) {
			p, err := New(Config{ResourceName: name, APIKey: "test-key", HTTPClient: client})
			var invalid *providererrors.InvalidArgumentError
			if !errors.As(err, &invalid) || invalid.Field != "resourceName" {
				t.Fatalf("New(%q) = %v, %v; want InvalidArgumentError for resourceName", name, p, err)
			}
		})
	}
	t.Run("empty is unset", func(t *testing.T) {
		t.Setenv("AZURE_RESOURCE_NAME", "")
		p, err := New(Config{ResourceName: "", APIKey: "test-key", HTTPClient: client})
		if err != nil {
			t.Fatalf("New with an empty resource name: %v", err)
		}
		m, err := p.LanguageModel("test-deployment")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
		var lse *providererrors.LoadSettingError
		if !errors.As(err, &lse) {
			t.Fatalf("DoGenerate error = %v, want LoadSettingError", err)
		}
	})
	if calls != 0 {
		t.Fatalf("%d requests were sent", calls)
	}
}

// tsPortResourceHost makes one Responses call that the fake transport answers
// with a 500 and returns the host of the request URL.
func tsPortResourceHost(t *testing.T, resourceName string) (string, error) {
	t.Helper()
	var mu sync.Mutex
	var urls []string
	p, err := New(Config{ResourceName: resourceName, APIKey: "test-key", HTTPClient: tsPortFakeClient(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		urls = append(urls, r.URL.String())
		mu.Unlock()
		return azureJSONResponse(500, "{}", nil), nil
	})})
	if err != nil {
		t.Fatalf("New(%q): %v", resourceName, err)
	}
	m, err := p.LanguageModel("test-deployment")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	if len(urls) == 0 {
		t.Fatalf("no request was sent for %q (err %v)", resourceName, err)
	}
	return urls[0], err
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: resourceName validation > accepts a DNS-label resource name
func TestTSPortAzureAcceptsDNSLabelResourceName(t *testing.T) {
	u, err := tsPortResourceHost(t, "my-resource")
	if err == nil {
		t.Fatal("the 500 response must fail the call")
	}
	if !strings.Contains(u, "https://my-resource.openai.azure.com/") {
		t.Fatalf("request URL = %q", u)
	}
}

// TS: packages/azure/src/azure-openai-provider.test.ts :: resourceName validation > accepts the DNS-label boundary case %j
func TestTSPortAzureAcceptsDNSLabelBoundaryCases(t *testing.T) {
	for _, name := range []string{"a", strings.Repeat("a", 63), "My-Resource-1"} {
		t.Run(name, func(t *testing.T) {
			u, err := tsPortResourceHost(t, name)
			if err == nil {
				t.Fatal("the 500 response must fail the call")
			}
			host := strings.TrimPrefix(u, "https://")
			host = host[:strings.Index(host, "/")]
			if want := strings.ToLower(name) + ".openai.azure.com"; host != want {
				t.Fatalf("host = %q, want %q", host, want)
			}
		})
	}
}

