// Package tsfixture drives Go language models with recorded and inline
// wire payloads taken from the TypeScript AI SDK's tests and compares the
// result with the TS vitest snapshots (extracted to JSON). It exists only to
// support parity tests.
package tsfixture

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Case is one TS test that feeds a canned response through a model and
// snapshots the output.
type Case struct {
	Test        string                 `json:"test"`
	Response    *Response              `json:"response"`
	CallKind    string                 `json:"callKind"`
	ModelID     string                 `json:"modelId"`
	TopDescribe string                 `json:"topDescribe"`
	Suspect     bool                   `json:"suspect"`
	CallArgs    string                 `json:"callArgs"`
	Call        map[string]interface{} `json:"call"`
	Exps        []Expectation          `json:"exps"`
	Asserts     []Assertion            `json:"asserts"`
	// FnArgs are the evaluated arguments of the function a function-level test
	// calls (extractor --fn=NAME); FnArgSrc are their TS source.
	FnArgs   []interface{}     `json:"fnArgs"`
	FnArgSrc []string          `json:"fnArgSrc"`
	Aliases  map[string]string `json:"aliases"`
	// Routes are the responses of a TS test that sets several URLs of its
	// test server, or a response function (extractor --asserts). When set,
	// Run serves each request the response of the route whose path matches
	// the request path (see matchRoute), counting requests per route, and
	// Response is not served.
	Routes []Route `json:"routes"`
	// ProviderSettings are the JSON-serializable settings of a provider the
	// TS test creates itself (`const provider = createX({...})`) and calls
	// (extractor --asserts); see CaseProviderSettings.
	ProviderSettings map[string]interface{} `json:"providerSettings,omitempty"`
}

// CaseProviderSettings holds, while Run builds a case's model, the
// ProviderSettings of that case (nil when the TS test uses the file's
// shared model), so the test's model factory can apply them (for example
// provider-level headers).
var CaseProviderSettings map[string]interface{}

// Route is the response a TS test set for one URL of its test server
// (`server.urls[URL].response = ...`).
type Route struct {
	// Path is the URL path of the TS test (for example
	// /v1beta/interactions/v1_poll-test).
	Path     string    `json:"path"`
	Response *Response `json:"response"`
}

// Response is the canned wire response.
type Response struct {
	Kind   string          `json:"kind"`   // json | chunks | fixture-json | fixture-chunks
	Body   json.RawMessage `json:"body"`   // raw, to keep the key order of the wire body
	Chunks []interface{}   `json:"chunks"` // SSE text, or JSON events that are sent as data: lines
	Name   string          `json:"name"`
	Raw    string          `json:"raw"` // fixture file content
	Error  string          `json:"error"`
	// Headers the TS test server sent with the response.
	Headers map[string]string `json:"headers"`
	// Status and Text are the status code and body of an "error" response
	// (and the status of an "empty" one) in a queue.
	Status int    `json:"status"`
	Text   string `json:"text"`
	// Next are the responses a TS test queued after this one
	// (`.response = [first, ...next]`): the test server serves the n-th
	// queued response to the n-th request and 404 {"error":"Not Found"} after
	// the last. Without Next, every request gets this response.
	Next []*Response `json:"next"`
	// Repeat serves the last response of the queue to every later request
	// instead of the 404: the results of a TS response function
	// (`.response = () => ...`), which the test server calls per request.
	Repeat bool `json:"repeat"`
}

// Expectation is one snapshot assertion.
type Expectation struct {
	Expr string      `json:"expr"`
	Snap interface{} `json:"snap"`
}

// LoadCases reads the extracted cases JSON.
func LoadCases(t *testing.T, path string) []Case {
	t.Helper()
	b, err := readCaseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cs []Case
	if err := json.Unmarshal(b, &cs); err != nil {
		t.Fatal(err)
	}
	registerOrderedToolInputs(b, cs)
	return cs
}

// orderedToolInputs maps a tool-call input object of a loaded case prompt
// (by map identity) to its JSON text in the key order the TS test wrote it,
// which TS JSON.stringify(part.input) keeps and a Go map loses. The entry
// holds the map, so its address is not reused while registered.
var orderedToolInputs sync.Map // uintptr -> orderedToolInput

type orderedToolInput struct {
	m    map[string]interface{}
	text string
}

// registerOrderedToolInputs records the source-order JSON text of every
// object `input` of a tool-call part in each case's call.prompt.
func registerOrderedToolInputs(raw []byte, cs []Case) {
	tree, ok := jsonorder.Parse(raw)
	arr, isArr := tree.([]interface{})
	if !ok || !isArr || len(arr) != len(cs) {
		return
	}
	get := func(v interface{}, key string) interface{} {
		if o, ok := v.(*jsonorder.Object); ok && o != nil {
			x, _ := o.Get(key)
			return x
		}
		return nil
	}
	for i := range cs {
		orderedMsgs, _ := get(get(arr[i], "call"), "prompt").([]interface{})
		msgs, _ := cs[i].Call["prompt"].([]interface{})
		if len(orderedMsgs) != len(msgs) {
			continue
		}
		for j, mv := range msgs {
			msg, _ := mv.(map[string]interface{})
			parts, _ := msg["content"].([]interface{})
			orderedParts, _ := get(orderedMsgs[j], "content").([]interface{})
			if len(parts) != len(orderedParts) {
				continue
			}
			for k, pv := range parts {
				part, _ := pv.(map[string]interface{})
				in, isMap := part["input"].(map[string]interface{})
				orderedIn, isObj := get(orderedParts[k], "input").(*jsonorder.Object)
				if part["type"] != "tool-call" || !isMap || !isObj || in == nil {
					continue
				}
				orderedToolInputs.Store(reflect.ValueOf(in).Pointer(), orderedToolInput{m: in, text: jsonorder.Stringify(orderedIn)})
			}
		}
	}
}

// orderedToolInputText is the registered source-order JSON text of m.
func orderedToolInputText(m map[string]interface{}) (string, bool) {
	v, ok := orderedToolInputs.Load(reflect.ValueOf(m).Pointer())
	if !ok {
		return "", false
	}
	e := v.(orderedToolInput)
	if reflect.ValueOf(e.m).Pointer() != reflect.ValueOf(m).Pointer() {
		return "", false
	}
	return e.text, true
}

var simpleCall = regexp.MustCompile(`^\{ prompt: [A-Z_]+,?( includeRawChunks: false,?)? \}$`)

// Simple reports whether the TS call used only the default prompt.
func (c Case) Simple() bool { return simpleCall.MatchString(c.CallArgs) }

var evalPathSnapshots bool

// EvalPathSnapshots makes Run also compare snapshots of arbitrary expressions
// (request headers, aliased values, nested result fields) that earlier suites
// skipped. It is off by default so those suites keep their original coverage;
// a test opts in for its own run.
func EvalPathSnapshots(t *testing.T) {
	t.Helper()
	prev := evalPathSnapshots
	evalPathSnapshots = true
	t.Cleanup(func() { evalPathSnapshots = prev })
}

// StreamBodyEncoder, when set, turns the canned stream lines (one JSON
// document per line) into the response body and content type. Providers whose
// stream is not SSE (Amazon Bedrock's AWS event stream) set it.
var StreamBodyEncoder func(lines []string) (contentType string, body []byte)

// serve writes the response the case's test server sends to its call-th
// request (0-based).
func (c Case) serve(w http.ResponseWriter, call int) {
	c.Response.serveNth(w, call)
}

