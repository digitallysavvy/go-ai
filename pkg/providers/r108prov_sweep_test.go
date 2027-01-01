package providers_test

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/procgroup"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/mantle"
	vertexanthropic "github.com/digitallysavvy/go-ai/pkg/providers/googlevertex/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/minimax"
	"github.com/digitallysavvy/go-ai/pkg/providers/ollama"
	"github.com/digitallysavvy/go-ai/pkg/providers/replicate"
	"github.com/digitallysavvy/go-ai/pkg/providers/vercel"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Round 108 sweep: every provider that has a language model is called
// directly (DoGenerate and DoStream) with a self-referencing value in each
// form on ResponseFormat.Schema, as a tool's input schema and in
// ProviderOptions. A fatal stack overflow, a hang or a panic fails the
// probe. An error return, or a request sent with the cyclic part cut, both
// pass. Each key runs in a child process with an 8 MiB stack limit; when a
// child dies the parent records the probe it was in and restarts the child
// without it, so one run lists every failing probe.

// r108provExtraKeys are language-model providers that have no entry in the
// model deserializer registry; they are built by their constructors.
var r108provExtraKeys = []string{
	"ollama", "replicate", "vercel",
	"bedrock-anthropic", "bedrock-mantle", "vertex-anthropic",
}

// r108provKeyDirs maps every registered model deserializer key to the
// provider directory it belongs to, so a provider added later cannot be
// skipped: an unmapped key fails the coverage test.
var r108provKeyDirs = map[string]string{
	"perplexity": "perplexity", "quiverai.responses": "quiverai", "openai.completion": "openai",
	"alibaba": "alibaba", "alibaba.chat": "alibaba", "gmicloud.chat": "gmicloud", "gmicloud": "gmicloud",
	"huggingface": "huggingface", "huggingface.responses": "huggingface",
	"anthropic.messages": "anthropic", "anthropic": "anthropic", "anthropic-aws.messages": "anthropicaws",
	"bedrock": "bedrock", "amazon-bedrock": "bedrock", "aws-bedrock": "bedrock",
	"azure.chat": "azure", "azure-openai": "azure", "azure.completion": "azure", "azure.responses": "azure",
	"deepseek.chat": "deepseek", "deepseek": "deepseek", "zai": "zai", "zai.chat": "zai",
	"xai": "xai", "xai.responses": "xai",
	"google.vertex.chat": "googlevertex", "google-vertex": "googlevertex", "google.vertex.interactions": "googlevertex",
	"googleVertex.xai": "googlevertex/xai", "googleVertex.xai.chat": "googlevertex/xai",
	"openai": "openai", "openai.chat": "openai", "openai.responses": "openai",
	"moonshot": "moonshot", "moonshotai.chat": "moonshot",
	"google.generative-ai.interactions": "google", "google.interactions": "google", "google": "google", "google.generative-ai": "google",
	"gateway": "gateway", "mistral": "mistral", "mistral.chat": "mistral", "groq": "groq", "groq.chat": "groq",
	"baseten.chat": "baseten", "minimax.messages": "minimax", "subquadratic.chat": "subquadratic", "fireworks": "fireworks", "fireworks.chat": "fireworks", "tencent.chat": "tencent",
	"cohere.chat": "cohere", "cohere": "cohere", "cerebras": "cerebras", "cerebras.chat": "cerebras",
	"prodia.language": "prodia", "deepinfra.chat": "deepinfra", "deepinfra": "deepinfra",
	"together": "together", "togetherai.chat": "together", "open-responses.responses": "openresponses",
}

// r108provExtraDirs are the directories of r108provExtraKeys.
var r108provExtraDirs = map[string]string{
	"ollama": "ollama", "replicate": "replicate", "vercel": "vercel",
	"bedrock-anthropic": "bedrock/anthropic", "bedrock-mantle": "bedrock/mantle", "vertex-anthropic": "googlevertex/anthropic",
}

