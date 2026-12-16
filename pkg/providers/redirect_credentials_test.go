package providers_test

// The credential invariant of every provider: a provider credential (the API
// key header, Authorization, a SigV4 signature, any header of Config.Headers,
// cookies) is sent only to the origin (scheme, host, port) of the URL the
// provider built from its configured base URL. On a redirect to another origin
// (also https to http on the same host) every such header is dropped and stays
// dropped for the rest of the chain; a redirect within the origin keeps them.
//
// net/http alone does not give this: it strips only Authorization,
// WWW-Authenticate and Cookie, and a transport that injects a header per
// request adds it again on every hop. The test builds every provider of the
// registry through its New function (reflection, as the conformance matrix
// does), calls every model kind and method through a fake transport that
// answers each first request with a redirect and records every hop, and
// asserts on the hop requests. No network.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	bedrockmantle "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
	vertexxai "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/xai"
	"github.com/digitallysavvy/go-ai/pkg/providers/youcom"
)

const (
	redirOrigin = "conf-origin.example.test"
	redirOther  = "other-origin.example.test"
)

// redirSafeHeaders are the request headers that may reach a hop on another
// origin: they carry no credential and no tenant identity. Referer is set by
// net/http itself on the hop.
var redirSafeHeaders = map[string]bool{
	"accept": true, "accept-encoding": true, "accept-language": true,
	"user-agent": true, "content-type": true, "referer": true,
}

type redirRecord struct {
	id      int
	step    int
	url     string
	origin  string // scheme://host of the request URL fields (a URL with an opaque path prints without its host)
	headers http.Header
}

// redirProbe answers a request that is not a hop (no confhop query) with a
// redirect built by the mode and records its headers; a hop gets the next
// redirect of the chain or a 200 with an empty JSON object.
type redirProbe struct {
	mode   string // cross, same, downgrade, return
	status int

	mu    sync.Mutex
	next  int
	first map[int]redirRecord
	hops  []redirRecord
}

func newRedirProbe(mode string, status int) *redirProbe {
	return &redirProbe{mode: mode, status: status, first: map[int]redirRecord{}}
}

// location is the redirect target, relative to the origin of the first request
// of the chain (a provider may send some kinds to a fixed host such as fal.run).
func (p *redirProbe) location(id, step int) string {
	first := p.first[id].origin
	q := fmt.Sprintf("?confhop=%d&step=%d", id, step)
	switch p.mode {
	case "cross":
		return "https://" + redirOther + "/landing" + q
	case "same":
		return first + "/landing" + q
	case "downgrade":
		return "http://" + strings.TrimPrefix(first, strings.SplitN(first, "://", 2)[0]+"://") + "/landing" + q
	case "return":
		// first origin, another origin, back to the first origin
		if step == 1 {
			return "https://" + redirOther + "/landing" + q
		}
		return first + "/landing" + q
	}
	panic("mode " + p.mode)
}

func (p *redirProbe) redirect(req *http.Request, id, step int) *http.Response {
	return &http.Response{
		StatusCode: p.status,
		Status:     strconv.Itoa(p.status) + " " + http.StatusText(p.status),
		Header:     http.Header{"Location": []string{p.location(id, step)}},
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}
}

func (p *redirProbe) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
	q := req.URL.Query()
	p.mu.Lock()
	defer p.mu.Unlock()
	if hop := q.Get("confhop"); hop != "" {
		id, _ := strconv.Atoi(hop)
		step, _ := strconv.Atoi(q.Get("step"))
		p.hops = append(p.hops, redirRecord{id: id, step: step, url: req.URL.String(), headers: req.Header.Clone()})
		if p.mode == "return" && step == 1 {
			return p.redirect(req, id, 2), nil
		}
		return &http.Response{
			StatusCode: 200, Status: "200 OK",
			Header:  http.Header{"Content-Type": []string{"application/json"}},
			Body:    io.NopCloser(strings.NewReader("{}")),
			Request: req,
		}, nil
	}
	p.next++
	id := p.next
	p.first[id] = redirRecord{id: id, url: req.URL.String(), origin: req.URL.Scheme + "://" + req.URL.Host, headers: req.Header.Clone()}
	return p.redirect(req, id, 1), nil
}

// unsafe returns the header names of h outside the safe set, lower-cased.
func redirUnsafe(h http.Header) []string {
	var out []string
	for k := range h {
		if !redirSafeHeaders[strings.ToLower(k)] {
			out = append(out, strings.ToLower(k))
		}
	}
	sort.Strings(out)
	return out
}