// serveNth writes the response of the queue headed by r for its call-th
// request (0-based).
func (r *Response) serveNth(w http.ResponseWriter, call int) {
	if len(r.Next) > 0 && call > 0 {
		switch {
		case call <= len(r.Next):
			r = r.Next[call-1]
		case r.Repeat:
			r = r.Next[len(r.Next)-1]
		default:
			notFound(w) // TS test server: no queued response left
			return
		}
	}
	r.serve(w)
}

func notFound(w http.ResponseWriter) {
	w.Header()["Date"] = nil // the TS test server sends no Date header
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, `{"error":"Not Found"}`)
}

// matchRoute returns the index of the route a request for path goes to, or
// -1. The Go provider's base URL replaces the TS one, so a path matches a
// route whose TS path equals it or ends with it (TS /v1beta/interactions,
// Go /interactions), or that it ends with; the longest such route wins.
func matchRoute(routes []Route, path string) int {
	best, bestLen := -1, -1
	for i, r := range routes {
		if r.Response == nil {
			continue
		}
		// both paths start with "/", so a suffix match is segment aligned
		ok := r.Path == path ||
			(len(path) > 1 && strings.HasSuffix(r.Path, path)) ||
			(len(r.Path) > 1 && strings.HasSuffix(path, r.Path))
		if ok && len(r.Path) > bestLen {
			best, bestLen = i, len(r.Path)
		}
	}
	return best
}

func (r *Response) serve(w http.ResponseWriter) {
	// The TS test server (msw) sends only the headers a response sets; Go's
	// server would add a Date header, which providers read as the response
	// timestamp (TS: undefined).
	w.Header()["Date"] = nil
	if r.Kind == "chunks" || r.Kind == "fixture-chunks" {
		// TS createTestServer stream-chunks: these defaults, then the case's
		// own headers over them.
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
	}
	for k, v := range r.Headers {
		w.Header().Set(k, v)
	}
	if StreamBodyEncoder != nil && (r.Kind == "chunks" || r.Kind == "fixture-chunks") {
		var lines []string
		src := r.chunkStrings()
		if r.Kind == "fixture-chunks" {
			src = strings.Split(r.Raw, "\n")
		}
		for _, l := range src {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		ct, body := StreamBodyEncoder(lines)
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(body)
		return
	}
	switch r.Kind {
	case "json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(r.Body)
	case "fixture-json":
		// TS prepareJsonFixtureResponse serves JSON.stringify(JSON.parse(
		// fixture)): the compact text (and its content-length).
		w.Header().Set("Content-Type", "application/json")
		var compact bytes.Buffer
		if json.Compact(&compact, []byte(r.Raw)) == nil {
			w.Header().Set("Content-Length", strconv.Itoa(compact.Len()))
			_, _ = w.Write(compact.Bytes())
			return
		}
		_, _ = io.WriteString(w, r.Raw)
	case "fixture-chunks":
		for _, l := range strings.Split(r.Raw, "\n") {
			if strings.TrimSpace(l) == "" {
				continue
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", l)
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	case "chunks":
		for _, ch := range r.chunkStrings() {
			_, _ = io.WriteString(w, ch)
		}
	case "error":
		status := r.Status
		if status == 0 {
			status = http.StatusInternalServerError
		}
		w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, r.Text)
	case "empty":
		status := r.Status
		if status == 0 {
			status = http.StatusOK
		}
		w.WriteHeader(status)
	}
}

// routeError reports whether a route's response could not be extracted.
func routeError(routes []Route) bool {
	for _, r := range routes {
		if r.Response == nil || r.Response.Error != "" {
			return true
		}
	}
	return false
}

// runMaxRequests caps the requests one Run case may make (see Run).
const runMaxRequests = 20

// occurrenceName counts one more occurrence of the test name in seen and
// returns the name t.Run gives that occurrence: the plain name for the first,
// "name#01", "name#02" for the later ones. A skip entry is looked up under it.
func occurrenceName(seen map[string]int, name string) string {
	n := seen[name]
	seen[name]++
	if n == 0 {
		return name
	}
	return fmt.Sprintf("%s#%02d", name, n)
}

// Run executes every simple case against the model built by mk and compares
// with the TS snapshot. Cases listed in skip (by test name, "name#01" for the second case of that name) are logged only.
func Run(t *testing.T, cases []Case, mk func(baseURL, modelID string) provider.LanguageModel, skip map[string]string) {
	t.Helper()
	seen := map[string]int{}
	for _, c := range cases {
		c := c
		if c.Response == nil || c.Response.Error != "" || c.Call == nil || c.Suspect {
			continue
		}
		if routeError(c.Routes) {
			continue
		}
		// repeated test names get the "#01", "#02" suffix t.Run gives them; a
		// skip entry names exactly one occurrence: the plain name the first,
		// "name#01" the second
		suffixed := occurrenceName(seen, c.Test)
		// The TS test server sends content-length on a JSON response; Go
		// reports it only for a case whose expectations (snapshots or plain
		// assertions) show it (a Go stream may carry one where TS has none).
		expsJSON, _ := json.Marshal(c.Exps)
		assertsJSON, _ := json.Marshal(c.Asserts)
		keepContentLength := bytes.Contains(expsJSON, []byte(`"content-length"`)) || bytes.Contains(assertsJSON, []byte(`"content-length"`))
		t.Run(c.Test, func(t *testing.T) {
			if why, ok := skip[suffixed]; ok {
				t.Skip(why)
			}
			// the handler runs on the server's goroutines: a model may send
			// requests concurrently, so reqs is guarded
			var reqsMu sync.Mutex
			var reqs []request
			hits := make([]int, len(c.Routes))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				rq := newRequest(b, r.Header, "http://"+r.Host+r.URL.RequestURI(), r.Method)
				route := -1
				if len(c.Routes) > 0 {
					route = matchRoute(c.Routes, r.URL.Path)
				}
				reqsMu.Lock()
				call := len(reqs)
				reqs = append(reqs, rq)
				routeCall := 0
				if route >= 0 {
					routeCall = hits[route]
					hits[route]++
				}
				reqsMu.Unlock()
				if call >= runMaxRequests {
					// A case without a response queue serves one response to
					// every request; a model that keeps requesting (a continued
					// stream) would replay it forever. Fail instead of hanging.
					t.Errorf("more than %d requests: the case serves one recorded response to every request", runMaxRequests)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				switch {
				case len(c.Routes) == 0:
					c.serve(w, call)
				case route < 0:
					notFound(w)
				default:
					c.Routes[route].Response.serveNth(w, routeCall)
				}
			}))
			defer srv.Close()
			CaseProviderSettings = c.ProviderSettings
			m := mk(srv.URL, c.ModelID)
			CaseProviderSettings = nil
			opts, why := BuildOptions(c.Call)
			if opts == nil {
				t.Skipf("unsupported call options: %s", why)
			}
			ctx := context.Background()
			var content interface{}
			var stream []interface{}
			var res *types.GenerateResult
			resultMap := map[string]interface{}{}
			if c.CallKind == "stream" {
				s, err := m.DoStream(ctx, opts)
				if err != nil {
					t.Fatalf("DoStream: %v", err)
				}
				chunks := drain(s)
				raw := StreamToTS(chunks)
				stream = CanonStream(raw)
				resultMap["stream"] = raw
				if rb, ok := s.(provider.StreamRequestBody); ok {
					req := map[string]interface{}{"body": rb.RequestBody()}
					// TS doStream request.url (934100cad4), when the stream
					// reports it (provider.StreamRequestURL).
					if ru, ok := s.(provider.StreamRequestURL); ok && ru.RequestURL() != "" {
						req["url"] = ru.RequestURL()
					}
					resultMap["request"] = req
				}
				// TS doStream response.headers: the stream reports them
				// beside its parts (provider.StreamResponseHeaders), or a v0.5
				// style response-metadata part carries them.
				if rh, ok := s.(provider.StreamResponseHeaders); ok && len(rh.ResponseHeaders()) > 0 {
					resultMap["response"] = map[string]interface{}{"headers": lowerHeaders(rh.ResponseHeaders(), keepContentLength)}
				}
				for _, ch := range chunks {
					if resultMap["response"] != nil {
						break
					}
					if ch.Type == provider.ChunkTypeResponseMetadata && ch.ResponseMetadata != nil && len(ch.ResponseMetadata.Headers) > 0 {
						resultMap["response"] = map[string]interface{}{"headers": lowerHeaders(ch.ResponseMetadata.Headers, keepContentLength)}
						break
					}
				}
			} else {
				var err error
				res, err = m.DoGenerate(ctx, opts)
				if err != nil {
					t.Fatalf("DoGenerate: %v", err)
				}
				content = GenerateContentToTS(res)
				resultMap["content"] = content
				resultMap["usage"] = UsageToTS(res.Usage)
				resultMap["finishReason"] = map[string]interface{}{"raw": nilIfEmpty(res.RawFinishReason), "unified": string(res.FinishReason)}
				// Go also mirrors details into message (and message into
				// details) for old callers
				resultMap["warnings"] = WarningsToTS(res.Warnings)
				resultMap["providerMetadata"] = res.ProviderMetadata
				resultMap["request"] = generateRequestToTS(res)
				if res.StructuredOutputText != nil { // TS result.structuredOutputText
					resultMap["structuredOutputText"] = *res.StructuredOutputText
				}
				resp := map[string]interface{}{"headers": lowerHeaders(res.ResponseHeaders, keepContentLength)}
				if m := res.ResponseMetadata; m != nil {
					if m.ID != "" {
						resp["id"] = m.ID
					}
					if m.ModelID != "" {
						resp["modelId"] = m.ModelID
					}
					if !m.Timestamp.IsZero() {
						resp["timestamp"] = tsfixtureDateJSON(m.Timestamp)
					}
					if m.Body != nil {
						resp["body"] = m.Body // TS result.response.body
					}
				}
				resultMap["response"] = resp
			}
			reqsMu.Lock()
			calls := append([]request(nil), reqs...)
			hitsByPath := map[string]interface{}{}
			for i, r := range c.Routes {
				hitsByPath[r.Path] = float64(hits[i])
			}
			reqsMu.Unlock()
			var reqBody interface{}
			if len(calls) > 0 {
				reqBody = calls[0].body
			}
			roots := map[string]interface{}{
				"result": resultMap,
				"server": map[string]interface{}{"calls": calls, "hits": hitsByPath},
			}
			pathSnapshotsOff := 0
			for _, e := range c.Exps {
				var got interface{}
				switch {
				case e.Expr == "result.content" && res != nil:
					got = content
				case (e.Expr == "await convertReadableStreamToArray(stream)" || e.Expr == "await convertReadableStreamToArray(result.stream)") && stream != nil:
					got = stream
				case c.Aliases[e.Expr] == "result.stream" && stream != nil:
					got = stream // `const parts = await convertReadableStreamToArray(stream)`
				case strings.HasSuffix(e.Expr, ".at(-1)") && stream != nil:
					got = stream[len(stream)-1]
					if want, ok := e.Snap.(map[string]interface{}); ok {
						e.Snap = CanonStream([]interface{}{want})[0]
					}
				case e.Expr == "await server.calls[0].requestBodyJson":
					got = reqBody
				case e.Expr == "request" && res != nil:
					got = generateRequestToTS(res)
				case (e.Expr == "result.usage" || e.Expr == "usage") && res != nil:
					got = UsageToTS(res.Usage)
				case (e.Expr == "result.finishReason" || e.Expr == "response.finishReason") && res != nil:
					got = map[string]interface{}{"raw": nilIfEmpty(res.RawFinishReason), "unified": string(res.FinishReason)}
				default:
					if e.Expr == "result" || e.Expr == "response" {
						continue // whole-result snapshots include wire details Go does not expose
					}
					if !evalPathSnapshots {
						pathSnapshotsOff++
						continue
					}
					v, ok := evalPath(roots, c.Aliases, e.Expr)
					if !ok {
						continue
					}
					got = jsonValue(v)
				}
				snap := e.Snap
				// TS passes a mock file data string that is not valid base64
				// through; Go decodes what it can (as the wire replay).
				got = jsonValue(got)
				wireAlignInvalidBase64(snap, got)
				got = alignRequestURL(snap, got, srv.URL)
				if e.Expr == "request" {
					alignRequestBodyText(snap, got)
				}
				if m, ok := snap.(map[string]interface{}); ok && m["__err"] != nil {
					t.Logf("%s: TS snapshot not extractable (%v)", e.Expr, m["__err"])
					continue
				}
				if l, ok := snap.([]interface{}); ok && stream != nil && !strings.HasSuffix(e.Expr, ".at(-1)") {
					snap = CanonStream(l)
					// A path over the stream (`events.filter(...)`) is read
					// from the raw Go stream: canonicalize it the same way.
					if gl, ok := got.([]interface{}); ok {
						got = CanonStream(gl)
					}
				}
				if d := Diff("", Normalize(snap), Normalize(got)); d != "" {
					t.Errorf("%s: mismatch vs TS snapshot (- TS, + Go):\n%s", e.Expr, d)
				}
			}
			if pathSnapshotsOff > 0 {
				// a suite that does not opt in checks nothing for these
				t.Logf("%d of %d snapshots not evaluated (path snapshots off)", pathSnapshotsOff, len(c.Exps))
			}
			runAsserts(t, c, roots)
		})
	}
}