// r108provNoLanguageModel lists provider directories whose LanguageModel
// method returns a "no such model" error (no language model to probe).
// TestR108provSweepCoversEveryLanguageModelProvider checks the list against
// the source.
func r108provHasLanguageModel(dir string) (bool, error) {
	var found bool
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return false, err
	}
	re := regexp.MustCompile(`(?s)\) LanguageModel\(modelID string\) \(provider\.LanguageModel, error\) \{(.*?)\n\}`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			return false, err
		}
		for _, m := range re.FindAllSubmatch(b, -1) {
			body := string(m[1])
			if strings.Contains(body, "NoSuchModel") && !strings.Contains(body, "return New") && !strings.Contains(body, "return p.") {
				continue
			}
			found = true
		}
	}
	return found, nil
}

// r108provModel builds the language model of key against baseURL.
func r108provModel(key, baseURL string) (provider.LanguageModel, error) {
	switch key {
	case "minimax.messages":
		return minimax.New(minimax.Config{APIKey: "k", BaseURL: baseURL}).LanguageModel("m")
	case "ollama":
		return ollama.New(ollama.Config{BaseURL: baseURL}).LanguageModel("m")
	case "replicate":
		return replicate.New(replicate.Config{APIKey: "k", BaseURL: baseURL}).LanguageModel("o/m")
	case "vercel":
		return vercel.New(vercel.Config{APIKey: "k", BaseURL: baseURL}).LanguageModel("m")
	case "bedrock-anthropic":
		return anthropic.New(anthropic.Config{Region: "us-east-1", BearerToken: "k", BaseURL: baseURL}).LanguageModel("anthropic.claude-sonnet-4-5-20250929-v1:0")
	case "bedrock-mantle":
		return mantle.New(mantle.ProviderSettings{Region: "us-east-1", APIKey: "k", BaseURL: baseURL}).LanguageModel("openai.gpt-oss-120b")
	case "vertex-anthropic":
		return vertexanthropic.New(vertexanthropic.Options{Project: "p", Location: "us-east5", BaseURL: baseURL,
			AuthToken: func(context.Context) (string, error) { return "tok", nil }}).LanguageModel("claude-sonnet-4-5@20250929")
	}
	cfg := map[string]interface{}{}
	for _, k := range []string{"APIKey", "apiKey", "ApiKey"} {
		cfg[k] = "k"
	}
	for _, k := range []string{"BaseURL", "baseURL", "baseUrl"} {
		cfg[k] = baseURL
	}
	cfg["Region"] = "us-east-1"
	cfg["Project"] = "p"
	cfg["Location"] = "us-central1"
	cfg["ResourceName"] = "r"
	cfg["AWSAccessKeyID"] = "AKIDEXAMPLE"
	cfg["AWSSecretAccessKey"] = "secret"
	if key == "google.vertex.interactions" {
		for _, k := range []string{"APIKey", "apiKey", "ApiKey"} {
			delete(cfg, k)
		}
	}
	id := modelIDFor(key)
	switch key {
	case "bedrock", "amazon-bedrock", "aws-bedrock":
		id = "anthropic.claude-sonnet-4-5-20250929-v1:0"
	}
	return provider.DeserializeModel(provider.SerializedModel{Provider: key, ModelID: id, Config: cfg})
}

// ---- forms ----

type r108provForm struct {
	name  string
	build func() interface{} // a value that contains itself (or a typed nil)
}

func r108provCyclicMap() map[string]interface{} {
	m := map[string]interface{}{"type": "object"}
	m["properties"] = map[string]interface{}{"a": m}
	return m
}

func r108provOrderedCyclic() interface{} {
	o, err := schema.NewOrderedSchema([]byte(`{"type":"object","properties":{"a":{"type":"string"}}}`))
	if err != nil {
		panic(err)
	}
	m := o.JSONSchema()
	m["properties"] = map[string]interface{}{"a": m}
	return o
}

