package subquadratic

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Robustness over input kinds (the repo's standing rule): nil and typed nil
// options, unencodable caller values, a cancelled context, non-2xx responses
// with malformed bodies, empty and truncated streams, and the stream Close
// contract.

// r112subqHangNet bounds a wait that must end; it is a hang net, not an assertion.
const r112subqHangNet = 30 * time.Second

type r112subqPanicker struct{}

func (r112subqPanicker) MarshalJSON() ([]byte, error) { panic("boom") }

func TestR112subqNilAndTypedNilOptionsAreAbsent(t *testing.T) {
	var nilMap map[string]interface{}
	var nilSlice []interface{}
	kinds := map[string]interface{}{
		"typed nil ptr": (*DecisionModelOptions)(nil), "nil map": nilMap, "nil slice": nilSlice, "untyped nil": nil,
		"zero struct": DecisionModelOptions{}, "ptr to zero": &DecisionModelOptions{}, "empty map": map[string]interface{}{},
	}
	for name, v := range kinds {
		t.Run("decision/"+name, func(t *testing.T) {
			s := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
			opts := r112subqDecisionCall()
			opts.ProviderOptions = map[string]interface{}{"subquadratic": v}
			res, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), opts)
			if err != nil || len(res.Warnings) != 0 {
				t.Fatalf("err %v warnings %+v", err, res)
			}
		})
		t.Run("chat/"+name, func(t *testing.T) {
			s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
			res, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"subquadratic": v}})
			if err != nil || len(res.Warnings) != 0 || s.only(t).raw != r112subqBodyBase {
				t.Fatalf("err %v warnings %+v body %s", err, res, s.only(t).raw)
			}
		})
	}
	// Nil options and nil provider options map.
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	m := r112subqChatModel(t, s, Config{})
	if _, err := m.DoGenerate(context.Background(), nil); err != nil {
		t.Fatalf("nil options: %v", err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x"), ProviderOptions: nil}); err != nil {
		t.Fatal(err)
	}
	st, err := m.DoStream(context.Background(), nil)
	if err != nil {
		t.Fatalf("nil options stream: %v", err)
	}
	_ = st.Close()
}

// Typed option struct and map form are validated the same way: a key is an
// unsupported-option warning as spelled; both forms agree with the same value.
func TestR112subqDecisionOptionKeysAreReportedAsSpelled(t *testing.T) {
	for name, opts := range map[string]interface{}{
		"map":        map[string]interface{}{"Temperature": 1, "top_p": 2},
		"typed map":  map[string]int{"Temperature": 1, "top_p": 2},
		"string map": map[string]string{"Temperature": "a", "top_p": "b"},
		"json struct": struct {
			Temperature, TopP int `json:"-"`
		}{},
		"tagged struct": struct {
			Temperature int `json:"Temperature"`
			TopP        int `json:"top_p"`
		}{1, 2},
		"ptr to tagged struct": &struct {
			Temperature int `json:"Temperature"`
			TopP        int `json:"top_p"`
		}{1, 2},
	} {
		t.Run(name, func(t *testing.T) {
			s := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
			call := r112subqDecisionCall()
			call.ProviderOptions = map[string]interface{}{"subquadratic": opts}
			res, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), call)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, w := range res.Warnings {
				got = append(got, w.Feature)
			}
			want := "providerOptions.subquadratic.Temperature,providerOptions.subquadratic.top_p"
			if name == "json struct" {
				want = ""
			}
			if strings.Join(got, ",") != want {
				t.Fatalf("warnings %v", got)
			}
		})
	}
}

// The chat options take their Go-typed forms like the map form: the same body.
func TestR112subqChatOptionFormsAgree(t *testing.T) {
	want := r112subqBodyHead + `,"reasoning_effort":"low","user":"u"}`
	for name, opts := range map[string]interface{}{
		"map":        map[string]interface{}{"reasoningEffort": "low", "user": "u"},
		"string map": map[string]string{"reasoningEffort": "low", "user": "u"},
		"struct": struct {
			ReasoningEffort string `json:"reasoningEffort"`
			User            string `json:"user"`
		}{"low", "u"},
	} {
		t.Run(name, func(t *testing.T) {
			body, _ := r112subqPrepare(t, &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"subquadratic": opts}})
			if body != want {
				t.Fatalf("body %s", body)
			}
		})
	}
	// A wrongly typed option is an error with zero requests.
	for _, bad := range []map[string]interface{}{{"reasoningEffort": 5}, {"user": 5}, {"textVerbosity": []string{"x"}}, {"strictJsonSchema": "yes"}} {
		s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
		_, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{ProviderOptions: map[string]interface{}{"subquadratic": bad}})
		if err == nil || s.count() != 0 {
			t.Fatalf("%v: err %v requests %d", bad, err, s.count())
		}
	}
}

