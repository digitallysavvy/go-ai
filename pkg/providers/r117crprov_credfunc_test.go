package providers_test

// Round 117 CR phase, slice crprov, item 2b. Every provider config with a
// per-request credential function (APIKeyFunc / AuthTokenFunc /
// BearerTokenFunc, one field at a time) x behaviour of the function x entry
// point of the provider's first model kind. The function first returns a good
// key (the request must carry it), then misbehaves. For each misbehaviour:
// the call fails with an error, zero requests are sent (so none carries an
// empty or the stale credential), nothing panics or hangs, and no goroutine
// started by the call is left.
// R117_CRPROV_CRED_TSV=<file> writes every violating row.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	bedrockanthropic "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	bedrockmantle "github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

const r117crprovGoodKey = "r117crprov-good-key-0123456789"

type r117crprovBehaviour struct {
	name string
	run  func(ctx context.Context, started chan<- struct{}) (string, error)
}

func r117crprovBehaviours() []r117crprovBehaviour {
	return []r117crprovBehaviour{
		{"error", func(context.Context, chan<- struct{}) (string, error) { return "", errors.New("vault down") }},
		{"empty", func(context.Context, chan<- struct{}) (string, error) { return "", nil }},
		{"blank", func(context.Context, chan<- struct{}) (string, error) { return " \t\n", nil }},
		{"panic-string", func(context.Context, chan<- struct{}) (string, error) { panic("vault panic") }},
		{"panic-error", func(context.Context, chan<- struct{}) (string, error) { panic(errors.New("vault panic")) }},
		{"panic-nil", func(context.Context, chan<- struct{}) (string, error) { panic(nil) }},
		{"goexit", func(context.Context, chan<- struct{}) (string, error) { runtime.Goexit(); return "", nil }},
		{"block-until-cancel", func(ctx context.Context, started chan<- struct{}) (string, error) {
			started <- struct{}{}
			<-ctx.Done()
			return "", ctx.Err()
		}},
	}
}

// r117crprovTarget builds one provider with the credential function set in
// the named field (no static credential) against base.
type r117crprovTarget struct {
	name  string
	hosts []string
	build func(base string, fn providerutils.APIKeyFunc) (provider.Provider, error)
}

var r117crprovFuncType = reflect.TypeOf(providerutils.APIKeyFunc(nil))

func r117crprovTargets(t *testing.T) []r117crprovTarget {
	var out []r117crprovTarget
	for _, dir := range confRegistryDirs(t) {
		fn, ok := confProviderCtors[dir]
		if !ok {
			continue
		}
		pt := reflect.TypeOf(fn).In(0)
		if pt.Kind() == reflect.Pointer {
			pt = pt.Elem()
		}
		for i := 0; i < pt.NumField(); i++ {
			f := pt.Field(i)
			if f.Type != r117crprovFuncType {
				continue
			}
			dir, field := dir, f.Name
			out = append(out, r117crprovTarget{
				name:  dir + "." + field,
				hosts: r116hostsOf(dir),
				build: func(base string, kf providerutils.APIKeyFunc) (provider.Provider, error) {
					return confBuildWith(dir, base, nil, func(cfg reflect.Value) {
						// No static credential next to the function (the pair is an error by itself).
						for _, n := range []string{"APIKey", "AccessKey", "SecretKey", "SecretID", "AccessToken", "SecretAccessKey", "AWSSecretAccessKey", "AccessKeyID", "AWSAccessKeyID", "AuthToken"} {
							if v := cfg.FieldByName(n); v.IsValid() && v.CanSet() && v.Kind() == reflect.String {
								v.SetString("")
							}
						}
						cfg.FieldByName(field).Set(reflect.ValueOf(kf))
					})
				},
			})
		}
	}
	out = append(out,
		r117crprovTarget{name: "bedrock/anthropic.BearerTokenFunc", build: func(base string, kf providerutils.APIKeyFunc) (provider.Provider, error) {
			return r117crprovLMProvider{lm: func(id string) (provider.LanguageModel, error) {
				return bedrockanthropic.New(bedrockanthropic.Config{Region: "us-east-1", BaseURL: base, BearerTokenFunc: kf}).LanguageModel("anthropic.claude-3-5-sonnet-20240620-v1:0")
			}}, nil
		}},
		r117crprovTarget{name: "bedrock/mantle.APIKeyFunc", build: func(base string, kf providerutils.APIKeyFunc) (provider.Provider, error) {
			return r117crprovLMProvider{lm: func(id string) (provider.LanguageModel, error) {
				return bedrockmantle.New(bedrockmantle.ProviderSettings{Region: "us-east-1", BaseURL: base, APIKeyFunc: kf}).LanguageModel("m")
			}}, nil
		}},
	)
	return out
}

// r117crprovLMProvider serves only language models (the two sub-packages).
type r117crprovLMProvider struct {
	provider.Provider
	lm func(id string) (provider.LanguageModel, error)
}

