package google

import "testing"

// TestR108integTypedInteractionsOptionsShapeChecked: the typed
// GoogleInteractionsProviderOptions gets the zod shape checks of
// responseFormat and environment its map form gets (cr-th-W8.md W8-3).
func TestR108integTypedInteractionsOptionsShapeChecked(t *testing.T) {
	bad := []GoogleInteractionsProviderOptions{
		{ResponseFormat: []map[string]interface{}{{"type": "w8-bogus"}}},
		{ResponseFormat: []map[string]interface{}{nil}},
		{ResponseFormat: []map[string]interface{}{{"type": "video", "resolution": "8k"}}},
		{Environment: 42},
		{Environment: map[string]interface{}{"type": "local"}},
	}
	for i, o := range bad {
		o := o
		if _, err := parseInteractionsProviderOptions(map[string]interface{}{"google": o}); err == nil {
			t.Errorf("case %d (value): accepted %+v", i, o)
		}
		if _, err := parseInteractionsProviderOptions(map[string]interface{}{"google": &o}); err == nil {
			t.Errorf("case %d (pointer): accepted %+v", i, o)
		}
	}
	good := GoogleInteractionsProviderOptions{
		ResponseFormat: []map[string]interface{}{{"type": "image", "aspectRatio": "16:9"}},
		Environment:    "remote-env",
	}
	got, err := parseInteractionsProviderOptions(map[string]interface{}{"google": good})
	if err != nil {
		t.Fatalf("valid typed options rejected: %v", err)
	}
	if len(got.ResponseFormat) != 1 || got.ResponseFormat[0]["aspectRatio"] != "16:9" || got.Environment != "remote-env" {
		t.Errorf("valid typed options changed: %+v", got)
	}
}
