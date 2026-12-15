package tsrec

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
)

func gwHeaders(m tsfixture.WireModel) (apiKey string, h map[string]string) {
	apiKey = "test-api-key"
	h = map[string]string{}
	cfg, _ := m.Config["headers"].(map[string]interface{})
	for k, v := range cfg {
		s, _ := v.(string)
		switch lk := strings.ToLower(k); {
		case lk == "authorization" && strings.HasPrefix(s, "Bearer "):
			apiKey = strings.TrimPrefix(s, "Bearer ")
		case lk == "user-agent":
		default:
			h[k] = s
		}
	}
	return
}

// gatewaySuite is the gateway wire suite of pkg/providers (ts_wire_registry_test.go)
// with result observation; only the requests are diffed against TS there, the
// recorded assertions are checked here.
func gatewaySuite() tsfixture.WireSuite {
	return tsfixture.WireSuite{
		Skip: map[string]string{
			"~o11y": "observability headers come from the Vercel environment; covered by gateway unit tests",
			"GatewayLanguageModel > Provider Options > should pass provider routing order for doStream": "TS callers omit includeRawChunks here; streamText always sends it (false), which Go sends",
			"GatewayLanguageModel > Provider Options > should pass providerTimeouts for doStream":       "TS callers omit includeRawChunks here; streamText always sends it (false), which Go sends",
		},
		Provider: func(b string, m tsfixture.WireModel) (provider.Provider, error) {
			k, h := gwHeaders(m)
			return gateway.New(gateway.Config{APIKey: k, BaseURL: b, Headers: h})
		},
		Language: func(p provider.Provider, cls, id string) (provider.LanguageModel, error) { return p.LanguageModel(id) },
		ProviderTool: func(id, name string, args map[string]interface{}) (types.Tool, bool) {
			return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: name, ProviderArgs: args}, true
		},
	}
}

// TestPilotGatewayLanguageModel replays the recording of
// packages/gateway/src/gateway-language-model.test.ts through the wire engine
// and checks the recorded assertions against what Go returned and sent.
func TestPilotGatewayLanguageModel(t *testing.T) {
	const f = "gateway__gateway-language-model.jsonl.gz"
	files, _ := filepath.Glob(filepath.Join(recDir, "gateway__gateway-language-model*.jsonl.gz"))
	if len(files) == 0 {
		t.Fatal("no fixture")
	}
	var all []Result
	for _, file := range files {
		h, recs, err := tsfixture.ReadRec(file)
		if err != nil {
			t.Fatal(err)
		}
		if h.Package != "gateway" || h.TestFile != "src/gateway-language-model.test.ts" {
			t.Fatalf("unexpected fixture header %+v", h)
		}
		rs := ReplayWire(t, "pkg/internal/tsfixture/testdata/tsrec/"+filepath.Base(file), "gateway", gatewaySuite(), recs)
		all = append(all, rs...)
	}
	_ = f
	p, fl, pa := Counts(all)
	t.Logf("keys: %d proved, %d failed, %d partial (of %d)", p, fl, pa, len(all))
	WriteEvidence(all)
}