func drain(s provider.TextStream) []*provider.StreamChunk {
	defer s.Close() //nolint:errcheck
	var out []*provider.StreamChunk
	for {
		c, err := s.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			out = append(out, &provider.StreamChunk{Type: provider.ChunkTypeError, Text: err.Error()})
			return out
		}
		out = append(out, c)
	}
}

func raw(m json.RawMessage) interface{} {
	if len(m) == 0 {
		return nil
	}
	var v interface{}
	if json.Unmarshal(m, &v) != nil {
		return nil
	}
	return v
}

func setPM(o map[string]interface{}, m json.RawMessage) {
	if v := raw(m); v != nil {
		o["providerMetadata"] = v
	}
}

func i64(p *int64) interface{} {
	if p == nil {
		return nil
	}
	return *p
}

// UsageToTS renders usage in the TS LanguageModelV4Usage shape.
func UsageToTS(u types.Usage) map[string]interface{} {
	in := map[string]interface{}{"total": i64(u.InputTokens)}
	if d := u.InputDetails; d != nil {
		in["noCache"], in["cacheRead"], in["cacheWrite"] = i64(d.NoCacheTokens), i64(d.CacheReadTokens), i64(d.CacheWriteTokens)
	}
	out := map[string]interface{}{"total": i64(u.OutputTokens)}
	if d := u.OutputDetails; d != nil {
		out["text"], out["reasoning"] = i64(d.TextTokens), i64(d.ReasoningTokens)
	}
	r := map[string]interface{}{"inputTokens": in, "outputTokens": out}
	if u.Raw != nil {
		r["raw"] = u.Raw
	}
	return r
}

