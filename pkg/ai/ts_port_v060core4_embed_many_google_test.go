package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/google"
)

// Ports of packages/ai/src/embed/embed-many-google.test.ts. The TS fetch mock
// is a local httptest server behind the Google provider's BaseURL (no
// external request). The server answers the batch endpoint with one embedding
// per request and the single endpoint with one embedding; the embedding is the
// number after "context " of the request's parts, or -1.
//
// Go differences: parallel batches reach the server in any order, so the
// recorded batches are sorted by the first context index they carry before the
// batch sizes and parts are compared (TS records them in call order).

type v060c4GoogleRequest struct {
	Content struct {
		Parts []map[string]interface{} `json:"parts"`
	} `json:"content"`
	OutputDimensionality *float64 `json:"outputDimensionality"`
}

type v060c4GoogleServer struct {
	URL string

	mu       sync.Mutex
	requests [][]v060c4GoogleRequest
	bodies   []string
	// failAt is the 0-based index of the HTTP call that answers 429 once.
	failAt int
}

func newV060c4GoogleServer(t *testing.T) *v060c4GoogleServer {
	s := &v060c4GoogleServer{failAt: -1}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		n := len(s.bodies)
		s.bodies = append(s.bodies, string(raw))
		s.mu.Unlock()
		if n == s.failAt {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("retry-after-ms", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":429,"message":"Rate limited","status":"RESOURCE_EXHAUSTED"}}`))
			return
		}
		var body struct {
			Requests []v060c4GoogleRequest `json:"requests"`
			v060c4GoogleRequest
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("bad request body: %v", err)
		}
		batch := body.Requests
		batched := strings.HasSuffix(r.URL.Path, ":batchEmbedContents")
		if !batched {
			batch = []v060c4GoogleRequest{body.v060c4GoogleRequest}
		}
		s.mu.Lock()
		s.requests = append(s.requests, batch)
		s.mu.Unlock()
		embeddings := make([]map[string]interface{}, len(batch))
		for i, req := range batch {
			v := -1.0
			for _, part := range req.Content.Parts {
				if text, _ := part["text"].(string); strings.HasPrefix(text, "context ") {
					v, _ = strconv.ParseFloat(text[len("context "):], 64)
				}
			}
			embeddings[i] = map[string]interface{}{"values": []float64{v}}
		}
		w.Header().Set("Content-Type", "application/json")
		if batched {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"embeddings": embeddings})
		} else {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"embedding": embeddings[0]})
		}
	}))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func (s *v060c4GoogleServer) model() provider.EmbeddingModel {
	return google.NewEmbeddingModel(google.New(google.Config{APIKey: "test-api-key", BaseURL: s.URL}), "gemini-embedding-2")
}

// batches returns the recorded batches ordered by the smallest context index
// they carry.
func (s *v060c4GoogleServer) batches() [][]v060c4GoogleRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([][]v060c4GoogleRequest(nil), s.requests...)
	key := func(b []v060c4GoogleRequest) int {
		min := -1
		for _, req := range b {
			for _, part := range req.Content.Parts {
				if text, _ := part["text"].(string); strings.HasPrefix(text, "context ") {
					n, _ := strconv.Atoi(text[len("context "):])
					if min < 0 || n < min {
						min = n
					}
				}
			}
		}
		return min
	}
	sort.SliceStable(out, func(i, j int) bool { return key(out[i]) < key(out[j]) })
	return out
}

func v060c4GoogleContent(n int, withNulls bool) []interface{} {
	content := make([]interface{}, n)
	for i := range content {
		if withNulls && i%3 == 0 {
			continue
		}
		content[i] = []interface{}{map[string]interface{}{"text": fmt.Sprintf("context %d", i)}}
	}
	return content
}

