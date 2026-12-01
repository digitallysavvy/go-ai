package types

import (
	"encoding/json"
	"testing"
)

// A JSON null leaves a decoded value unchanged for every decoder of this file.
func TestR112coreNullLeavesValue(t *testing.T) {
	img := ImageContentBlock{MediaType: "image/png", Data: []byte("abc")}
	if err := json.Unmarshal([]byte(`null`), &img); err != nil || img.MediaType != "image/png" || string(img.Data) != "abc" {
		t.Errorf("ImageContentBlock after null: %+v, %v", img, err)
	}
	tc := ToolCallContent{ToolCallID: "c"}
	if err := json.Unmarshal([]byte(`null`), &tc); err != nil || tc.ToolCallID != "c" {
		t.Errorf("ToolCallContent after null: %+v, %v", tc, err)
	}
	m := Message{Role: "user"}
	if err := json.Unmarshal([]byte(`null`), &m); err != nil || m.Role != "user" {
		t.Errorf("Message after null: %+v, %v", m, err)
	}
}