// An unencodable caller value is an error with zero requests, never a silent
// drop; a panicking marshaler is an error, not a crash.
func TestR112subqUnencodableValuesFailBeforeAnyRequest(t *testing.T) {
	cycle := map[string]interface{}{}
	cycle["self"] = cycle
	bad := map[string]interface{}{
		"chan": make(chan int), "func": func() {}, "cycle": cycle, "panicking marshaler": r112subqPanicker{},
		"nested chan": map[string]interface{}{"a": make(chan int), "b": 1},
	}
	for name, v := range bad {
		t.Run("decision state/"+name, func(t *testing.T) {
			s := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
			opts := r112subqDecisionCall()
			opts.State = []provider.DecisionStatePart{provider.DecisionJSONPart(v)}
			if _, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), opts); err == nil || s.count() != 0 {
				t.Fatalf("err %v requests %d", err, s.count())
			}
		})
		for _, where := range []string{"instructions", "boolean criteria", "score criteria", "choice criteria"} {
			t.Run("decision "+where+"/"+name, func(t *testing.T) {
				s := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
				opts := r112subqDecisionCall()
				switch where {
				case "instructions":
					q := opts.Questions["is_urgent"]
					q.Instructions = v
					opts.Questions["is_urgent"] = q
				case "boolean criteria":
					q := opts.Questions["is_urgent"]
					q.Criteria = map[string]interface{}{"true": v}
					opts.Questions["is_urgent"] = q
				case "score criteria":
					opts.Questions["frustration"] = provider.DecisionQuestion{Type: "score", Instructions: "x", Criteria: []interface{}{v, "b"}}
				case "choice criteria":
					opts.Questions["department"] = provider.DecisionQuestion{Type: "choice", Instructions: "x", Criteria: map[string]interface{}{"a": v, "b": nil}}
				}
				if _, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), opts); err == nil || s.count() != 0 {
					t.Fatalf("err %v requests %d", err, s.count())
				}
			})
		}
		t.Run("chat tool parameters/"+name, func(t *testing.T) {
			s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
			opts := &provider.GenerateOptions{Tools: []types.Tool{{Name: "w", Parameters: map[string]interface{}{"type": "object", "x": v}}}}
			if _, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), opts); err == nil || s.count() != 0 {
				t.Fatalf("err %v requests %d", err, s.count())
			}
		})
	}
	// A cycle under the option key is an error on every kind, read or not.
	for _, key := range []string{"subquadratic"} {
		s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
		_, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{ProviderOptions: map[string]interface{}{key: cycle}})
		ds := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
		opts := r112subqDecisionCall()
		opts.ProviderOptions = map[string]interface{}{key: map[string]interface{}{"metadata": cycle}}
		_, derr := r112subqDecisionModel(t, ds, Config{}).DoDecide(context.Background(), opts)
		for _, e := range []error{err, derr} {
			if e == nil || !strings.Contains(e.Error(), "providerOptions.subquadratic") || !strings.Contains(e.Error(), "must not contain a reference cycle.") {
				t.Fatalf("cycle err %v", e)
			}
		}
		if s.count()+ds.count() != 0 {
			t.Fatal("requests sent for a cyclic option")
		}
	}
	// NaN and Infinity encode as null, as JSON.stringify does.
	s := r112subqNewServer(t, 200, "application/json", `{"answers":{"is_urgent":{"type":"noul","noul":0.5}}}`)
	call := provider.DecisionCallOptions{State: []provider.DecisionStatePart{provider.DecisionJSONPart(map[string]interface{}{"a": math.NaN(), "b": math.Inf(1)})},
		Questions: map[string]provider.DecisionQuestion{"is_urgent": {Type: "boolean", Instructions: "x"}}}
	if _, err := r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), call); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.only(t).raw, `"state":{"a":null,"b":null}`) {
		t.Fatalf("body %s", s.only(t).raw)
	}
}

