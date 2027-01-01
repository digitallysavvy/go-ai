package anthropicaws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS anthropic-aws-provider.ts builds AnthropicSkills with provider
// 'anthropic-aws.skills'; its errors carry that name (ruling 6).
func TestSkillsErrorsNameTheSkillsProvider(t *testing.T) {
	p8DefaultEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"bad"}}`))
	}))
	defer srv.Close()
	p, err := New(Config{BaseURL: srv.URL, APIKey: p8Key("test-", "key"), WorkspaceID: "wrkspc_test", Region: "us-west-2"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Skills().UploadSkill(context.Background(), types.UploadSkillOptions{
		Files: []types.UploadSkillFile{{Path: "index.ts", Data: types.FileData{Type: types.FileDataTypeData, Data: []byte("x")}}},
	})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v", err)
	}
	if pe.Provider != "anthropic-aws.skills" {
		t.Fatalf("provider = %q, want anthropic-aws.skills", pe.Provider)
	}
}
