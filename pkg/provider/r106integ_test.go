package provider

import (
	"strings"
	"testing"
)

// GUARANTEED 2 is a closed list: keys of providers that are not on it are not
// recognised by shape (several collide with model IDs), and are dropped by the
// name rule (class 1) where built-in configs hold them.
func TestR106integSecretShapeListIsClosed(t *testing.T) {
	type cfg struct {
		ModelID string
		Notes   string
		APIKey  string
		Headers map[string]string
	}
	for _, key := range []string{
		"gsk_abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJ",
		"fw_abcdefghijklmnopqrstuvwxyz0123",
		"vck_abcdefghijklmnopqrstuvwxyz0123456789",
		"r8_abcdefghijklmnopqrstuvwxyz0123456789",
		"xai-abcdefghijklmnopqrstuvwxyz0123456789",
		"pplx-abcdefghijklmnopqrstuvwxyz0123456789",
	} {
		out := r106serJSON(t, cfg{
			ModelID: "pplx-embed-v1-4b", Notes: key, APIKey: key,
			Headers: map[string]string{"Authorization": key, "X-Trace": key},
		})
		if !strings.Contains(out, `"pplx-embed-v1-4b"`) {
			t.Errorf("%s: model ID dropped: %s", key, out)
		}
		if strings.Count(out, key) != 2 {
			t.Errorf("%s: want it kept only under the neutral field and header (2), got %d: %s", key, strings.Count(out, key), out)
		}
		if strings.Contains(out, "APIKey") || strings.Contains(out, "Authorization") {
			t.Errorf("%s: credential-named field or header kept: %s", key, out)
		}
	}
}
