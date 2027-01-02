package ai

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS toJsonResponse uses prepareHeaders(init.headers, {content-type: JSON}):
// the default applies only when the given headers have no Content-Type. A
// Content-Type given through HeaderValues (any key spelling) is kept, and a
// HeaderValues entry with no value sets nothing.
func TestGenerateObjectToJSONResponseRespectsHeaderValuesContentType(t *testing.T) {
	model := &testutil.MockLanguageModel{StructuredSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: `{ "content": "Hello, world!" }`, FinishReason: types.FinishReasonStop}, nil
		}}
	res, err := GenerateObject(context.Background(), GenerateObjectOptions{Model: model, Schema: core23ContentSchema(), Prompt: "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		values http.Header
		want   []string
	}{
		"canonical key":  {http.Header{"Content-Type": {"application/vnd.test+json"}}, []string{"application/vnd.test+json"}},
		"lower-case key": {http.Header{"content-type": {"application/vnd.test+json"}}, []string{"application/vnd.test+json"}},
		"no value":       {http.Header{"Content-Type": {}}, []string{"application/json; charset=utf-8"}},
		"other header":   {http.Header{"Set-Cookie": {"a=1", "b=2"}}, []string{"application/json; charset=utf-8"}},
	} {
		resp, err := res.ToJSONResponse(&TextStreamResponseInit{HeaderValues: tc.values})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := resp.Header.Values("Content-Type"); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Content-Type = %q, want %q", name, got, tc.want)
		}
	}
}
