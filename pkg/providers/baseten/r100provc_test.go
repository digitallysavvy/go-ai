package baseten

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS toImageUrl sends `part.data.url.toString()`, the WHATWG URL
// serialization: a state URL with an upper-case host, dot segments and a space
// reaches the wire normalized (low, unusual URLs).
func TestR100provcImageURLIsSerializedLikeAURLObject(t *testing.T) {
	s, m := portprovcSetup(t, portprovcFixture(t, "decisions-image.json"), 200)
	_, err := m.DoDecide(context.Background(), provider.DecisionCallOptions{
		State: []provider.DecisionStatePart{
			portprovcFile("image/jpeg", types.FileData{Type: types.FileDataTypeURL, URL: "HTTPS://Storage.Example.COM/a/../b c.jpg?x=1"}),
		},
		Questions: portprovcImageQuestions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"messages": []interface{}{map[string]interface{}{"role": "user", "content": []interface{}{
		map[string]interface{}{"type": "image_url", "image_url": map[string]interface{}{"url": "https://storage.example.com/b%20c.jpg?x=1"}},
	}}}}
	if got := s.calls[0].body["state"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("state = %v\nwant %v", got, want)
	}
}
