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
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	internalhttp "github.com/digitallysavvy/go-ai/pkg/internal/http"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// fetchOptionExceptions lists provider directories whose Config has no
// HTTPClient field, each with a true reason. A directory that is not here and
// has no field fails the test, so a new provider cannot omit the option; a row
// with an empty reason fails too.
var fetchOptionExceptions = map[string]string{
	"gemini": "internal package of google and googlevertex: it takes the already configured internalhttp client of its host, whose own Config has HTTPClient",
}

// fetchOptionFixedHosts are the hosts TS hard-codes for some kinds instead of
// the configured baseURL: fal's speech, transcription and video models use
// absolute https://fal.run/... and https://queue.fal.run/... paths
// (packages/fal/src/fal-speech-model.ts:108, fal-transcription-model.ts:118,
// fal-video-model.ts:228). The caller's transport of the test maps them to the
// test server, so those requests are carried, counted and never leave the
// machine.
var fetchOptionFixedHosts = map[string]bool{"fal.run": true, "queue.fal.run": true}

// hermeticTransport is the caller's client of the test: it carries a request
// to the test server (a fixed fal host is mapped onto it), refuses any other
// host (the request never leaves the machine) and counts both.
type hermeticTransport struct {
	host string
	mu   sync.Mutex
	sent int
	deny int
}

func (c *hermeticTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if fetchOptionFixedHosts[r.URL.Host] {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = "http", c.host
	}
	c.mu.Lock()
	if r.URL.Host != c.host {
		c.deny++
		c.mu.Unlock()
		return nil, fmt.Errorf("hermetic test: request to %s refused", r.URL.Host)
	}
	c.sent++
	c.mu.Unlock()
	return hermeticBase.RoundTrip(r)
}

var hermeticBase http.RoundTripper = &http.Transport{}

func (c *hermeticTransport) counts() (sent, denied int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sent, c.deny
}

// processRefuser replaces http.DefaultTransport and the SDK's default client
// transport for the test: a request that bypasses the caller's client reaches it,
// fails the test and never leaves the machine.
type processRefuser struct {
	t    *testing.T
	base http.RoundTripper
}

func (p processRefuser) RoundTrip(r *http.Request) (*http.Response, error) {
	p.t.Errorf("a request bypassed the caller's HTTPClient: %s %s", r.Method, r.URL)
	return nil, fmt.Errorf("hermetic test: %s refused", r.URL)
}

func configHasHTTPClient(fn interface{}) bool {
	t := reflect.TypeOf(fn).In(0)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	f, ok := t.FieldByName("HTTPClient")
	return ok && f.Type == reflect.TypeOf((*http.Client)(nil))
}

func TestTSHTTPClientOptionEveryProviderHasIt(t *testing.T) {
	for dir, reason := range fetchOptionExceptions {
		if strings.TrimSpace(reason) == "" {
			t.Errorf("exception row %q has no reason", dir)
		}
	}
	for _, dir := range confRegistryDirs(t) {
		fn := confProviderCtors[dir]
		if fn == nil || configHasHTTPClient(fn) {
			continue
		}
		if _, ok := fetchOptionExceptions[dir]; !ok {
			t.Errorf("%s: Config has no HTTPClient field and no exception row", dir)
		}
	}
}

// For every provider with the option, every model kind, every method (generate
// and stream, embed and embedMany) and the Completion / Chat / Conversation
// factories: the requests the test server saw are exactly the requests the
// caller's transport carried, so no request of any step bypasses the caller's
// client. The caller's transport also refuses every host but the test server,
// so the test cannot reach a real service.
func TestTSHTTPClientOptionReachesEveryModelKind(t *testing.T) {
	oldDefault, oldSDK := http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport
	// The caller's transports forward through a private base transport.
	hermeticBase = &http.Transport{}
	http.DefaultTransport = processRefuser{t: t}
	internalhttp.DefaultHTTPClient.Transport = processRefuser{t: t}
	t.Cleanup(func() {
		http.DefaultTransport, internalhttp.DefaultHTTPClient.Transport = oldDefault, oldSDK
	})
	for _, dir := range confRegistryDirs(t) {
		fn := confProviderCtors[dir]
		if fn == nil || !configHasHTTPClient(fn) {
			continue
		}
		dir := dir
		t.Run(dir, func(t *testing.T) {
			exercised := 0
			check := func(what string, srv *confServer, ct *hermeticTransport, err error, fixedHost bool) {
				time.Sleep(20 * time.Millisecond)
				saw := len(srv.Requests())
				sent, denied := ct.counts()
				// A flow that polls until the test's own deadline ends with one request
				// in flight that the server had not recorded yet.
				inFlight := err != nil && strings.Contains(err.Error(), "deadline exceeded") && sent == saw+1
				if saw != sent && !inFlight {
					t.Errorf("%s: the server saw %d requests, the caller's client carried %d (err = %v)", what, saw, sent, err)
				}
				if denied > 0 && !fixedHost {
					t.Errorf("%s: %d request(s) went to a host that is not the configured base URL (err = %v)", what, denied, err)
				}
				if sent+denied == 0 && !isUnsupportedModelErr(err) {
					t.Errorf("%s: no request was made and the error is not an unsupported-model error (err = %v)", what, err)
				}
				if sent+denied > 0 {
					exercised++
				}
			}
			for _, kind := range confKinds {
				for _, method := range confMethods(kind) {
					srv := newConfServer(confOK)
					host := strings.TrimPrefix(srv.URL, "http://")
					ct := &hermeticTransport{host: host}
					p, err := confBuildWithClient(dir, srv.URL, &http.Client{Transport: ct})
					if err != nil {
						srv.Stop()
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
						srv.Stop()
						continue
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					_, err = fetchOptionCall(ctx, dir, m, kind, method)
					cancel()
					check(kind+"/"+method, srv, ct, err, false)
					srv.Stop()
				}
			}
			// Language-model factories that build their own inner provider.
			for _, name := range []string{"CompletionModel", "ChatModel", "ConversationModel"} {
				for _, stream := range []bool{false, true} {
					srv := newConfServer(confOK)
					ct := &hermeticTransport{host: strings.TrimPrefix(srv.URL, "http://")}
					p, err := confBuildWithClient(dir, srv.URL, &http.Client{Transport: ct})
					if err != nil {
						srv.Stop()
						t.Fatalf("construct: %v", err)
					}
					mt := reflect.ValueOf(p).MethodByName(name)
					if !mt.IsValid() || mt.Type().NumIn() != 1 {
						srv.Stop()
						continue
					}
					out := mt.Call([]reflect.Value{reflect.ValueOf("m")})
					lm, ok := out[0].Interface().(provider.LanguageModel)
					if !ok || lm == nil || (len(out) == 2 && !out[1].IsNil()) {
						srv.Stop()
						continue
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					var callErr error
					if stream {
						var st provider.TextStream
						if st, callErr = lm.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}}); callErr == nil {
							callErr = confStreamLife(st, "")
						}
					} else {
						_, callErr = lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}})
					}
					cancel()
					check(fmt.Sprintf("%s stream=%v", name, stream), srv, ct, callErr, false)
					srv.Stop()
				}
			}
			if exercised == 0 {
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