func (p r117crprovLMProvider) LanguageModel(id string) (provider.LanguageModel, error) {
	return p.lm(id)
}

func r117crprovSees(reqs []confReq, needle string) bool {
	for _, r := range reqs {
		if strings.Contains(r.URI, needle) || strings.Contains(string(r.Body), needle) {
			return true
		}
		for _, vs := range r.Header {
			for _, v := range vs {
				if strings.Contains(v, needle) {
					return true
				}
			}
		}
	}
	return false
}

func TestR117crprovCredentialFuncMatrix(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider config with a credential function")
	}
	var rows []string
	cells := 0
	targets := r117crprovTargets(t)
	for _, tg := range targets {
		srv := newConfServer(confOK)
		var restore func()
		if len(tg.hosts) > 0 {
			restore = r116redirectHosts(tg.hosts, srv.URL)
		}
		cleanup := func() {
			if restore != nil {
				restore()
			}
			srv.Stop()
		}
		row := func(why string) { rows = append(rows, tg.name+"\t"+why) }

		for _, b := range r117crprovBehaviours() {
			if tg.name == "openresponses.APIKeyFunc" && (b.name == "empty" || b.name == "blank") {
				// The Open Responses key is optional (local servers need none): an empty result
				// sends no Authorization header (round 118, TestR118providersOpenResponsesOptionalKeyFunc).
				continue
			}
			cells++
			calls := 0
			started := make(chan struct{}, 4)
			kf := func(ctx context.Context) (string, error) {
				calls++
				if calls == 1 {
					return r117crprovGoodKey, nil
				}
				return b.run(ctx, started)
			}
			pv, err := tg.build(srv.URL, kf)
			if err != nil {
				row("construct: " + err.Error())
				break
			}
			var m interface{}
			kind := ""
			for _, k := range confKinds {
				if m = confModel(pv, strings.SplitN(tg.name, ".", 2)[0], k); m != nil {
					kind = k
					break
				}
			}
			if kind == "" && strings.HasPrefix(tg.name, "bedrock/") {
				lm, _ := pv.LanguageModel("m")
				if lm != nil {
					m, kind = lm, "language"
				}
			}
			if m == nil {
				row("no model")
				break
			}
			cell := confCell{Kind: kind, Method: confMethods(kind)[0]}
			call := func(ctx context.Context) (err error) {
				pnc, hang := confGuard(b.name, 10*time.Second, func() {
					if im, ok := m.(provider.ImageModel); ok && strings.HasPrefix(tg.name, "topaz.") {
						// Topaz enhances an input image: the generic call has none.
						_, err = im.DoGenerate(ctx, &provider.ImageGenerateOptions{Files: []provider.ImageFile{{Type: "url", URL: "https://x.example/a.png"}}})
						return
					}
					_, err = confCallModel(ctx, m, cell, confCall{})
				})
				if pnc != "" {
					return fmt.Errorf("PANIC %s", pnc)
				}
				if hang != "" {
					return fmt.Errorf("HANG %s", hang)
				}
				return err
			}
			// call 1: the good key reaches the wire
			srv.mu.Lock()
			srv.reqs = nil
			srv.mu.Unlock()
			_ = call(context.Background())
			if !r117crprovSees(srv.Requests(), r117crprovGoodKey) {
				row(b.name + ": the good key never reached the wire (first call); not testable here")
				continue
			}
			// call 2: the function misbehaves
			srv.mu.Lock()
			srv.reqs = nil
			srv.mu.Unlock()
			snap := gosnap.Take()
			ctx, cancel := context.WithCancel(context.Background())
			if b.name == "block-until-cancel" {
				go func() { <-started; cancel() }()
			}
			err = call(ctx)
			cancel()
			reqs := srv.Requests()
			switch {
			case err == nil:
				row(b.name + ": the call succeeded")
			case strings.HasPrefix(err.Error(), "PANIC") || strings.HasPrefix(err.Error(), "HANG"):
				row(b.name + ": " + strings.SplitN(err.Error(), "\n", 2)[0])
			}
			if len(reqs) != 0 {
				stale := ""
				if r117crprovSees(reqs, r117crprovGoodKey) {
					stale = " (carrying the STALE good key)"
				}
				row(fmt.Sprintf("%s: %d request(s) sent%s", b.name, len(reqs), stale))
			}
			if left := snap.Wait(10 * time.Second); len(left) > 0 {
				row(fmt.Sprintf("%s: %d goroutine(s) left, first: %s", b.name, len(left), strings.SplitN(left[0], "\n", 3)[len(strings.SplitN(left[0], "\n", 3))-1]))
			}
		}
		cleanup()
	}
	sort.Strings(rows)
	if out := os.Getenv("R117_CRPROV_CRED_TSV"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d targets, %d cells, %d rows", len(targets), cells, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d violations; first: %s", len(rows), rows[0])
	}
}
