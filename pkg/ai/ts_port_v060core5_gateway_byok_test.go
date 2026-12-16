package ai_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Port of packages/ai/src/telemetry/gateway-byok-telemetry.test.ts (the
// generateText case; the extraction case is
// TestIntegPort2ExtractKeepsGatewayBYOKCredentialsOutOfTelemetryErrors). The
// TS fetch mock is a local httptest server answering every request with HTTP
// 400. Go difference: the event's Settings holds funcs (TS JSON.stringify
// drops functions), so the JSON check covers the other fields and the whole
// event is also checked in its printed form.

// TS: packages/ai/src/telemetry/gateway-byok-telemetry.test.ts :: Gateway BYOK credentials in telemetry > keeps BYOK credentials out of telemetry integration errors
func TestTSPortV060Core5GatewayBYOKGenerateTextTelemetryErrors(t *testing.T) {
	secret := r114integFakeSecret("sk-", "byok-telemetry-secret")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request"}}`))
	}))
	defer srv.Close()
	gw, err := gateway.New(gateway.Config{APIKey: "test-gateway-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	model, err := gw.LanguageModel("openai/gpt-5")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
	defer cancel()
	onError := &integPort2ErrorIntegration{}
	zero := 0
	_, err = ai.GenerateText(ctx, ai.GenerateTextOptions{
		Model:  model,
		Prompt: "hello",
		ProviderOptions: map[string]interface{}{"gateway": map[string]interface{}{
			"byok": map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": secret}}},
		}},
		ExperimentalTelemetry: &telemetry.Options{Integrations: []telemetry.TelemetryIntegration{onError}},
		MaxRetries:            &zero,
	})
	if err == nil {
		t.Fatal("GenerateText succeeded, want the gateway 400 error")
	}
	if ctx.Err() != nil {
		t.Fatal("watchdog: GenerateText did not end")
	}
	onError.mu.Lock()
	defer onError.mu.Unlock()
	if len(onError.errors) != 1 {
		t.Fatalf("onError calls = %d, want 1", len(onError.errors))
	}
	event := onError.errors[0]
	eventJSON, err := json.Marshal(struct {
		Error     error
		CallID    string
		AIVersion string
		Steps     interface{}
	}{event.Error, event.CallID, event.AIVersion, event.Steps})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(eventJSON), secret) {
		t.Fatalf("telemetry error event carries the BYOK secret: %s", eventJSON)
	}
	if printed := fmt.Sprintf("%+v", event); strings.Contains(printed, secret) {
		t.Fatalf("telemetry error event carries the BYOK secret: %s", printed)
	}
	errorJSON, _ := json.Marshal(event.Error)
	if strings.Contains(string(errorJSON), secret) {
		t.Fatalf("telemetry error carries the BYOK secret: %s", errorJSON)
	}
	if event.Error != nil && strings.Contains(event.Error.Error(), secret) {
		t.Fatalf("telemetry error text carries the BYOK secret: %s", event.Error.Error())
	}
}
