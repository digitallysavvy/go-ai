package azure

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// TestTSWire replays the recorded TS azure tests (testdata/tswire/azure.jsonl.gz).
// It runs in-package so a provider built from a resource name (which selects
// Azure's URL layout: /v1 segment and api-version query) can still be pointed
// at the replay server. Language models are replayed here too (chat, completion, DeepSeek and
// Responses; their config url shows the base URL and api-version) and by TestTSCases.
func TestTSWire(t *testing.T) {
	r85provbSkipIfStaleRecording(t, "../testdata/tswire/azure.jsonl.gz", "keeps 502 responses retryable (upstream connect error or disconnect/reset before headers. reset reason: protocol error)")
	tsfixture.RunWire(t, "../testdata/tswire/azure.jsonl.gz", tsfixture.WireSuite{
		LanguageResults: true,
		LanguageFor:     wireLanguageModel,
		ProviderTool:    azureWireProviderTool,
		Skip: map[string]string{
			"speech > doGenerate > should use correct URL format":            "the TS test serves a Uint8Array-shaped JSON body as audio; the recording cannot carry it",
			"~custom fetch > token authentication > keeps credentials off":   "TS sends image downloads through the caller fetch; Go keeps the validated, DNS-pinned download transport (known difference: DNS protection on by default, S2), so the files.example.com downloads do not reach the replay server; credential stripping is covered by the azure image unit tests",
			"~custom fetch > api-key authentication > keeps credentials off": "TS sends image downloads through the caller fetch; Go keeps the validated, DNS-pinned download transport (known difference: DNS protection on by default, S2), so the files.example.com downloads do not reach the replay server; credential stripping is covered by the azure image unit tests",
		},
		Provider: func(base string, m tsfixture.WireModel) (provider.Provider, error) {
			srv := base
			if u, err := url.Parse(base); err == nil {
				srv = u.Scheme + "://" + u.Host
			}
			headers := map[string]string{}
			if h, ok := m.Config["headers"].(map[string]interface{}); ok {
				for k, v := range h {
					if s, ok := v.(string); ok && !strings.EqualFold(k, "user-agent") && !strings.EqualFold(k, "api-key") {
						headers[k] = s
					}
				}
			}
			guard := &http.Client{Transport: tsfixture.GuardTransport{Next: http.DefaultTransport}}
			// The TS tests that use a tokenProvider are recorded without it
			// (code): stand in for it with one that serves the Authorization
			// values the TS requests carried, one per request. A call that
			// passes its own Authorization header gets a token that must not
			// be sent.
			var tokens func(context.Context) (string, error)
			apiKey := "test-api-key"
			if h, ok := m.Config["headers"].(map[string]interface{}); ok {
				if k, ok := h["api-key"].(string); ok && k != "" {
					apiKey = k // the key the TS test configured
				}
			}
			if len(m.RequestAuth) > 0 && m.RequestAuth[0] != "" {
				apiKey = ""
				var mu sync.Mutex
				n := 0
				explicit := false
				for k := range m.CallHeaders {
					explicit = explicit || strings.EqualFold(k, "authorization")
				}
				auth := m.RequestAuth
				tokens = func(context.Context) (string, error) {
					mu.Lock()
					defer mu.Unlock()
					i := n
					n++
					if explicit || i >= len(auth) {
						return "token-that-must-not-be-sent", nil
					}
					return strings.TrimPrefix(auth[i], "Bearer "), nil
				}
			}
			// The TS provider's apiVersion setting (the "modified api
			// version" cases); before r93 these cases failed on the image
			// decode before the query was compared.
			apiVersion, _ := m.Config["apiVersion"].(string)
			// Language models carry the TS url() template in their config:
			// it shows the base URL and api-version the TS provider used.
			langBase, langHost := "", ""
			if u, ok := m.Config["url"].(string); ok && strings.HasSuffix(m.Cls, "LanguageModel") {
				if pu, err := url.Parse(u); err == nil {
					langHost = pu.Scheme + "://" + pu.Host
					langBase = langHost + strings.TrimSuffix(pu.Path, "/PATH")
					if i := strings.Index(langBase, "/deployments/"); i >= 0 {
						langBase = langBase[:i] // useDeploymentBasedUrls: the model adds /deployments/<id>
					}
					if v := pu.Query().Get("api-version"); v != "" {
						apiVersion = v
						// unversioned base: TS appended /v1 and api-version
						langBase = strings.TrimSuffix(langBase, "/v1")
					}
				}
			}
			p, err := New(Config{
				BaseURL:                langBase,
				APIVersion:             apiVersion,
				APIKey:                 apiKey,
				ADTokenProvider:        tokens,
				UseDeploymentBasedURLs: usesDeployments(m),
				ResourceName:           "test-resource",
				Headers:                headers,
				HTTPClient:             guard,
				SpeechBaseURL:          srv,
				MaiBaseURL:             srv + "/mai/v1", // the MAI routes live under /mai/v1
			})
			if err != nil {
				return nil, err
			}
			replayBase := srv + "/openai"
			if langBase != "" {
				replayBase = srv + strings.TrimPrefix(langBase, langHost)
			}
			p.client.SetBaseURL(replayBase)
			p.config.BaseURL = replayBase // openai-backed models derive their URL from it
			return p, nil
		},
	})
}

