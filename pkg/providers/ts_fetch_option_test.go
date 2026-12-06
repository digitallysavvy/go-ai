package providers_test

// TS: packages/alibaba/src/alibaba-provider.test.ts :: AlibabaProvider > embedding > should pass custom fetch to embedding model
//
// Every TS provider package takes a `fetch` setting that every model of the
// provider uses. The Go counterpart is the `HTTPClient *http.Client` field of
// the provider Config. This test builds each provider through its New
// function with a counting client and checks, for every model kind the
// provider exposes, that the request goes through that client.

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// fetchOptionExceptions lists provider directories whose Config has no
// HTTPClient field, each with the reason. A directory that is not here and
// has no field fails the test, so a new provider cannot omit the option.
var fetchOptionExceptions = map[string]string{
	"gemini":    "internal package of google and googlevertex: it takes the already configured internalhttp client of its host, whose own Config has HTTPClient",
	"lmnt":      "Go-only provider with no TS package; its constructor builds no HTTP client (no model kind is implemented)",
	"ollama":    "Go-only provider with no TS package (TS reaches Ollama through openai-compatible)",
	"stability": "Go-only provider with no TS package",
	"vercel":    "TS has no @ai-sdk/vercel fetch seam in this pin; the Go provider wraps the openai provider",
	"scaledown": "",
	"testdata":  "",
}

type countingTransport struct {
	mu   sync.Mutex
	hits int
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.hits++
	c.mu.Unlock()
	return http.DefaultTransport.RoundTrip(r)
}

func (c *countingTransport) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits
}

func configHasHTTPClient(fn interface{}) bool {
	t := reflect.TypeOf(fn).In(0)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	f, ok := t.FieldByName("HTTPClient")
	return ok && f.Type == reflect.TypeOf((*http.Client)(nil))
}

func TestTSHTTPClientOptionReachesEveryModelKind(t *testing.T) {
	for _, dir := range confRegistryDirs(t) {
		fn := confProviderCtors[dir]
		if fn == nil {
			continue
		}
		if !configHasHTTPClient(fn) {
			if _, ok := fetchOptionExceptions[dir]; !ok {
				t.Errorf("%s: Config has no HTTPClient field (TS provider settings have fetch) and no exception row", dir)
			}
			continue
		}
		t.Run(dir, func(t *testing.T) {
			kinds := 0
			for _, kind := range confKinds {
				kind := kind
				methods := confMethods(kind)
				method := methods[len(methods)-1]
				if kind == "language" {
					method = "generate"
				}
				ct := &countingTransport{}
				srv := newConfServer(confOK)
				defer srv.Stop()
				p, err := confBuildWithClient(dir, srv.URL, &http.Client{Transport: ct})
				if err != nil {
					t.Fatalf("construct: %v", err)
				}
				prev, had := confModelIDs[dir]
				if ids := fetchOptionModelIDs[dir]; ids != nil {
					confModelIDs[dir] = ids
				}
				m := confModel(p, dir, kind)
				if had {
					confModelIDs[dir] = prev
				} else {
					delete(confModelIDs, dir)
				}
				if m == nil {
					continue
				}
				kinds++
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, err = fetchOptionCall(ctx, dir, m, kind, method)
				cancel()
				if ct.count() == 0 {
					if isUnsupportedModelErr(err) {
						continue // the model kind is a stub that sends nothing
					}
					t.Errorf("%s: the caller's HTTPClient was not used (err = %v)", kind, err)
				}
			}
			// Extra language-model factories that build their own inner provider.
			for _, name := range []string{"CompletionModel", "ChatModel", "ConversationModel"} {
				ct := &countingTransport{}
				srv := newConfServer(confOK)
				defer srv.Stop()
				p, err := confBuildWithClient(dir, srv.URL, &http.Client{Transport: ct})
				if err != nil {
					t.Fatalf("construct: %v", err)
				}
				mt := reflect.ValueOf(p).MethodByName(name)
				if !mt.IsValid() || mt.Type().NumIn() != 1 {
					continue
				}
				out := mt.Call([]reflect.Value{reflect.ValueOf("m")})
				lm, ok := out[0].Interface().(provider.LanguageModel)
				if !ok || lm == nil || (len(out) == 2 && !out[1].IsNil()) {
					continue
				}
				kinds++
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_, err = lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}})
				cancel()
				if ct.count() == 0 && !isUnsupportedModelErr(err) {
					t.Errorf("%s: the caller's HTTPClient was not used (err = %v)", name, err)
				}
			}
			if kinds == 0 {
				t.Fatal("no model kind was exercised")
			}
		})
	}
}

// fetchOptionModelIDs holds the model ids a constructor validates.
var fetchOptionModelIDs = map[string]map[string]string{
	"google":       {"image": "gemini-2.5-flash-image"},
	"googlevertex": {"image": "gemini-2.5-flash-image"},
	"klingai":      {"video": "kling-v2.6-t2v"},
}

// fetchOptionCall makes the smallest valid call of one model kind.
func fetchOptionCall(ctx context.Context, dir string, m interface{}, kind, method string) (interface{}, error) {
	if dir == "topaz" {
		switch mm := m.(type) {
		case provider.ImageModel:
			return mm.DoGenerate(ctx, &provider.ImageGenerateOptions{Prompt: "x", Files: []provider.ImageFile{{Type: "file", Data: []byte{1, 2, 3}, MediaType: "image/png"}}})
		case provider.VideoModelV3:
			return mm.DoGenerate(ctx, &provider.VideoModelV3CallOptions{N: 1, Resolution: "1280x720", InputReferences: []provider.VideoModelV3File{{Type: "file", MediaType: "video/mp4", Data: []byte{1, 2, 3}}}})
		}
	}
	return confCallModel(ctx, m, confCell{Kind: kind, Method: method}, confCall{kind: kind, method: method})
}

func confBuildWithClient(dir, base string, client *http.Client) (provider.Provider, error) {
	return confBuildWith(dir, base, nil, func(cfg reflect.Value) {
		f := cfg.FieldByName("HTTPClient")
		if f.IsValid() && f.CanSet() {
			f.Set(reflect.ValueOf(client))
		}
	})
}

func isUnsupportedModelErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, w := range []string{"not support", "unsupported", "does not", "not implemented", "no such model"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}