var r108provForms = []r108provForm{
	{"plain", func() interface{} { return r108provCyclicMap() }},
	{"jsonValidator", func() interface{} { return schema.NewJSONSchema(r108provCyclicMap()) }},
	{"simpleJSON", func() interface{} { return schema.NewSimpleJSONSchema(r108provCyclicMap()) }},
	{"validatorInMap", func() interface{} {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": schema.NewJSONSchema(r108provCyclicMap())}}
	}},
	{"ordered", r108provOrderedCyclic},
	{"twoKeys", func() interface{} {
		m := map[string]interface{}{"type": "object"}
		m["properties"] = map[string]interface{}{"a": m, "b": m}
		return m
	}},
	{"slice", func() interface{} {
		s := make([]interface{}, 1)
		s[0] = s
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"anyOf": s}}}
	}},
	{"nilOrdered", func() interface{} { return (*schema.OrderedSchema)(nil) }},
	{"nilValidator", func() interface{} { return (*schema.JSONSchemaValidator)(nil) }},
	{"nilStruct", func() interface{} { return (*schema.StructValidator)(nil) }},
	{"nilSimple", func() interface{} { return (*schema.SimpleJSONSchema)(nil) }},
	{"nilSimpleStruct", func() interface{} { return (*schema.SimpleStructSchema)(nil) }},
	{"nilSchemaIface", func() interface{} { var s schema.Schema; return s }},
	{"nilValidatorIface", func() interface{} { var v schema.Validator; return v }},
	{"nilInMap", func() interface{} {
		return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": (*schema.JSONSchemaValidator)(nil), "b": (*schema.OrderedSchema)(nil)}}
	}},
}

// r108provOptionNames are option names the providers read from
// ProviderOptions[<provider key>]; each is set to a self-referencing value.
var r108provOptionNames = []string{
	"thinking", "reasoning", "reasoningEffort", "metadata", "user", "safetySettings", "labels", "cachedContent",
	"responseModalities", "imageConfig", "structuredOutputs", "serviceTier", "logitBias", "extra_body", "extraBody",
	"cacheControl", "tools", "toolConfig", "additionalModelRequestFields", "guardrailConfig", "reasoningConfig",
	"promptCacheKey", "responseFormat", "schema", "jsonSchema", "stop", "include", "text", "contextManagement",
	"container", "mcpServers", "speed", "thinkingConfig", "parallelToolCalls", "store", "prediction", "web_search_options",
	"searchParameters", "enable_thinking", "extra", "headers", "providerOptions", "cyc",
}

func r108provProviderOptions(key string, mk func() interface{}) map[string]interface{} {
	keys := map[string]bool{key: true}
	for _, p := range strings.Split(key, ".") {
		keys[p] = true
	}
	for _, p := range strings.Split(key, "-") {
		keys[p] = true
	}
	for _, k := range []string{"openai", "anthropic", "google", "vertex", "googleVertex", "bedrock", "amazon-bedrock", "azure", "xai", "groq",
		"mistral", "cohere", "deepseek", "moonshotai", "togetherai", "fireworks", "perplexity", "openaiCompatible", "gateway",
		"huggingface", "alibaba", "cerebras", "deepinfra", "gmicloud", "zai", "tencent", "baseten", "subquadratic", "minimax", "ollama", "replicate", "vercel"} {
		keys[k] = true
	}
	out := map[string]interface{}{}
	for k := range keys {
		opts := map[string]interface{}{}
		for _, n := range r108provOptionNames {
			opts[n] = mk()
		}
		out[k] = opts
	}
	return out
}

type r108provProbe struct {
	name string
	// build returns the options, called in the child.
	build func(key string) *provider.GenerateOptions
}

func r108provBase() *provider.GenerateOptions {
	return &provider.GenerateOptions{Prompt: types.Prompt{Text: "hello"}}
}

