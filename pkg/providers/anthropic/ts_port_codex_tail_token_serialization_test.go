package anthropic

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Pin the Go credential-dropping contract for a supplier, whose result must
// neither be evaluated nor become part of the serialized model.
func TestTSPortCodexTailAnthropicDoesNotSnapshotTokenSupplier(t *testing.T) {
	calls := 0
	token := codexTailTokenFixture("serialized-", "token")
	m, err := New(Config{AuthTokenFunc: func(context.Context) (string, error) {
		calls++
		return token, nil
	}}).LanguageModel("claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(m.(interface {
		Serialize() provider.SerializedModel
	}).Serialize())
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 || strings.Contains(string(data), token) || strings.Contains(strings.ToLower(string(data)), "authtoken") {
		t.Fatal("serialization evaluated or retained a credential supplier")
	}
}

func codexTailTokenFixture(prefix, body string) string { return prefix + body }