func TestV060Core4EmbedManyGoogle(t *testing.T) {
	for _, tc := range []struct {
		name string
		max  int
	}{
		// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > preserves content alignment through wrapped models with maxParallelCalls %s
		{"maxParallelCalls 1", 1},
		// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > preserves content alignment through wrapped models with maxParallelCalls %s
		{"maxParallelCalls 2", 2},
		// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > preserves content alignment through wrapped models with maxParallelCalls %s
		{"maxParallelCalls Infinity", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := newV060c4GoogleServer(t)
			content := v060c4GoogleContent(201, true)
			zero := 0
			res, err := v060c4Run(t, EmbedManyOptions{
				Model:            middleware.WrapEmbeddingModel(srv.model(), []*middleware.EmbeddingModelMiddleware{{SpecificationVersion: "v4"}}, nil, nil),
				Inputs:           make([]string, 201),
				ProviderOptions:  map[string]interface{}{"google": map[string]interface{}{"content": content}},
				MaxParallelCalls: tc.max,
				MaxRetries:       &zero,
			})
			if err != nil {
				t.Fatal(err)
			}
			wantEmb := make([][]float64, 201)
			for i, parts := range content {
				wantEmb[i] = []float64{float64(i)}
				if parts == nil {
					wantEmb[i] = []float64{-1}
				}
			}
			if !reflect.DeepEqual(res.Embeddings, wantEmb) {
				t.Fatalf("embeddings = %v", res.Embeddings)
			}
			batches := srv.batches()
			var sizes []int
			var gotParts []interface{}
			for _, b := range batches {
				sizes = append(sizes, len(b))
				for _, req := range b {
					gotParts = append(gotParts, req.Content.Parts)
				}
			}
			if !reflect.DeepEqual(sizes, []int{100, 100, 1}) {
				t.Fatalf("batch sizes = %v", sizes)
			}
			wantParts := make([]interface{}, 201)
			for i, parts := range content {
				if parts == nil {
					wantParts[i] = []map[string]interface{}{{"text": ""}}
					continue
				}
				wantParts[i] = parts
			}
			if !v060c4SameJSONValue(t, gotParts, wantParts) {
				t.Fatalf("request parts differ from the content: %v", gotParts[:3])
			}
			if len(res.Responses) != 3 || len(content) != 201 {
				t.Fatalf("responses = %d, content = %d", len(res.Responses), len(content))
			}
		})
	}
}

// v060c4SameJSONValue compares two values by their JSON form.
func v060c4SameJSONValue(t *testing.T, a, b interface{}) bool {
	t.Helper()
	ja, err1 := json.Marshal(a)
	jb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		t.Fatalf("marshal: %v %v", err1, err2)
	}
	return string(ja) == string(jb)
}