func r108provProbes() []r108provProbe {
	var out []r108provProbe
	for _, f := range r108provForms {
		f := f
		out = append(out, r108provProbe{"rf-" + f.name, func(string) *provider.GenerateOptions {
			o := r108provBase()
			o.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: "out", Schema: f.build()}
			return o
		}})
		out = append(out, r108provProbe{"rfjs-" + f.name, func(string) *provider.GenerateOptions {
			o := r108provBase()
			o.ResponseFormat = &provider.ResponseFormat{Type: "json_schema", Name: "out", Schema: f.build()}
			return o
		}})
		out = append(out, r108provProbe{"tool-" + f.name, func(string) *provider.GenerateOptions {
			o := r108provBase()
			o.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: f.build()}}
			return o
		}})
	}
	out = append(out, r108provProbe{"po-map", func(key string) *provider.GenerateOptions {
		o := r108provBase()
		o.ProviderOptions = r108provProviderOptions(key, func() interface{} { return r108provCyclicMap() })
		return o
	}})
	out = append(out, r108provProbe{"po-slice", func(key string) *provider.GenerateOptions {
		o := r108provBase()
		o.ProviderOptions = r108provProviderOptions(key, func() interface{} {
			s := make([]interface{}, 1)
			s[0] = s
			return s
		})
		return o
	}})
	return out
}

// ---- child ----

type r108provBodies struct {
	mu   sync.Mutex
	list []string
}