// GenerateContentToTS renders GenerateResult content in TS content order.
func GenerateContentToTS(res *types.GenerateResult) interface{} {
	var parts []interface{}
	hasText := false
	for _, p := range res.Content {
		if _, ok := p.(types.TextContent); ok {
			hasText = true
		}
	}
	content := res.Content
	if !hasText && res.Text != "" {
		// As pkg/ai generateResultContentParts: the text goes after the
		// leading reasoning parts.
		content = types.InsertLeadText(append([]types.ContentPart(nil), content...), res.Text)
	}
	have := map[string]bool{}
	callPart := func(tc types.ToolCall) map[string]interface{} {
		in := tc.RawArguments
		if in == "" && tc.Arguments != nil {
			bb, _ := json.Marshal(tc.Arguments)
			in = string(bb)
		}
		part := map[string]interface{}{"type": "tool-call", "toolCallId": tc.ID, "toolName": tc.ToolName, "input": in}
		if tc.ProviderExecuted {
			part["providerExecuted"] = true
		}
		if len(tc.ProviderMetadata) > 0 {
			part["providerMetadata"] = tc.ProviderMetadata
		}
		return part
	}
	for _, p := range content {
		if tc, ok := p.(types.ToolCallContent); ok {
			have[tc.ToolCallID] = true
		}
	}
	for _, p := range content {
		b, _ := json.Marshal(p)
		var v interface{}
		_ = json.Unmarshal(b, &v)
		switch x := p.(type) {
		case types.ToolCallContent:
			// TS tool-call input is the raw JSON string.
			in := x.Input
			if in == "" && x.Arguments != nil {
				bb, _ := json.Marshal(x.Arguments)
				in = string(bb)
			}
			if m, ok := v.(map[string]interface{}); ok {
				m["input"] = in
				// Go-only field; TS carries the signature in providerMetadata.
				delete(m, "thoughtSignature")
			}
		case types.ReasoningFileContent:
			// TS wraps the bytes as SharedV4FileData; Go renders the
			// struct (base64 data and an empty fileData).
			if m, ok := v.(map[string]interface{}); ok {
				m["type"] = "reasoning-file"
				delete(m, "fileData")
				gf := types.GeneratedFileContent{MediaType: x.MediaType, FileData: x.FileData, Data: x.Data}
				if d := generatedFileDataToTS(&gf); d != nil {
					m["data"] = d
				}
			}
		case types.ReasoningContent:
			// TS carries the signature and redacted data in providerMetadata
			// only; Go also keeps its pre-v0.6 fields.
			if m, ok := v.(map[string]interface{}); ok {
				delete(m, "signature")
				delete(m, "redacted_data")
				delete(m, "encrypted_content")
			}
		case types.ToolResultContent:
			// TS marks a failed result isError; Go carries the error text.
			if m, ok := v.(map[string]interface{}); ok {
				if x.Error != "" {
					delete(m, "error")
					if x.IsError == nil {
						m["isError"] = true
					}
				}
				// TS tool results are always provider executed and say so
				// nowhere.
				delete(m, "providerExecuted")
			}
			// A provider-executed call that only exists in ToolCalls is
			// reported right before its result.
			if !have[x.ToolCallID] {
				for _, tc := range res.ToolCalls {
					if tc.ID == x.ToolCallID {
						parts = append(parts, callPart(tc))
						have[tc.ID] = true
					}
				}
			}
		}
		parts = append(parts, v)
	}
	for _, tc := range res.ToolCalls {
		if !have[tc.ID] {
			parts = append(parts, callPart(tc))
		}
	}
	if parts == nil {
		return []interface{}{} // TS content is always an array
	}
	return parts
}

// generatedFileDataToTS renders a streamed file's data in the TS
// SharedV4FileData shape ({type:'data', data:<base64>} or {type:'url', url}).
func generatedFileDataToTS(f *types.GeneratedFileContent) interface{} {
	switch {
	case f.FileData.Type == types.FileDataTypeURL:
		return map[string]interface{}{"type": "url", "url": f.FileData.URL}
	case f.FileData.Type == types.FileDataTypeData && f.FileData.DataString != "":
		return map[string]interface{}{"type": "data", "data": f.FileData.DataString}
	case f.FileData.Type == types.FileDataTypeData && len(f.FileData.Data) > 0:
		return map[string]interface{}{"type": "data", "data": base64.StdEncoding.EncodeToString(f.FileData.Data)}
	case len(f.Data) > 0:
		return map[string]interface{}{"type": "data", "data": base64.StdEncoding.EncodeToString(f.Data)}
	case f.URL != "":
		return map[string]interface{}{"type": "url", "url": f.URL}
	}
	return nil
}

// canonFileData compares the inline data of a file / reasoning-file part as
// bytes: Go file outputs are bytes (re-encoded as canonical base64) where TS
// passes the provider's string through, so a non-canonical fixture string
// ("image1") and its canonical form ("imagew==") are the same data.
func canonFileData(o map[string]interface{}) {
	if o["type"] != "file" && o["type"] != "reasoning-file" {
		return
	}
	d, ok := o["data"].(map[string]interface{})
	if !ok || d["type"] != "data" {
		return
	}
	str, ok := d["data"].(string)
	if !ok {
		return
	}
	if b, err := fileutil.ConvertBase64ToBytes(str); err == nil {
		d["data"] = base64.StdEncoding.EncodeToString(b)
	}
}