func usesDeployments(m tsfixture.WireModel) bool {
	for _, u := range m.RequestURLs {
		if strings.Contains(u, "/deployments/") {
			return true
		}
	}
	return false
}

// r85provbSkipIfStaleRecording skips the replay of a recording made before TS
// 30548ee7f9: Go follows that range's transcription defaults (TS 9026c7de79)
// and Speech 502 handling (TS c3b6fef1ff), which the older recording lacks.
// The 30548ee7f9 recording is in
// state/parity/oct_27_2026/reports/r85-provb-tswire/.
func r85provbSkipIfStaleRecording(t *testing.T, path, marker string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return
	}
	data, err := io.ReadAll(zr)
	if err != nil {
		return
	}
	if !bytes.Contains(data, []byte(marker)) {
		t.Skipf("%s predates TS 30548ee7f9 (no %q); replace it with the r85 recording", path, marker)
	}
}

// wireLanguageModel picks the Go language model for a recorded TS class and
// applies the recorded requestModelId (the deployment) when it differs from
// the model ID.
func wireLanguageModel(p provider.Provider, m tsfixture.WireModel) (provider.LanguageModel, error) {
	ap := p.(*Provider)
	id := m.ModelID
	var settings *LanguageModelSettings
	if req, _ := m.Config["requestModelId"].(string); req != "" && req != id {
		settings = &LanguageModelSettings{ModelID: id}
		id = req
	}
	switch m.Cls {
	case "OpenAIChatLanguageModel":
		return ap.ChatModelWithSettings(id, settings)
	case "OpenAICompletionLanguageModel":
		return ap.CompletionModelWithSettings(id, settings)
	case "DeepSeekChatLanguageModel":
		return ap.DeepSeekModel(id)
	}
	return ap.ResponsesModelWithSettings(id, settings)
}

// azureWireProviderTool builds the Go tool for a TS provider tool the azure
// recordings use (the TS azure.tools.* factories carry the openai.* ids). The
// typed Go config is decoded from the TS args; an arg the Go config does not
// know makes the case skip, as in the openai suite.
func azureWireProviderTool(id, name string, args map[string]interface{}) (types.Tool, bool) {
	raw, _ := json.Marshal(args)
	decode := func(v interface{}) bool { return len(args) == 0 || json.Unmarshal(raw, v) == nil }
	var t types.Tool
	switch id {
	case "openai.file_search":
		var c openaitool.FileSearchConfig
		if !decode(&c) {
			return t, false
		}
		t = FileSearch(c)
	case "openai.code_interpreter":
		var c openaitool.CodeInterpreterConfig
		if !decode(&c) {
			return t, false
		}
		t = CodeInterpreter(c)
	case "openai.image_generation":
		var c openaitool.ImageGenerationConfig
		if !decode(&c) {
			return t, false
		}
		t = ImageGeneration(c)
	case "openai.web_search_preview":
		var c openaitool.WebSearchPreviewConfig
		if !decode(&c) {
			return t, false
		}
		t = WebSearchPreview(c) //nolint:staticcheck // exercises the deprecated tool
	case "openai.tool_search":
		var c struct {
			Execution   string                 `json:"execution"`
			Description string                 `json:"description"`
			Parameters  map[string]interface{} `json:"parameters"`
		}
		if !decode(&c) {
			return t, false
		}
		t = ToolSearch(openaitool.ToolSearchArgs{Execution: c.Execution, Description: c.Description, Parameters: c.Parameters})
	case "openai.custom":
		var c openaitool.CustomTool
		if !decode(&c) {
			return t, false
		}
		t = c.ToTool(name)
	case "openai.apply_patch":
		t = ApplyPatch()
	case "openai.shell":
		if len(args) == 0 {
			t = Shell()
			break
		}
		env, _ := args["environment"].(map[string]interface{})
		if len(args) != 1 || env == nil {
			return t, false
		}
		typ, _ := env["type"].(string)
		switch typ {
		case "containerAuto":
			if len(env) != 1 {
				return t, false
			}
			t = Shell(responses.WithShellEnvironment(responses.ShellEnvironment{Type: "container_auto"}))
		case "containerReference":
			cid, _ := env["containerId"].(string)
			if len(env) != 2 || cid == "" {
				return t, false
			}
			t = Shell(responses.WithShellEnvironment(responses.ShellEnvironment{Type: "container_reference", ContainerID: &cid}))
		case "local":
			var skills []responses.ShellSkill
			list, _ := env["skills"].([]interface{})
			if len(env) != 2 || len(list) == 0 {
				return t, false
			}
			for _, e := range list {
				m, _ := e.(map[string]interface{})
				n, _ := m["name"].(string)
				d, _ := m["description"].(string)
				p, _ := m["path"].(string)
				if len(m) != 3 {
					return t, false
				}
				skills = append(skills, responses.ShellSkill{Name: &n, Description: &d, Path: &p})
			}
			t = Shell(responses.WithShellEnvironment(responses.ShellEnvironment{Type: "local", Skills: skills}))
		default:
			return t, false
		}
	default:
		return t, false
	}
	t.Type, t.Name, t.ProviderID = types.ToolTypeProviderDefined, name, id
	return t, true
}