func r108provServer(n *int64, bodies *r108provBodies) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		atomic.AddInt64(n, 1)
		if bodies != nil {
			bodies.mu.Lock()
			bodies.list = append(bodies.list, string(b))
			bodies.mu.Unlock()
		}
		if bytes.Contains(b, []byte(`"stream":true`)) || strings.Contains(r.URL.Path, "tream") || strings.Contains(r.URL.RawQuery, "sse") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"failed","error":"x"}`)
	}))
}

func r108provShort(err error) string {
	if err == nil {
		return ""
	}
	s := strings.ReplaceAll(err.Error(), "\n", " ")
	if len(s) > 90 {
		s = s[:90]
	}
	return s
}

// r108provRun runs one probe and reports (requests sent, error text).
func r108provRun(lm provider.LanguageModel, method string, opts *provider.GenerateOptions) error {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if method == "generate" {
		_, err := lm.DoGenerate(ctx, opts)
		return err
	}
	st, err := lm.DoStream(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	for i := 0; i < 1000; i++ {
		if _, err := st.Next(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
	return nil
}

// TestR108provSweepChild is the child process: it runs the probes of one
// key, printing BEGIN / END lines the parent reads after a crash.
func TestR108provSweepChild(t *testing.T) {
	key := os.Getenv("R108PROV_CHILD")
	if key == "" {
		t.Skip("child only")
	}
	debug.SetMaxStack(8 << 20)
	skip := map[string]bool{}
	for _, s := range strings.Split(os.Getenv("R108PROV_SKIP"), ",") {
		skip[s] = true
	}
	var n int64
	srv := r108provServer(&n, nil)
	defer srv.Close()
	lm, err := r108provModel(key, srv.URL)
	if err != nil || lm == nil {
		fmt.Printf("NOMODEL %v\n", err)
		return
	}
	probes := append([]r108provProbe{{"control", func(string) *provider.GenerateOptions {
		o := r108provBase()
		o.ResponseFormat = &provider.ResponseFormat{Type: "json", Name: "out", Schema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}}
		o.Tools = []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}}}
		return o
	}}}, r108provProbes()...)
	for _, method := range []string{"generate", "stream"} {
		for _, p := range probes {
			name := method + "/" + p.name
			if skip[name] {
				continue
			}
			fmt.Printf("BEGIN %s\n", name)
			before := atomic.LoadInt64(&n)
			done := make(chan struct{})
			go func() {
				select {
				case <-done:
				case <-time.After(30 * time.Second):
					fmt.Printf("HANG %s\n", name)
					os.Exit(3)
				}
			}()
			var perr error
			func() {
				defer func() {
					if r := recover(); r != nil {
						fmt.Printf("PANIC %s %v @ %s\n", name, r, r108provFrame(debug.Stack()))
						perr = fmt.Errorf("panic: %v", r)
					}
				}()
				perr = r108provRun(lm, method, p.build(key))
			}()
			close(done)
			fmt.Printf("END %s sent=%d err=%s\n", name, atomic.LoadInt64(&n)-before, r108provShort(perr))
		}
	}
}

// ---- parent ----

type r108provResult struct {
	sent int
	err  string
	bad  string // "" ok, else overflow / panic / hang / crash
}

var r108provEnd = regexp.MustCompile(`^END (\S+) sent=(\d+) err=(.*)$`)

// r108provSweepKey runs every probe of key and returns the results by name.
func r108provSweepKey(t *testing.T, key string) (map[string]r108provResult, string) {
	t.Helper()
	res := map[string]r108provResult{}
	var skip []string
	noModel := ""
	for round := 0; round < 400; round++ {
		cmd := exec.Command(os.Args[0], "-test.run=^TestR108provSweepChild$", "-test.v")
		cmd.Env = append(os.Environ(), "R108PROV_CHILD="+key, "R108PROV_SKIP="+strings.Join(skip, ","), "BASETEN_API_KEY=k", "TENCENT_TOKENHUB_API_KEY=k", "SUBQUADRATIC_API_KEY=k")
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		// procgroup stops the child at the deadline while it is provably
		// unreaped (no handle kill racing the reap; kill-audit-2).
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		werr := procgroup.Run(ctx, cmd, 5*time.Second)
		timedOut := ctx.Err() != nil
		cancel()
		if timedOut {
			t.Fatalf("%s: child did not finish", key)
		}
		out := buf.String()
		last := ""
		sc := bufio.NewScanner(strings.NewReader(out))
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "NOMODEL") {
				noModel = line
			}
			if strings.HasPrefix(line, "BEGIN ") {
				last = strings.TrimPrefix(line, "BEGIN ")
			}
			if m := r108provEnd.FindStringSubmatch(line); m != nil {
				var n int
				_, _ = fmt.Sscan(m[2], &n)
				bad := ""
				if strings.HasPrefix(m[3], "panic:") {
					bad = "panic"
				}
				res[m[1]] = r108provResult{sent: n, err: m[3], bad: bad}
				last = ""
			}
		}
		if werr == nil || last == "" {
			if werr != nil && last == "" {
				t.Logf("%s: child failed outside a probe: %v\n%.2000s", key, werr, out)
			}
			return res, noModel
		}
		bad := "crash"
		switch {
		case strings.Contains(out, "HANG "+last):
			bad = "hang"
		case strings.Contains(out, "stack overflow") || strings.Contains(out, "goroutine stack exceeds"):
			bad = "overflow"
		case strings.Contains(out, "panic:"):
			bad = "panic"
		}
		res[last] = r108provResult{bad: bad}
		skip = append(skip, last)
	}
	t.Fatalf("%s: too many crashing probes", key)
	return nil, ""
}

func r108provAllKeys() []string {
	keys := append([]string{}, provider.RegisteredModelDeserializerKeys()...)
	sort.Strings(keys)
	return append(keys, r108provExtraKeys...)
}

// TestR108provSweepCoversEveryLanguageModelProvider checks the keys of the
// sweep against the registry and against ls pkg/providers: every provider
// directory whose LanguageModel method returns a model is covered.
func TestR108provSweepCoversEveryLanguageModelProvider(t *testing.T) {
	keys := provider.RegisteredModelDeserializerKeys()
	covered := map[string]bool{}
	for _, k := range keys {
		d, ok := r108provKeyDirs[k]
		if !ok {
			t.Errorf("registered key %q has no entry in r108provKeyDirs: add it so the sweep covers its provider", k)
		}
		covered[d] = true
	}
	for k, d := range r108provExtraDirs {
		found := false
		for _, e := range r108provExtraKeys {
			found = found || e == k
		}
		if !found {
			t.Errorf("r108provExtraDirs has %q that is not an extra key", k)
		}
		covered[d] = true
	}
	var dirs []string
	err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != "." && d.Name() != "testdata" {
			has, err := r108provHasLanguageModel(p)
			if err != nil {
				return err
			}
			if has {
				dirs = append(dirs, filepath.ToSlash(p))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		if !covered[d] {
			t.Errorf("provider directory %s has a language model that the sweep does not call", d)
		}
	}
	all := r108provAllKeys()
	t.Logf("%d language-model provider directories, %d keys: %s", len(dirs), len(all), strings.Join(all, " "))
	if len(dirs) != 37 {
		t.Errorf("found only %d language-model provider directories (%v); the scan is wrong", len(dirs), dirs)
	}
	if got := len(all); got != len(keys)+len(r108provExtraKeys) || got != 66 {
		t.Errorf("sweep keys = %d, registry %d + extras %d, want 66 in total", got, len(keys), len(r108provExtraKeys))
	}
}

// TestR108provSweepCyclicValues is the sweep: no probe may overflow the
// stack, hang or panic, and the acyclic control must reach the server.
func TestR108provSweepCyclicValues(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns one process per provider key")
	}
	keys := r108provAllKeys()
	sem := make(chan struct{}, 3)
	var mu sync.Mutex
	table := map[string]map[string]r108provResult{}
	var wg sync.WaitGroup
	for _, key := range keys {
		key := key
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res, nomodel := r108provSweepKey(t, key)
			mu.Lock()
			defer mu.Unlock()
			table[key] = res
			if nomodel != "" {
				t.Errorf("%s: %s", key, nomodel)
			}
		}()
	}
	wg.Wait()
	ok, nonOK := 0, 0
	for _, key := range keys {
		res := table[key]
		var names []string
		for n := range res {
			names = append(names, n)
		}
		sort.Strings(names)
		if len(names) != 2*(1+len(r108provProbes())) {
			t.Errorf("%s: %d probes ran, want %d", key, len(names), 2*(1+len(r108provProbes())))
		}
		for _, n := range names {
			r := res[n]
			if r.bad != "" {
				nonOK++
				t.Errorf("%s %s: %s", key, n, r.bad)
				continue
			}
			ok++
			if strings.HasSuffix(n, "/control") && r.sent == 0 && !r108provNeedsADC[key] {
				t.Errorf("%s %s: the acyclic control sent no request (err=%s); the probes of this key would pass vacuously", key, n, r.err)
			}
		}
	}
	t.Logf("%d keys, %d probes ok, %d not ok", len(keys), ok, nonOK)
}

// r108provFrame returns the first function of the library (not of this
// test) in a stack, which names where a probe panicked.
func r108provFrame(stack []byte) string {
	for _, l := range strings.Split(string(stack), "\n") {
		if strings.HasPrefix(l, "github.com/digitallysavvy/go-ai/pkg/") && !strings.Contains(l, "providers_test.") {
			if i := strings.Index(l, "("); i > 0 {
				l = l[:i]
			}
			return strings.TrimPrefix(l, "github.com/digitallysavvy/go-ai/pkg/")
		}
	}
	return "?"
}

// r108provNeedsADC are keys whose model needs Google application default
// credentials before it sends any request: with none on the machine their
// control cannot reach the server, so their probes only exercise the
// request-building code that runs before the credentials are loaded.
var r108provNeedsADC = map[string]bool{
	"google.vertex.interactions": true, "googleVertex.xai": true, "googleVertex.xai.chat": true,
}