func TestV060Core4EmbedManyGoogleOptions(t *testing.T) {
	zero := 0
	for _, count := range []int{1, 101} {
		// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > allows middleware to normalize provider options for %s values
		t.Run(fmt.Sprintf("normalize provider options for %d values", count), func(t *testing.T) {
			srv := newV060c4GoogleServer(t)
			normalize := &middleware.EmbeddingModelMiddleware{
				SpecificationVersion: "v4",
				TransformParams: func(_ context.Context, params *provider.EmbedModelOptions, _ provider.EmbeddingModel) (*provider.EmbedModelOptions, error) {
					out := *params
					google := map[string]interface{}{}
					for k, v := range params.ProviderOptions["google"].(map[string]interface{}) {
						google[k] = v
					}
					n, err := strconv.Atoi(google["outputDimensionality"].(string))
					if err != nil {
						return nil, err
					}
					google["outputDimensionality"] = n
					out.ProviderOptions = map[string]interface{}{"google": google}
					return &out, nil
				},
			}
			content := make([]interface{}, count)
			for i := range content {
				content[i] = []interface{}{map[string]interface{}{"text": fmt.Sprintf("context %d", i)}}
			}
			inputs := make([]string, count)
			for i := range inputs {
				inputs[i] = "document"
			}
			_, err := v060c4Run(t, EmbedManyOptions{
				Model:           middleware.WrapEmbeddingModel(srv.model(), []*middleware.EmbeddingModelMiddleware{normalize}, nil, nil),
				Inputs:          inputs,
				ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"outputDimensionality": "128", "content": content}},
				MaxRetries:      &zero,
			})
			if err != nil {
				t.Fatal(err)
			}
			total := 0
			for _, b := range srv.batches() {
				for _, req := range b {
					total++
					if req.OutputDimensionality == nil || *req.OutputDimensionality != 128 {
						t.Fatalf("outputDimensionality = %v", req.OutputDimensionality)
					}
				}
			}
			if total != count {
				t.Fatalf("requests = %d, want %d", total, count)
			}
		})
	}

	// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > retries a failed batch with the same content without repeating successful batches
	t.Run("retry keeps the content", func(t *testing.T) {
		srv := newV060c4GoogleServer(t)
		srv.failAt = 1
		one := 1
		res, err := v060c4Run(t, EmbedManyOptions{
			Model:            srv.model(),
			Inputs:           make([]string, 201),
			ProviderOptions:  map[string]interface{}{"google": map[string]interface{}{"content": v060c4GoogleContent(201, false)}},
			MaxParallelCalls: 1,
			MaxRetries:       &one,
		})
		if err != nil {
			t.Fatal(err)
		}
		want := make([][]float64, 201)
		for i := range want {
			want[i] = []float64{float64(i)}
		}
		if !reflect.DeepEqual(res.Embeddings, want) {
			t.Fatalf("embeddings = %v", res.Embeddings)
		}
		srv.mu.Lock()
		bodies := append([]string(nil), srv.bodies...)
		srv.mu.Unlock()
		if len(bodies) != 4 || bodies[1] != bodies[2] {
			t.Fatalf("fetch calls = %d, retried body equal = %v", len(bodies), len(bodies) > 2 && bodies[1] == bodies[2])
		}
		var sizes []int
		for _, b := range srv.batches() {
			sizes = append(sizes, len(b))
		}
		if !reflect.DeepEqual(sizes, []int{100, 100, 1}) || len(res.Responses) != 3 {
			t.Fatalf("batch sizes = %v, responses = %d", sizes, len(res.Responses))
		}
	})

	// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > rejects mismatched content before making any requests
	t.Run("mismatched content", func(t *testing.T) {
		srv := newV060c4GoogleServer(t)
		inputs := make([]string, 101)
		for i := range inputs {
			inputs[i] = "document"
		}
		_, err := v060c4Run(t, EmbedManyOptions{
			Model:           srv.model(),
			Inputs:          inputs,
			ProviderOptions: map[string]interface{}{"google": map[string]interface{}{"content": make([]interface{}, 100)}},
			MaxRetries:      &zero,
		})
		want := "The number of multimodal content entries (100) must match the number of values (101)."
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error = %v, want %q", err, want)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if len(srv.bodies) != 0 {
			t.Fatalf("requests = %d, want 0", len(srv.bodies))
		}
	})

	// TS: packages/ai/src/embed/embed-many-google.test.ts :: embedMany with Google multimodal content > validates malformed content when its batch is processed
	t.Run("malformed content", func(t *testing.T) {
		srv := newV060c4GoogleServer(t)
		inputs := make([]string, 101)
		for i := range inputs {
			inputs[i] = "document"
		}
		content := make([]interface{}, 101)
		content[100] = []interface{}{map[string]interface{}{"text": 123}}
		_, err := v060c4Run(t, EmbedManyOptions{
			Model:            srv.model(),
			Inputs:           inputs,
			ProviderOptions:  map[string]interface{}{"google": map[string]interface{}{"content": content}},
			MaxParallelCalls: 1,
			MaxRetries:       &zero,
		})
		if err == nil || !strings.Contains(err.Error(), "invalid google provider options") {
			t.Fatalf("error = %v", err)
		}
		var sizes []int
		for _, b := range srv.batches() {
			sizes = append(sizes, len(b))
		}
		if !reflect.DeepEqual(sizes, []int{100}) {
			t.Fatalf("batch sizes = %v, want [100]", sizes)
		}
	})
}