// redirCheck asserts the invariant for one recorded flow of one mode and
// returns how many first requests carried a credential (for the vacuity check).
func redirCheck(t *testing.T, what string, p *redirProbe) (credentialed int) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.first {
		if len(redirUnsafe(f.headers)) > 0 {
			credentialed++
		}
	}
	for _, h := range p.hops {
		first, ok := p.first[h.id]
		if !ok {
			t.Errorf("%s: hop %s has no first request", what, h.url)
			continue
		}
		got := redirUnsafe(h.headers)
		switch {
		case p.mode == "same":
			// within the origin: everything the first request carried is kept
			for _, name := range redirUnsafe(first.headers) {
				if _, has := h.headers[http.CanonicalHeaderKey(name)]; !has {
					t.Errorf("%s: same-origin hop %s lost header %q", what, h.url, name)
				}
			}
		case p.mode == "return" && h.step == 1, p.mode == "cross", p.mode == "downgrade":
			if len(got) > 0 {
				t.Errorf("%s (%s): hop %s carries %v", what, p.mode, h.url, got)
			}
		case p.mode == "return" && h.step == 2:
			// back on the first origin, the chain has left it once: stays dropped
			if len(got) > 0 {
				t.Errorf("%s (return): hop back on the first origin carries %v", what, got)
			}
		}
	}
	return credentialed
}

var redirModes = []struct {
	mode   string
	status int
}{
	{"cross", http.StatusFound},
	{"cross", http.StatusTemporaryRedirect},
	{"same", http.StatusFound},
	{"same", http.StatusTemporaryRedirect},
	{"downgrade", http.StatusFound},
	{"downgrade", http.StatusTemporaryRedirect},
	{"return", http.StatusFound},
	{"return", http.StatusTemporaryRedirect},
}

func redirModeName(mode string, status int) string { return mode + "-" + strconv.Itoa(status) }

// redirVariants re-run a provider with another credential mode (the registry
// build uses the API key where the provider has one): the SigV4 signature and
// the OAuth bearer token are attached by their own transports.
var redirVariants = []struct {
	dir, name string
	mutate    func(cfg reflect.Value)
}{
	{"anthropicaws", "sigv4", func(c reflect.Value) {
		redirSet(c, "APIKey", "")
		redirSet(c, "AccessKeyID", "AKIDEXAMPLE0")
		redirSet(c, "SecretAccessKey", confSecret())
	}},
	{"bedrock", "sigv4", func(c reflect.Value) {
		redirSet(c, "APIKey", "")
		redirSet(c, "AWSAccessKeyID", "AKIDEXAMPLE0")
		redirSet(c, "AWSSecretAccessKey", confSecret())
	}},
	{"googlevertex", "oauth", func(c reflect.Value) { redirSet(c, "APIKey", ""); redirSet(c, "AccessToken", confSecret()) }},
}

func redirSet(cfg reflect.Value, name, v string) {
	if f := cfg.FieldByName(name); f.IsValid() && f.CanSet() && f.Kind() == reflect.String {
		f.SetString(v)
	}
}

func TestEveryProviderDropsCredentialsOnRedirect(t *testing.T) {
	type run struct {
		dir, name string
		mutate    func(cfg reflect.Value)
	}
	var runs []run
	for _, dir := range confRegistryDirs(t) {
		if fn := confProviderCtors[dir]; fn != nil && configHasHTTPClient(fn) {
			runs = append(runs, run{dir, dir, nil})
		}
	}
	for _, v := range redirVariants {
		runs = append(runs, run{v.dir, v.dir + "+" + v.name, v.mutate})
	}
	hdr := map[string]string{"X-Conf-Proxy-Token": confSecret() + "-header"}
	for _, r := range runs {
		r := r
		dir := r.dir
		t.Run(r.name, func(t *testing.T) {
			credentialed := map[string]int{}
			for _, m := range redirModes {
				name := redirModeName(m.mode, m.status)
				for _, kind := range confKinds {
					for _, method := range confMethods(kind) {
						probe := newRedirProbe(m.mode, m.status)
						p, err := confBuildWith(dir, "https://"+redirOrigin, hdr, func(cfg reflect.Value) {
							if f := cfg.FieldByName("HTTPClient"); f.IsValid() && f.CanSet() {
								f.Set(reflect.ValueOf(&http.Client{Transport: probe}))
							}
							if r.mutate != nil {
								r.mutate(cfg)
							}
						})
						if err != nil {
							t.Fatalf("construct: %v", err)
						}
						prev, had := confModelIDs[dir]
						if ids := fetchOptionModelIDs[dir]; ids != nil {
							confModelIDs[dir] = ids
						}
						model := confModel(p, dir, kind)
						if had {
							confModelIDs[dir] = prev
						} else {
							delete(confModelIDs, dir)
						}
						if model == nil {
							continue
						}
						ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
						_, _ = fetchOptionCall(ctx, dir, model, kind, method)
						cancel()
						credentialed[name] += redirCheck(t, r.name+"/"+kind+"/"+method, probe)
					}
				}
			}
			for _, m := range redirModes {
				name := redirModeName(m.mode, m.status)
				if credentialed[name] == 0 {
					t.Errorf("%s: no first request carried a credential header (mode %s): the test proved nothing for this provider", r.name, name)
				}
			}
		})
	}
}