// StreamToTS renders chunks as TS stream parts.
func StreamToTS(chunks []*provider.StreamChunk) []interface{} {
	var out []interface{}
	for _, c := range chunks {
		o := map[string]interface{}{"type": string(c.Type)}
		id := c.ID
		if id == "" && c.ToolCall != nil {
			id = c.ToolCall.ID
		}
		switch c.Type {
		case provider.ChunkTypeStreamStart:
			o["warnings"] = WarningsToTS(c.Warnings)
		case provider.ChunkTypeResponseMetadata:
			if m := c.ResponseMetadata; m != nil {
				if m.ID != "" {
					o["id"] = m.ID
				}
				if m.ModelID != "" && !DropResponseModelID {
					o["modelId"] = m.ModelID
				}
				if !m.Timestamp.IsZero() && !DropResponseTimestamp {
					o["timestamp"] = tsfixtureDateJSON(m.Timestamp)
				}
			}
		case provider.ChunkTypeText:
			o["type"], o["id"], o["delta"] = "text-delta", id, c.Text
			setPM(o, c.ProviderMetadata)
		case provider.ChunkTypeReasoning:
			o["type"], o["id"], o["delta"] = "reasoning-delta", id, c.Reasoning
			if c.Reasoning == "" {
				o["delta"] = c.Text
			}
			setPM(o, c.ProviderMetadata)
		case provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd, provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoningEnd:
			o["id"] = id
			setPM(o, c.ProviderMetadata)
		case provider.ChunkTypeToolInputStart:
			o["id"] = id
			setPM(o, c.ProviderMetadata)
			if c.ToolCall != nil {
				o["toolName"] = c.ToolCall.ToolName
				if c.ToolCall.ProviderExecuted {
					o["providerExecuted"] = true
				}
				if c.ToolCall.Dynamic {
					o["dynamic"] = true
				}
				if c.ToolCall.InputEncoding != "" {
					o["inputEncoding"] = c.ToolCall.InputEncoding
				}
			}
		case provider.ChunkTypeToolInputDelta:
			o["id"], o["delta"] = id, c.Text
			setPM(o, c.ProviderMetadata)
		case provider.ChunkTypeToolInputEnd:
			o["id"] = id
			setPM(o, c.ProviderMetadata)
		case provider.ChunkTypeToolCall:
			if tc := c.ToolCall; tc != nil {
				o["toolCallId"], o["toolName"] = tc.ID, tc.ToolName
				switch {
				case tc.RawArguments != "":
					o["input"] = tc.RawArguments
				case tc.Arguments != nil:
					b, _ := json.Marshal(tc.Arguments)
					o["input"] = string(b)
				default:
					o["input"] = ""
				}
				if tc.ProviderExecuted {
					o["providerExecuted"] = true
				}
				if tc.Dynamic {
					o["dynamic"] = true
				}
				if len(tc.ProviderMetadata) > 0 {
					o["providerMetadata"] = tc.ProviderMetadata
				} else {
					setPM(o, c.ProviderMetadata)
				}
			}
		case provider.ChunkTypeToolResult:
			if tr := c.ToolResult; tr != nil {
				o["toolCallId"], o["toolName"], o["result"] = tr.ToolCallID, tr.ToolName, tr.Result
				if tr.IsError != nil {
					o["isError"] = *tr.IsError
				} else if tr.Error != nil {
					o["isError"] = true // TS marks a failed result isError; Go carries the error
				}
				if tr.Dynamic {
					o["dynamic"] = true
				}
				if tr.Preliminary {
					o["preliminary"] = true
				}
				if len(tr.ProviderMetadata) > 0 {
					o["providerMetadata"] = tr.ProviderMetadata
				}
			}
		case provider.ChunkTypeToolApprovalRequest:
			if r := c.ToolApprovalRequest; r != nil {
				o["approvalId"], o["toolCallId"] = r.ApprovalID, r.ToolCallID
			}
		case provider.ChunkTypeSource:
			if s := c.SourceContent; s != nil {
				b, _ := json.Marshal(s)
				var v map[string]interface{}
				_ = json.Unmarshal(b, &v)
				v["type"] = "source"
				o = v
			}
		case provider.ChunkTypeFile:
			if f := c.GeneratedFileContent; f != nil {
				o["mediaType"] = f.MediaType
				if d := generatedFileDataToTS(f); d != nil {
					o["data"] = d
				}
				if len(f.ProviderMetadata) > 0 {
					setPM(o, f.ProviderMetadata)
				} else {
					setPM(o, c.ProviderMetadata)
				}
			}
		case provider.ChunkTypeReasoningFile:
			if f := c.ReasoningFileContent; f != nil {
				o["mediaType"] = f.MediaType
				if d := generatedFileDataToTS(&types.GeneratedFileContent{FileData: f.FileData, Data: f.Data}); d != nil {
					o["data"] = d
				}
				if len(f.ProviderMetadata) > 0 {
					setPM(o, f.ProviderMetadata)
				} else {
					setPM(o, c.ProviderMetadata)
				}
			}
		case provider.ChunkTypeFinish:
			o["finishReason"] = map[string]interface{}{"raw": nilIfEmpty(c.RawFinishReason), "unified": string(c.FinishReason)}
			if c.Usage != nil {
				o["usage"] = UsageToTS(*c.Usage)
			}
			setPM(o, c.ProviderMetadata)
		case provider.ChunkTypeCustom:
			if cc := c.CustomContent; cc != nil {
				o["kind"] = cc.Kind
				setPM(o, cc.ProviderMetadata)
			}
		case provider.ChunkTypeError:
			o["error"] = c.Text
			// A provider error object (TS `error: chunk.error`) is the
			// error part's value; the message alone otherwise.
			var spe *providererrors.StreamProviderError
			if errors.As(c.Err, &spe) {
				if data, ok := jsonValue(spe.Data).(map[string]interface{}); ok {
					o["error"] = data
				}
			}
		case provider.ChunkTypeRaw:
			o["rawValue"] = c.Raw
		}
		out = append(out, o)
	}
	return out
}

// generatedID matches the ids a test's mock or the TS default generateId
// (16 alphanumerics) produces and the Go generated call ids.
var generatedID = regexp.MustCompile(`^(id-\d+|test-id(-\d+)?|call_[0-9a-f]{16}|[A-Za-z0-9]{16})$`)

