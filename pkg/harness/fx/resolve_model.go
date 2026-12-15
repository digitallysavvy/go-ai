package fx

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
)

// resolveFxModel mirrors TS resolveFxModel (fx-subscription.ts). libfx has no
// default model for Codex or Grok subscriptions, because fx's built-in model
// is an AI Gateway ID. An explicit model wins; otherwise the model saved for
// the provider in the user's fx settings (~/.fx/settings.json: models.<provider>,
// or the legacy <provider>_model key when models.<provider> is null or absent)
// is used. Without either the result is empty and libfx rejects the missing
// model itself. A missing, unreadable or malformed settings file is never an
// error. The file is read through the same store the subscription credential
// files use (fileStore + parseCredentialDocument).
func resolveFxModel(provider, model, homeDirectory string) string {
	if model != "" || provider == "gateway" {
		return model
	}
	if homeDirectory == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		homeDirectory = h
	}
	settings, err := fileStore(filepath.Join(homeDirectory, ".fx", "settings.json")).read(context.Background())
	if err != nil || settings == nil {
		return ""
	}
	var saved any
	if models, _ := objectField(settings, "models"); models != nil {
		if obj, ok := models.(*jsonorder.Object); ok {
			saved, _ = objectField(obj, provider)
		}
	}
	if saved == nil {
		saved, _ = objectField(settings, provider+"_model")
	}
	if s, ok := saved.(string); ok && strings.TrimFunc(s, jsSpace) != "" {
		return s
	}
	return ""
}
