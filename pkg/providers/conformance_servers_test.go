package providers_test

// W5 conformance matrix: canned servers. One server per cell; it records every
// request (method, URI, headers, body) and answers in the mode of the cell. The
// answers are a union of the response shapes of the wire families (OpenAI chat,
// Anthropic messages, Gemini, Cohere, embeddings, rerank), so a decoder of any
// family finds the fields it reads and ignores the rest.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

type confMode int

const (
	confOK         confMode = iota
	confEarlyClose          // the connection is closed with no response
	confMalformed           // 200 with a body that is not valid for any family
	conf400                 // 400 with a JSON error body
	conf500                 // 500 with a JSON error body
	confSlowStream          // one stream event, then the stream stays open until the client goes
)

var confModeNames = map[confMode]string{confOK: "ok", confEarlyClose: "serverClosesEarly", confMalformed: "malformedBody", conf400: "status400", conf500: "status500", confSlowStream: "slowStream"}

type confReq struct {
	Method, URI, Host string
	Header            http.Header
	Body              []byte
}

type confServer struct {
	*httptest.Server
	mu      sync.Mutex
	reqs    []confReq
	release chan struct{}
	once    sync.Once
}

const confUnionJSON = `{"id":"id-1","object":"chat.completion","model":"m","created":1,` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],` +
	`"content":[{"type":"text","text":"hi"}],"role":"assistant","stop_reason":"end_turn","type":"message",` +
	`"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],` +
	`"message":{"role":"assistant","content":[{"type":"text","text":"hi"}]},"finish_reason":"COMPLETE",` +
	`"data":[{"embedding":[0.1,0.2],"index":0,"object":"embedding"}],` +
	`"embeddings":{"float":[[0.1,0.2]]},"results":[{"index":0,"relevance_score":0.5}],` +
	`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"input_tokens":1,"output_tokens":1},` +
	`"text":"hi","status":"succeeded","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}]}`

const confSSE = "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hi\"}}]}\n\n" +
	"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"role\":\"assistant\",\"content\":[],\"usage\":{\"input_tokens\":1}}}\n\n" +
	"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"hi\"}]}}]}\n\n"

func newConfServer(mode confMode) *confServer {
	s := &confServer{release: make(chan struct{})}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.reqs = append(s.reqs, confReq{Method: r.Method, URI: r.RequestURI, Host: r.Host, Header: r.Header.Clone(), Body: b})
		s.mu.Unlock()
		stream := strings.Contains(string(b), `"stream":true`) || strings.Contains(r.URL.Path, "tream") ||
			strings.Contains(r.URL.RawQuery, "sse") || strings.Contains(r.Header.Get("Accept"), "event-stream")
		switch mode {
		case confEarlyClose:
			if hj, ok := w.(http.Hijacker); ok {
				if c, _, err := hj.Hijack(); err == nil {
					_ = c.Close()
				}
			}
		case confMalformed:
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{\"choices\": [[[ not json \x00")
		case conf400:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"bad request","type":"invalid_request_error"},"message":"bad request"}`)
		case conf500:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"boom"},"message":"boom"}`)
		case confSlowStream:
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, confSSE)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-s.release:
			case <-time.After(20 * time.Second):
			}
		default:
			if stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, confSSE+"data: [DONE]\n\n")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			body := confUnionJSON
			if strings.Contains(r.URL.Path, "speechtotext") {
				body = strings.Replace(body, `"status":"succeeded"`, `"status":"transcribed"`, 1) // Rev.ai job states
			}
			_, _ = io.WriteString(w, body)
		}
	}))
	return s
}

// Requests returns a copy of the recorded requests.
func (s *confServer) Requests() []confReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]confReq(nil), s.reqs...)
}

// Stop releases blocked handlers and closes the server.
func (s *confServer) Stop() {
	s.once.Do(func() { close(s.release) })
	s.CloseClientConnections()
	s.Close()
}
