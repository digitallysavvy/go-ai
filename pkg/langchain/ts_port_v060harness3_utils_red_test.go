//go:build tsportred

package langchain

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/langchain/src/utils.test.ts :: convertUserContent > should convert binary image parts to canonical image blocks (response_metadata)
//
// RED: TS asserts response_metadata == {output_version: 'v1'} for a user message
// with a binary image block; Go sends {}. TestR94genRunStreamWireMessages pins {}
// for a URL image block, so which messages carry output_version needs the TS
// langchain-core rule before the wire shape is changed.
func TestTSPortH3UserBinaryImageResponseMetadata(t *testing.T) {
	parts := []types.ContentPart{types.TextContent{Text: "d"}, types.ImageContent{Image: []byte{1, 2, 3}, MimeType: "image/png"}}
	msg := ConvertModelMessages([]types.Message{{Role: types.RoleUser, Content: parts}})[0]
	if !reflect.DeepEqual(msg["response_metadata"], map[string]interface{}{"output_version": "v1"}) {
		t.Errorf("response_metadata = %#v", msg["response_metadata"])
	}
}