// generatedSourceID matches the source ids Go providers generate (random
// alphanumerics or a UUID) where TS uses its mock generateId; a wire id
// (perplexity "7") is compared.
var generatedSourceID = regexp.MustCompile(`^([A-Za-z0-9_-]{16,}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// MetadataKeyAlias renames provider-metadata keys of the TS snapshot (e.g. the
// tests' "test-provider") to the key the Go provider under test reports.
var MetadataKeyAlias map[string]string

// ToolNameAlias renames tool names reported by the Go provider (for example
// the "anthropic.code_execution_20250825" id Go uses as a provider tool's
// name) to the name the TS test registered them under.
var ToolNameAlias map[string]string

// PromptToolNameAlias maps the tool names a TS prompt uses to the names the Go
// provider knows the tools by (the reverse of ToolNameAlias).
var PromptToolNameAlias map[string]string

// DropResponseTimestamp omits the response-metadata timestamp from stream
// parts, for providers where TS reports none.
var DropResponseTimestamp bool

// DropResponseModelID omits the response-metadata model id from stream parts,
// for providers where TS reports none there.
var DropResponseModelID bool

// Normalize drops TS "undefined" markers and nil/empty noise so the two sides
// compare structurally.
func Normalize(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		if _, ok := x["__undef"]; ok && len(x) == 1 {
			return nil
		}
		if x["type"] == "tool-call" && x["input"] == "" {
			x["input"] = "{}" // empty tool input and {} are the same call
		}
		o := map[string]interface{}{}
		for k, e := range x {
			// Go-only replay fields; TS has providerMetadata for the same data.
			if k == "providerOptions" {
				continue
			}
			if k == "id" && x["type"] == "source" {
				if id, _ := e.(string); generatedID.MatchString(id) || generatedSourceID.MatchString(id) {
					continue // generated ids differ
				}
			}
			if k == "toolCallId" || (k == "id" && strings.HasPrefix(fmt.Sprint(x["type"]), "tool-input")) {
				if id, _ := e.(string); generatedID.MatchString(id) {
					continue // generated ids differ
				}
			}
			if k == "isError" && e == false {
				continue // an explicit false is the same as unset
			}
			if k == "toolName" {
				if name, _ := e.(string); ToolNameAlias[name] != "" {
					e = ToolNameAlias[name]
				}
			}
			n := Normalize(e)
			if n == nil {
				continue
			}
			if k == "providerMetadata" {
				if pm, ok := n.(map[string]interface{}); ok && len(MetadataKeyAlias) > 0 {
					for from, to := range MetadataKeyAlias {
						if v, ok := pm[from]; ok {
							delete(pm, from)
							pm[to] = v
						}
					}
				}
			}
			o[k] = n
		}
		canonFileData(o)
		if len(o) == 0 {
			return nil
		}
		return o
	case []interface{}:
		o := make([]interface{}, len(x))
		for i, e := range x {
			o[i] = Normalize(e)
		}
		return o
	case float64:
		return x
	case int64:
		return float64(x)
	case int:
		return float64(x)
	}
	// round-trip other types through JSON
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map, reflect.Slice, reflect.Struct, reflect.Pointer:
		b, _ := json.Marshal(v)
		var r interface{}
		_ = json.Unmarshal(b, &r)
		return Normalize(r)
	}
	return v
}

// Diff returns a readable diff (empty when equal).
func Diff(path string, want, got interface{}) string {
	if reflect.DeepEqual(want, got) {
		return ""
	}
	wm, wok := want.(map[string]interface{})
	gm, gok := got.(map[string]interface{})
	if wok && gok {
		keys := map[string]bool{}
		for k := range wm {
			keys[k] = true
		}
		for k := range gm {
			keys[k] = true
		}
		var ks []string
		for k := range keys {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		var sb strings.Builder
		for _, k := range ks {
			sb.WriteString(Diff(path+"."+k, wm[k], gm[k]))
		}
		return sb.String()
	}
	wa, wok := want.([]interface{})
	ga, gok := got.([]interface{})
	if wok && gok {
		var sb strings.Builder
		n := len(wa)
		if len(ga) > n {
			n = len(ga)
		}
		if len(wa) != len(ga) {
			fmt.Fprintf(&sb, "  %s: length TS=%d Go=%d\n", path, len(wa), len(ga))
		}
		for i := 0; i < n; i++ {
			var w, g interface{}
			if i < len(wa) {
				w = wa[i]
			}
			if i < len(ga) {
				g = ga[i]
			}
			sb.WriteString(Diff(fmt.Sprintf("%s[%d]", path, i), w, g))
		}
		return sb.String()
	}
	ws, _ := json.Marshal(want)
	gs, _ := json.Marshal(got)
	return fmt.Sprintf("  %s:\n    - %s\n    + %s\n", path, trunc(string(ws)), trunc(string(gs)))
}

func trunc(s string) string {
	if os.Getenv("TSFIXTURE_FULL") == "" && len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

// CanonStream removes representation differences that are by design: Go
// providers may omit text-start/text-end and empty text deltas, adjacent text
// deltas are merged and block ids on text are ignored, and error payloads
// are reduced to their type.
func CanonStream(parts []interface{}) []interface{} {
	var out []interface{}
	for _, p := range parts {
		orig, ok := p.(map[string]interface{})
		if !ok {
			out = append(out, p)
			continue
		}
		// Work on a copy: the caller's parts (the raw Go stream that plain
		// assertions read) keep their ids.
		m := make(map[string]interface{}, len(orig))
		for k, v := range orig {
			m[k] = v
		}
		switch m["type"] {
		case "reasoning-start", "reasoning-end":
			// generated block ids differ (mockId vs "reasoning-0", or a Go
			// generated id such as Mistral's call_<hex>)
			if id, _ := m["id"].(string); strings.HasPrefix(id, "id-") || strings.HasPrefix(id, "reasoning-") || strings.HasPrefix(id, "test-") || (id != "" && strings.Trim(id, "0123456789") == "") || generatedWireID.MatchString(id) {
				delete(m, "id")
			}
		case "text-start", "text-end":
			continue
		case "stream-start":
			// Go emits it only when there are warnings.
			if w, _ := m["warnings"].([]interface{}); len(w) == 0 {
				continue
			}
		case "response-metadata":
			// Go providers add a headers-only metadata chunk (no wire id).
			if id, ok := m["id"]; !ok || Normalize(id) == nil {
				continue
			}
		case "text-delta":
			d, _ := m["delta"].(string)
			if d == "" {
				continue
			}
			if n := len(out); n > 0 {
				if prev, ok := out[n-1].(map[string]interface{}); ok && prev["type"] == "text-delta" {
					prev["delta"] = prev["delta"].(string) + d
					continue
				}
			}
			out = append(out, map[string]interface{}{"type": "text-delta", "delta": d})
			continue
		case "reasoning-delta":
			d, _ := m["delta"].(string)
			if n := len(out); n > 0 {
				if prev, ok := out[n-1].(map[string]interface{}); ok && prev["type"] == "reasoning-delta" {
					prev["delta"] = prev["delta"].(string) + d
					continue
				}
			}
			out = append(out, map[string]interface{}{"type": "reasoning-delta", "delta": d})
			continue
		case "tool-input-delta":
			if d, _ := m["delta"].(string); d == "" {
				continue
			}
		case "error":
			out = append(out, map[string]interface{}{"type": "error"})
			continue
		}
		out = append(out, m)
	}
	return out
}

func nilIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// ProviderToolHook converts a TS provider tool (type "provider") to the Go
// tool for the provider under test. It returns false when the args are not
// representable, which skips the case. When nil, only argument-less provider
// tools are supported.
var ProviderToolHook func(id, name string, args map[string]interface{}) (types.Tool, bool)

// BuildOptions converts the JSON form of a TS call-options literal to Go
// options. It returns nil and a reason when it uses an unsupported key.
func BuildOptions(call map[string]interface{}) (*provider.GenerateOptions, string) {
	o := &provider.GenerateOptions{AllowSystemMessages: true}
	f := func(v interface{}) *float64 {
		if x, ok := v.(float64); ok {
			return &x
		}
		return nil
	}
	// tools first: their hook may register names the prompt refers to
	keys := make([]string, 0, len(call))
	for k := range call {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if (keys[i] == "tools") != (keys[j] == "tools") {
			return keys[i] == "tools"
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		v := call[k]
		switch k {
		case "prompt":
			msgs, why := buildPrompt(v)
			if why != "" {
				return nil, why
			}
			o.Prompt = types.Prompt{Messages: msgs}
		case "maxOutputTokens":
			if x, ok := v.(float64); ok {
				n := int(x)
				o.MaxTokens = &n
			}
		case "temperature":
			o.Temperature = f(v)
		case "topP":
			o.TopP = f(v)
		case "topK":
			if x, ok := v.(float64); ok {
				n := int(x)
				o.TopK = &n
			}
		case "presencePenalty":
			o.PresencePenalty = f(v)
		case "frequencyPenalty":
			o.FrequencyPenalty = f(v)
		case "seed":
			if x, ok := v.(float64); ok {
				n := int(x)
				o.Seed = &n
			}
		case "stopSequences":
			o.StopSequences = []string{} // an empty list is not the same as none
			for _, s := range v.([]interface{}) {
				o.StopSequences = append(o.StopSequences, s.(string))
			}
		case "includeRawChunks":
			o.IncludeRawChunks, _ = v.(bool)
		case "headers":
			o.Headers = map[string]string{}
			for hk, hv := range v.(map[string]interface{}) {
				if isUndefMarker(hv) {
					continue // TS combineHeaders drops undefined values
				}
				o.Headers[hk], _ = hv.(string)
			}
		case "providerOptions":
			po, _ := v.(map[string]interface{})
			o.ProviderOptions = withoutUndefined(po)
		case "reasoning":
			r := types.ReasoningLevel(v.(string))
			o.Reasoning = &r
		case "responseFormat":
			m := v.(map[string]interface{})
			rf := &provider.ResponseFormat{}
			rf.Type, _ = m["type"].(string)
			rf.Schema = m["schema"]
			rf.Name, _ = m["name"].(string)
			rf.Description, _ = m["description"].(string)
			o.ResponseFormat = rf
		case "toolChoice":
			o.ToolChoice = BuildToolChoice(v)
		case "tools":
			tools, why := BuildTools(v)
			if why != "" {
				return nil, why
			}
			o.Tools = append(o.Tools, tools...)
		default:
			return nil, "option " + k
		}
	}
	return o, ""
}

// withoutUndefined drops the keys a TS literal set to undefined (the
// extractor's {__undef: true} marker) from provider options, at any depth:
// TS option schemas read an undefined property as absent. A nil map stays
// nil.
func withoutUndefined(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return nil
	}
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		if isUndefMarker(v) {
			continue
		}
		out[k] = withoutUndefinedValue(v)
	}
	return out
}

func withoutUndefinedValue(v interface{}) interface{} {
	switch x := v.(type) {
	case map[string]interface{}:
		return withoutUndefined(x)
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			if isUndefMarker(e) {
				continue // an undefined array element serializes as null
			}
			out[i] = withoutUndefinedValue(e)
		}
		return out
	}
	return v
}

func isUndefMarker(v interface{}) bool {
	m, ok := v.(map[string]interface{})
	return ok && len(m) == 1 && m["__undef"] != nil
}

func buildPrompt(v interface{}) ([]types.Message, string) {
	var out []types.Message
	list, ok := v.([]interface{})
	if !ok {
		return nil, "the prompt is not an array (built by a helper the extractor cannot evaluate)"
	}
	for _, mv := range list {
		m := mv.(map[string]interface{})
		role, _ := m["role"].(string)
		msg := types.Message{Role: types.MessageRole(role)}
		if po, ok := m["providerOptions"].(map[string]interface{}); ok {
			msg.ProviderOptions = withoutUndefined(po)
		}
		if s, ok := m["content"].(string); ok {
			msg.Content = []types.ContentPart{types.TextContent{Text: s}}
			out = append(out, msg)
			continue
		}
		for _, pv := range m["content"].([]interface{}) {
			p := pv.(map[string]interface{})
			po, _ := p["providerOptions"].(map[string]interface{})
			po = withoutUndefined(po)
			// Parts replayed from a model result carry providerMetadata (TS
			// tests cast it onto tool-call and tool-result parts, and the
			// converters read providerMetadata[name].itemId from both).
			var pm json.RawMessage
			if m, ok := p["providerMetadata"].(map[string]interface{}); ok {
				pm, _ = json.Marshal(m)
			}
			switch p["type"] {
			case "text":
				msg.Content = append(msg.Content, types.TextContent{Text: p["text"].(string), ProviderOptions: po, ProviderMetadata: pm})
			case "reasoning":
				msg.Content = append(msg.Content, types.ReasoningContent{Text: p["text"].(string), ProviderOptions: po, ProviderMetadata: pm})
			case "tool-call":
				in := p["input"]
				tc := types.ToolCallContent{ToolCallID: p["toolCallId"].(string), ToolName: promptToolName(p["toolName"].(string)), ProviderOptions: po, ProviderMetadata: pm}
				if str, ok := in.(string); ok {
					tc.Input = str
					// A string TS input is the JSON text alone: Arguments
					// mirrors it only when TS secureJsonParse would accept it
					// (a forbidden prototype key leaves the parsing, and its
					// fallback, to the converter, as for a Go caller that
					// sets Input only).
					if _, safe := prompt.SecureJSONParse(str); safe {
						_ = json.Unmarshal([]byte(str), &tc.Arguments)
					}
				} else if mm, ok := in.(map[string]interface{}); ok && !isUndef(in) { // `input: undefined` is a missing input
					tc.Arguments = mm
					if text, ok := orderedToolInputText(mm); ok {
						// TS JSON.stringify(part.input) keeps the key order
						// the test wrote.
						tc.Input = text
					} else {
						b, _ := json.Marshal(mm)
						tc.Input = string(b)
					}
				}
				if pe, ok := p["providerExecuted"].(bool); ok {
					tc.ProviderExecuted = pe
				}
				msg.Content = append(msg.Content, tc)
			case "tool-result":
				tr := types.ToolResultContent{ToolCallID: p["toolCallId"].(string), ToolName: promptToolName(p["toolName"].(string)), ProviderOptions: po, ProviderMetadata: pm}
				if out, ok := p["output"].(map[string]interface{}); ok {
					// Most outputs decode from their TS JSON form (keeps providerOptions).
					// Content outputs are built explicitly so recorded Uint8Array file
					// data (wire replay) becomes bytes.
					o := &types.ToolResultOutput{}
					b, _ := json.Marshal(out)
					if err := json.Unmarshal(b, o); err != nil || out["type"] == string(types.ToolResultOutputContent) {
						o = &types.ToolResultOutput{Type: types.ToolResultOutputType(out["type"].(string))}
						switch o.Type {
						case types.ToolResultOutputText, types.ToolResultOutputJSON, types.ToolResultOutputError, types.ToolResultOutputErrorText, types.ToolResultOutputErrorJSON:
							o.Value = out["value"]
						case types.ToolResultOutputExecutionDenied:
							if r, ok := out["reason"].(string); ok {
								o.Reason, o.ReasonSet = r, r == ""
							}
						case types.ToolResultOutputContent:
							blocks, _ := out["value"].([]interface{})
							for _, bv := range blocks {
								bm, _ := bv.(map[string]interface{})
								bpo, _ := bm["providerOptions"].(map[string]interface{})
								bpo = withoutUndefined(bpo)
								switch bm["type"] {
								case "text":
									txt, _ := bm["text"].(string)
									o.Content = append(o.Content, types.TextContentBlock{Text: txt, ProviderOptions: bpo})
								case "file":
									fd, ok := fileDataFromTS(bm["data"])
									if !ok {
										return nil, "tool-result file data"
									}
									mt, _ := bm["mediaType"].(string)
									fd.MediaType = mt
									fname, _ := bm["filename"].(string)
									o.Content = append(o.Content, types.FileContentBlock{FileData: fd, MediaType: mt, Filename: fname, ProviderOptions: bpo})
								case "custom":
									o.Content = append(o.Content, types.CustomContentBlock{ProviderOptions: bpo})
								default:
									return nil, fmt.Sprintf("tool-result content block %v", bm["type"])
								}
							}
						default:
							return nil, "tool-result output " + string(o.Type)
						}
						o.ProviderOptions, _ = out["providerOptions"].(map[string]interface{})
						o.ProviderOptions = withoutUndefined(o.ProviderOptions)
					}
					tr.Output = o
				}
				msg.Content = append(msg.Content, tr)
			case "file":
				fd, ok := fileDataFromTS(p["data"])
				if !ok {
					return nil, "file part data"
				}
				mt, _ := p["mediaType"].(string)
				fd.MediaType = mt
				fname, _ := p["filename"].(string)
				msg.Content = append(msg.Content, types.FileContent{FileData: fd, MediaType: mt, Filename: fname, ProviderOptions: po})
			case "reasoning-file":
				fd, ok := fileDataFromTS(p["data"])
				if !ok {
					return nil, "reasoning-file data"
				}
				mt, _ := p["mediaType"].(string)
				fd.MediaType = mt
				msg.Content = append(msg.Content, types.ReasoningFileContent{FileData: fd, MediaType: mt, ProviderOptions: po})
			case "custom":
				kind, _ := p["kind"].(string)
				msg.Content = append(msg.Content, types.CustomContent{Kind: kind, ProviderOptions: po})
			case "tool-approval-response":
				ar := types.ToolApprovalResponseContent{ApprovalID: p["approvalId"].(string)}
				ar.Approved, _ = p["approved"].(bool)
				if r, ok := p["reason"].(string); ok {
					ar.Reason, ar.ReasonSet = r, r == ""
				}
				msg.Content = append(msg.Content, ar)
			default:
				return nil, fmt.Sprintf("prompt part %v", p["type"])
			}
		}
		out = append(out, msg)
	}
	return out, ""
}

// readCaseFile reads an extracted cases file. Files ending in .gz (the
// committed form, see README.md) are gunzipped.
func readCaseFile(path string) ([]byte, error) {
	if !strings.HasSuffix(path, ".gz") {
		return os.ReadFile(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(zr)
	if cerr := zr.Close(); err == nil {
		err = cerr
	}
	return b, err
}

func lowerHeaders(h map[string]string, keepContentLength bool) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range h {
		lk := strings.ToLower(k)
		if lk == "date" || (lk == "content-length" && !keepContentLength) {
			continue // added by the Go test server / transport, not by the TS mock
		}
		out[lk] = v
	}
	return out
}

func promptToolName(name string) string {
	if n, ok := PromptToolNameAlias[name]; ok {
		return n
	}
	return name
}

// BuildPromptMessages converts the JSON form of a TS prompt to Go messages. It
// returns a reason when the prompt uses a part the harness cannot build.
func BuildPromptMessages(v interface{}) ([]types.Message, string) {
	return buildPrompt(v)
}

// BuildToolChoice converts the JSON form of a TS toolChoice.
func BuildToolChoice(v interface{}) types.ToolChoice {
	m, _ := v.(map[string]interface{})
	t, _ := m["type"].(string)
	tc := types.ToolChoice{Type: types.ToolChoiceType(t)}
	tc.ToolName, _ = m["toolName"].(string)
	return tc
}

// BuildTools converts the JSON form of a TS tools list to Go tools. It returns
// a reason when a provider tool cannot be built.
func BuildTools(v interface{}) ([]types.Tool, string) {
	var out []types.Tool
	list, _ := v.([]interface{})
	for _, tv := range list {
		m := tv.(map[string]interface{})
		tool := types.Tool{}
		tool.Name, _ = m["name"].(string)
		tool.Description, _ = m["description"].(string)
		if m["type"] == "provider" {
			tool.Type = "provider"
			tool.ProviderID, _ = m["id"].(string)
			a, _ := m["args"].(map[string]interface{})
			if ProviderToolHook != nil {
				ht, ok := ProviderToolHook(tool.ProviderID, tool.Name, a)
				if !ok {
					return nil, "provider tool args (typed config in Go)"
				}
				tool = ht
			} else if len(a) > 0 {
				return nil, "provider tool args (typed config in Go)"
			}
			tool.ProviderExecuted = true
		} else {
			tool.Parameters = m["inputSchema"]
			if sv, ok := m["strict"].(bool); ok {
				tool.Strict = &sv
			}
			if po, ok := m["providerOptions"].(map[string]interface{}); ok {
				tool.ProviderOptions = withoutUndefined(po)
			}
			if exs, ok := m["inputExamples"].([]interface{}); ok {
				for _, ev := range exs {
					em, _ := ev.(map[string]interface{})
					in, _ := em["input"].(map[string]interface{})
					tool.InputExamples = append(tool.InputExamples, types.ToolInputExample{Input: in})
				}
			}
		}
		out = append(out, tool)
	}
	return out, ""
}

// chunkStrings renders the canned stream chunks as wire text: a string is sent
// as is, a JSON event becomes a data: line.
func (r *Response) chunkStrings() []string {
	out := make([]string, 0, len(r.Chunks))
	for _, c := range r.Chunks {
		if s, ok := c.(string); ok {
			out = append(out, s)
			continue
		}
		b, _ := json.Marshal(c)
		out = append(out, "data: "+string(b)+"\n\n")
	}
	return out
}

// fileDataFromTS converts a TS SharedV4FileData ({type:'data'|'url'|'reference'|'text'})
// to the Go tagged file data. Binary data may be a recorded Uint8Array or a
// base64 string.
func fileDataFromTS(v interface{}) (types.FileData, bool) {
	m, ok := v.(map[string]interface{})
	if !ok {
		return types.FileData{}, false
	}
	switch m["type"] {
	case "data":
		if b, ok := WireBytes(m["data"]); ok {
			return types.FileData{Type: types.FileDataTypeData, Data: b}, true
		}
		if str, ok := m["data"].(string); ok {
			fd := types.FileData{Type: types.FileDataTypeData, DataString: str}
			// Go providers read the bytes; a base64 string is decoded into them.
			if b, err := base64.StdEncoding.DecodeString(str); err == nil {
				fd.Data = b
			}
			return fd, true
		}
	case "url":
		// TS keeps the unparsed string of a gs: URL as originalUrl; Go never
		// re-parses the string it was given.
		if o, ok := m["originalUrl"].(string); ok && o != "" {
			return types.FileData{Type: types.FileDataTypeURL, URL: o}, true
		}
		switch u := m["url"].(type) {
		case string:
			return types.FileData{Type: types.FileDataTypeURL, URL: u}, true
		case map[string]interface{}:
			if h, ok := u["$url"].(string); ok {
				return types.FileData{Type: types.FileDataTypeURL, URL: h}, true
			}
		}
	case "reference":
		ref := types.ProviderReference{}
		if rm, ok := m["reference"].(map[string]interface{}); ok {
			for k, e := range rm {
				ref[k], _ = e.(string)
			}
		}
		return types.FileData{Type: types.FileDataTypeReference, Reference: ref}, true
	case "text":
		str, _ := m["text"].(string)
		return types.FileData{Type: types.FileDataTypeText, Text: str}, true
	}
	return types.FileData{}, false
}

// generateRequestToTS is TS doGenerate `request`: {body} plus `url` when the
// provider reports it (GenerateResult.RequestURL, TS 934100cad4).
func generateRequestToTS(res *types.GenerateResult) map[string]interface{} {
	req := map[string]interface{}{"body": res.RawRequest}
	if res.RequestURL != "" {
		req["url"] = res.RequestURL
	}
	return req
}

// alignRequestBodyText is the one place the replay accepts a Go value for a TS
// string. A TS provider may report doGenerate `request.body` as the JSON text
// of the body (groq: JSON.stringify(args)) where Go reports the body object
// every provider reports. When the TS body is a string holding valid JSON and
// the Go body is not a string and marshals to the same JSON value, the TS body
// is replaced by Go's, so the comparison sees equal values. Any other TS body
// (not a string, not valid JSON text) and any real difference in the body are
// left as they are and still fail. Only the "body" key of the request is read.
func alignRequestBodyText(snap, got interface{}) {
	sm, ok := snap.(map[string]interface{})
	if !ok {
		return
	}
	gm, ok := got.(map[string]interface{})
	if !ok {
		return
	}
	text, ok := sm["body"].(string)
	if !ok {
		return
	}
	gb, ok := gm["body"]
	if !ok || gb == nil {
		return
	}
	if _, isStr := gb.(string); isStr {
		return
	}
	var parsed interface{}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return
	}
	want, err1 := json.Marshal(parsed)
	have, err2 := json.Marshal(gb)
	if err1 != nil || err2 != nil || !bytes.Equal(want, have) {
		return
	}
	sm["body"] = gb
}

// alignRequestURL maps a request URL Go reports against the test server
// (base) to the TS one: TS tests call the provider's real base URL, so
// `request.url` matches when the TS URL ends with the path Go requested.
func alignRequestURL(want, got interface{}, base string) interface{} {
	match := func(w, g interface{}) interface{} {
		ws, ok1 := w.(string)
		gs, ok2 := g.(string)
		if ok1 && ok2 && base != "" && strings.HasPrefix(gs, base) && strings.HasSuffix(ws, strings.TrimPrefix(gs, base)) {
			return ws
		}
		return g
	}
	if wm, ok := want.(map[string]interface{}); ok {
		if gm, ok := got.(map[string]interface{}); ok {
			if _, has := gm["url"]; has {
				gm["url"] = match(wm["url"], gm["url"])
			}
		}
		return got
	}
	return match(want, got)
}

// tsfixtureDateJSON is Date#toJSON of a recorded timestamp: the toISOString
// form (expanded years outside 0..9999), or null for an Invalid Date.
func tsfixtureDateJSON(t time.Time) interface{} {
	if s, ok := jsdate.ISOString(t); ok {
		return s
	}
	return nil
}