func TestR112subqCancelledContextSendsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s := r112subqChatServer(t, string(r112subqFixture(t, "chat-completion.json")))
	m := r112subqChatModel(t, s, Config{})
	opts := func() *provider.GenerateOptions { return &provider.GenerateOptions{Prompt: r112subqPrompt("x")} }
	if _, err := m.DoGenerate(ctx, opts()); !errors.Is(err, context.Canceled) {
		t.Fatalf("generate: %v", err)
	}
	if st, err := m.DoStream(ctx, opts()); !errors.Is(err, context.Canceled) {
		if st != nil {
			_ = st.Close()
		}
		t.Fatalf("stream: %v", err)
	}
	ds := r112subqNewServer(t, 200, "application/json", string(r112subqFixture(t, "decisions.json")))
	if _, err := r112subqDecisionModel(t, ds, Config{}).DoDecide(ctx, r112subqDecisionCall()); !errors.Is(err, context.Canceled) {
		t.Fatalf("decide: %v", err)
	}
	if s.count()+ds.count() != 0 {
		t.Fatal("a request was sent on a cancelled context")
	}
}

// A non-2xx response with an empty, non-JSON, truncated or differently shaped
// body is an error with the status, never a panic or a hang.
func TestR112subqNon2xxWithMalformedBody(t *testing.T) {
	for _, body := range []string{"", "<html>nope</html>", `{"error":`, `null`, `[]`, `"text"`, `{"detail":{"message":5}}`, `{"detail":[]}`, strings.Repeat("x", 1<<20)} {
		for _, status := range []int{400, 401, 429, 500, 503} {
			s := r112subqNewServer(t, status, "text/html", body)
			_, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{})
			var pe *providererrors.ProviderError
			if !errors.As(err, &pe) || pe.StatusCode != status {
				t.Fatalf("chat %d %.20q: %#v", status, body, err)
			}
			st, err := r112subqChatModel(t, s, Config{}).DoStream(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
			if st != nil || !errors.As(err, &pe) || pe.StatusCode != status {
				t.Fatalf("stream %d %.20q: %v %#v", status, body, st, err)
			}
			_, err = r112subqDecisionModel(t, s, Config{}).DoDecide(context.Background(), r112subqDecisionCall())
			if !errors.As(err, &pe) || pe.StatusCode != status {
				t.Fatalf("decision %d %.20q: %#v", status, body, err)
			}
			if strings.Contains(err.Error(), r112subqKey) {
				t.Fatal("key in error")
			}
		}
	}
}

// A 200 response that is not the expected body is an error, not a zero result.
func TestR112subqSuccessWithMalformedBody(t *testing.T) {
	for _, body := range []string{"", "not json", `{"choices":`, `{}`, `[]`, `null`, `{"choices":[]}`} {
		s := r112subqChatServer(t, body)
		if res, err := r112subqGenerate(t, r112subqChatModel(t, s, Config{}), &provider.GenerateOptions{}); err == nil {
			t.Fatalf("chat %q: result %+v", body, res)
		}
		ds := r112subqNewServer(t, 200, "application/json", body)
		if res, err := r112subqDecisionModel(t, ds, Config{}).DoDecide(context.Background(), r112subqDecisionCall()); err == nil {
			t.Fatalf("decision %q: result %+v", body, res)
		}
	}
}

// r112subqCollect drains a stream and returns the chunk types and the first
// error chunk text.
func r112subqCollect(t *testing.T, s provider.TextStream) (types []provider.ChunkType, errText string) {
	t.Helper()
	for {
		c, err := s.Next()
		if err != nil || c == nil {
			if err != nil && err != io.EOF {
				errText = err.Error()
			}
			return types, errText
		}
		types = append(types, c.Type)
		if c.Type == provider.ChunkTypeError && errText == "" {
			errText = c.Text
		}
	}
}

