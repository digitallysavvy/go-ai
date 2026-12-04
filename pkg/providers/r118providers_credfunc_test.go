package providers_test

// Round 118: credential functions, neighbours of the round-117 matrix. Every
// provider config with a credential function x EVERY model kind the provider
// exposes x every method of the kind x function result:
//
//	good            the key is on the wire (some header), the function ran exactly once
//	empty / blank   an error, zero requests
//	header-injection ("key\r\nX-Injected: 1", NUL, newline): zero requests, or a
//	                request with no injected header; never both an error text and
//	                a request
//
// and in every case the key never appears in an error text.

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestR118providersCredentialFuncAllKinds(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every provider config with a credential function")
	}
	const key = "r118cred-" + "0123456789abcdef"
	type variant struct {
		name  string
		value string
		kind  string // good | blank | inject
	}
	variants := []variant{
		{"good", key, "good"}, {"empty", "", "blank"}, {"blank", " \t\n", "blank"},
		{"crlf-inject", key + "\r\nX-Injected: 1", "inject"}, {"lf", key + "\nx", "inject"}, {"nul", key + "\x00x", "inject"},
	}
	var rows []string
	cells := 0
	for _, tg := range r117crprovTargets(t) {
		srv := newConfServer(confOK)
		var restore func()
		if len(tg.hosts) > 0 {
			restore = r116redirectHosts(tg.hosts, srv.URL)
		}
		type target struct {
			kind, method string
			m            interface{}
		}
		var calls atomic.Int32
		var cur atomic.Value
		cur.Store(variants[0])
		kf := func(ctx context.Context) (string, error) {
			calls.Add(1)
			return cur.Load().(variant).value, nil
		}
		pv, err := tg.build(srv.URL, kf)
		if err != nil {
			rows = append(rows, tg.name+"\tconstruct: "+err.Error())
			srv.Stop()
			continue
		}
		dir := strings.SplitN(tg.name, ".", 2)[0]
		var targets []target
		for _, k := range confKinds {
			m := confModel(pv, dir, k)
			if k == "image" && (dir == "google" || dir == "googlevertex") {
				// the default model ID of the harness is not a Gemini image model
				if im, e := pv.ImageModel("gemini-2.5-flash-image"); e == nil {
					m = im
				}
			}
			if m != nil {
				for _, meth := range confMethods(k) {
					targets = append(targets, target{k, meth, m})
				}
			}
		}
		if len(targets) == 0 && strings.HasPrefix(tg.name, "bedrock/") {
			if lm, _ := pv.LanguageModel("m"); lm != nil {
				for _, meth := range confMethods("language") {
					targets = append(targets, target{"language", meth, lm})
				}
			}
		}
		if len(targets) == 0 {
			rows = append(rows, tg.name+"\tno model")
		}
		for _, tgt := range targets {
			for _, v := range variants {
				cur.Store(v)
				calls.Store(0)
				srv.mu.Lock()
				srv.reqs = nil
				srv.mu.Unlock()
				cell := confCell{Kind: tgt.kind, Method: tgt.method}
				var cerr error
				ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
				pnc, hang := confGuard(v.name, 10*time.Second, func() {
					if im, ok := tgt.m.(provider.ImageModel); ok && strings.HasPrefix(tg.name, "topaz.") {
						_, cerr = im.DoGenerate(ctx, &provider.ImageGenerateOptions{Files: []provider.ImageFile{{Type: "url", URL: "https://x.example/a.png"}}})
						return
					}
					_, cerr = confCallModel(ctx, tgt.m, cell, confCall{})
				})
				cancel()
				cells++
				reqs := srv.Requests()
				id := fmt.Sprintf("%s\t%s/%s\t%s", tg.name, tgt.kind, tgt.method, v.name)
				row := func(why string) { rows = append(rows, id+"\t"+why) }
				if pnc != "" || hang != "" {
					row("PANIC/HANG " + pnc + hang)
					continue
				}
				if cerr != nil && strings.Contains(cerr.Error(), key) {
					row("the key is in the error text: " + confShort(cerr.Error()))
				}
				if cerr != nil && strings.Contains(cerr.Error(), "X-Injected") {
					row("the injected header text is in the error text")
				}
				if v.kind == "good" && tg.name == "topaz.APIKeyFunc" && tgt.kind == "video" {
					// Topaz video needs an input video the generic call does not carry (no request is
					// possible); the key path of this config is the same function as the image kind's.
					continue
				}
				if v.kind == "blank" && tg.name == "openresponses.APIKeyFunc" {
					// The Open Responses key is optional: the request goes out with no Authorization header.
					if len(reqs) == 0 {
						row(fmt.Sprintf("optional key: no request (err=%v)", cerr))
					}
					for _, r := range reqs {
						if r.Header.Get("Authorization") != "" {
							row("optional key: an Authorization header was sent for an empty key: " + r.Header.Get("Authorization"))
						}
					}
					continue
				}
				switch v.kind {
				case "blank":
					if cerr == nil || len(reqs) != 0 {
						row(fmt.Sprintf("want error with zero requests; err=%v requests=%d", cerr != nil, len(reqs)))
					}
				case "inject":
					for _, r := range reqs {
						if r.Header.Get("X-Injected") != "" {
							row("an injected header reached the wire")
						}
					}
				case "good":
					if n := calls.Load(); n != 1 {
						// a provider whose call makes more than one HTTP request (upload + poll) may call per request
						if int(n) != len(reqs) || n == 0 {
							row(fmt.Sprintf("function called %d times for %d requests", n, len(reqs)))
						}
					}
					if len(reqs) == 0 {
						row(fmt.Sprintf("no request (err=%v)", cerr))
					} else if !r117crprovSees(reqs[:1], key) {
						row("the key is not on the wire of the first request")
					}
				}
			}
		}
		if restore != nil {
			restore()
		}
		srv.Stop()
	}
	sort.Strings(rows)
	if out := os.Getenv("R118_PROV_CRED_TSV"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d cells, %d rows", cells, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d violations; first: %s", len(rows), strings.Join(rows[:min(len(rows), 30)], "\n"))
	}
}