// The provider packages below pkg/providers/<dir>/<sub> and the You.com tools
// are not in the registry (the registry lists the directories directly below
// pkg/providers); each builds its own clients and credential transports, so
// each is exercised here with the same probe.
func TestSubPackageProvidersDropCredentialsOnRedirect(t *testing.T) {
	tok := confSecret()
	hdr := map[string]string{"X-Conf-Proxy-Token": tok + "-header"}
	type site struct {
		name string
		call func(ctx context.Context, c *http.Client) error
	}
	lm := func(mk func(c *http.Client) (provider.LanguageModel, error)) func(ctx context.Context, c *http.Client) error {
		return func(ctx context.Context, c *http.Client) error {
			m, err := mk(c)
			if err != nil {
				return err
			}
			_, _ = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}})
			if st, err := m.DoStream(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}}); err == nil {
				_ = confStreamLife(st, "")
			}
			return nil
		}
	}
	sites := []site{
		{"googlevertex/xai", lm(func(c *http.Client) (provider.LanguageModel, error) {
			p, err := vertexxai.New(vertexxai.Config{
				BaseURL:     "https://" + redirOrigin + "/v1/projects/p/locations/global/endpoints/openapi",
				AccessToken: tok, Headers: hdr, HTTPClient: c,
			})
			if err != nil {
				return nil, err
			}
			return p.LanguageModel("xai/grok-4")
		})},
		{"googlevertex/anthropic", lm(func(c *http.Client) (provider.LanguageModel, error) {
			return vertexanthropic.New(vertexanthropic.Options{
				Project: "p", Location: "us-east5", BaseURL: "https://" + redirOrigin + "/v1/projects/p/locations/us-east5/publishers/anthropic/models",
				AuthToken: func(context.Context) (string, error) { return tok, nil },
				Headers:   hdr, HTTPClient: c,
			}).LanguageModel("claude-sonnet-4-5")
		})},
		{"bedrock/anthropic (sigv4)", lm(func(c *http.Client) (provider.LanguageModel, error) {
			return bedrockanthropic.New(bedrockanthropic.Config{
				Region: "us-east-1", BaseURL: "https://" + redirOrigin,
				Credentials: &bedrockanthropic.AWSCredentials{AccessKeyID: "AKIDEXAMPLE0", SecretAccessKey: tok},
				Headers:     hdr, HTTPClient: c,
			}).LanguageModel("anthropic.claude-sonnet-4-5")
		})},
		{"bedrock/anthropic (bearer)", lm(func(c *http.Client) (provider.LanguageModel, error) {
			return bedrockanthropic.New(bedrockanthropic.Config{
				Region: "us-east-1", BaseURL: "https://" + redirOrigin, BearerToken: tok, Headers: hdr, HTTPClient: c,
			}).LanguageModel("anthropic.claude-sonnet-4-5")
		})},
		{"bedrock/mantle (sigv4)", lm(func(c *http.Client) (provider.LanguageModel, error) {
			return bedrockmantle.New(bedrockmantle.ProviderSettings{
				Region: "us-east-1", BaseURL: "https://" + redirOrigin,
				AccessKeyID: "AKIDEXAMPLE0", SecretAccessKey: tok, Headers: hdr, HTTPClient: c,
			}).LanguageModel("openai.gpt-oss-120b")
		})},
		{"bedrock/mantle (api key)", lm(func(c *http.Client) (provider.LanguageModel, error) {
			return bedrockmantle.New(bedrockmantle.ProviderSettings{
				Region: "us-east-1", BaseURL: "https://" + redirOrigin, APIKey: tok, Headers: hdr, HTTPClient: c,
			}).Responses("openai.gpt-oss-120b")
		})},
		{"youcom tools", func(ctx context.Context, c *http.Client) error {
			cfg := youcom.YouToolsConfig{
				APIKey: tok, HTTPClient: c,
				SearchURL:   "https://" + redirOrigin + "/v1/search",
				ResearchURL: "https://" + redirOrigin + "/v1/research",
				ContentsURL: "https://" + redirOrigin + "/v1/contents",
			}
			_, _ = youcom.YouSearch(cfg).Execute(ctx, map[string]interface{}{"query": "hello"}, types.ToolExecutionOptions{})
			_, _ = youcom.YouResearch(cfg).Execute(ctx, map[string]interface{}{"input": "hello"}, types.ToolExecutionOptions{})
			_, _ = youcom.YouContents(cfg).Execute(ctx, map[string]interface{}{"urls": []interface{}{"https://example.test/a"}}, types.ToolExecutionOptions{})
			return nil
		}},
	}
	for _, s := range sites {
		s := s
		t.Run(s.name, func(t *testing.T) {
			credentialed := 0
			for _, m := range redirModes {
				probe := newRedirProbe(m.mode, m.status)
				ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
				err := s.call(ctx, &http.Client{Transport: probe})
				cancel()
				if err != nil {
					t.Fatalf("construct: %v", err)
				}
				probe.mu.Lock()
				n := len(probe.first)
				probe.mu.Unlock()
				if n == 0 {
					t.Fatalf("mode %s: no request was made", redirModeName(m.mode, m.status))
				}
				credentialed += redirCheck(t, s.name, probe)
			}
			if credentialed == 0 {
				t.Errorf("%s: no first request carried a credential header", s.name)
			}
		})
	}
}