// An empty stream and a stream that ends mid-event end with an error chunk
// ("ended without a finish reason") and a finish, then EOF; nothing hangs.
func TestR112subqEmptyAndTruncatedStreams(t *testing.T) {
	event := func(delta string) string {
		return `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"subq-savant-1.4","choices":[{"index":0,"delta":` + delta + `}]}` + "\n\n"
	}
	for name, body := range map[string]string{
		"empty":                  "",
		"comment only":           ": ping\n\n",
		"no finish":              event(`{"content":"hi"}`),
		"mid-event":              event(`{"content":"hi"}`) + `data: {"choices":[{"index":0,"delta":{"content":"3`,
		"mid-event no newline":   `data: {"choices":[{"index":0,"delta":{"content":"3"}}]}`,
		"held trace at the end":  event(`{"reasoning":"rt1.0.AA"}`),
		"held prefix at the end": event(`{"reasoning":"rt"}`),
	} {
		t.Run(name, func(t *testing.T) {
			s := r112subqStreamServer(t, body)
			st, err := r112subqChatModel(t, s, Config{}).DoStream(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
			if err != nil {
				t.Fatal(err)
			}
			_, errText := r112subqCollect(t, st)
			if errText != "Response stream ended without a finish reason." {
				t.Fatalf("error chunk %q", errText)
			}
			if c, err := st.Next(); c != nil || err != io.EOF {
				t.Fatalf("after the end: %v %v", c, err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
	// A malformed event is an error chunk, not a hang.
	s := r112subqStreamServer(t, "data: {not json}\n\n")
	st, err := r112subqChatModel(t, s, Config{}).DoStream(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
	if err != nil {
		t.Fatal(err)
	}
	if _, errText := r112subqCollect(t, st); !strings.Contains(errText, "JSON parsing failed") {
		t.Fatalf("error chunk %q", errText)
	}
	_ = st.Close()
}

// Close is idempotent and unblocks a Next that waits on the server, with a
// reasoning delta held back by the wrapper or not.
func TestR112subqStreamCloseUnblocksNext(t *testing.T) {
	for name, first := range map[string]string{
		"plain text":      `{"content":"hi"}`,
		"held trace":      `{"reasoning":"rt1.0.AA"}`,
		"held prefix":     `{"reasoning":"rt"}`,
		"plain reasoning": `{"reasoning":"think"}`,
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			sent := make(chan struct{})
			s := r112subqStreamServer(t, "")
			s.respond = func(w http.ResponseWriter, r *http.Request) bool {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				_, _ = io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":`+first+`}]}`+"\n\n")
				w.(http.Flusher).Flush()
				close(sent)
				select {
				case <-release:
				case <-r.Context().Done():
				}
				return true
			}
			defer close(release)
			st, err := r112subqChatModel(t, s, Config{}).DoStream(context.Background(), &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
			if err != nil {
				t.Fatal(err)
			}
			<-sent
			// Read until Next would block: run it in a goroutine and close.
			done := make(chan struct{})
			go func() {
				defer close(done)
				for {
					c, err := st.Next()
					if err != nil || c == nil {
						return
					}
				}
			}()
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatalf("second Close: %v", err)
			}
			select {
			case <-done:
			case <-time.After(r112subqHangNet):
				t.Fatal("Next did not return after Close")
			}
			if c, err := st.Next(); c != nil && err == nil {
				// A stream that was closed may still hand out a queued chunk
				// at most once; it must end right after.
				if c, err = st.Next(); c != nil && err == nil {
					t.Fatalf("Next after Close returned %v", c)
				}
			}
		})
	}
}

// A cancelled context unblocks a Next that waits on the server.
func TestR112subqStreamContextCancelUnblocksNext(t *testing.T) {
	release := make(chan struct{})
	sent := make(chan struct{})
	s := r112subqStreamServer(t, "")
	s.respond = func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"reasoning":"rt1."}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		close(sent)
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return true
	}
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := r112subqChatModel(t, s, Config{}).DoStream(ctx, &provider.GenerateOptions{Prompt: r112subqPrompt("x")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	<-sent
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := st.Next()
			if err != nil || c == nil {
				return
			}
		}
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(r112subqHangNet):
		t.Fatal("Next did not return after the context was cancelled")
	}
}
