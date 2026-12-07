package google

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116 verify (sweep-dropped), class "a func / chan member of provider
// options is omitted, the rest applies": embedding options with a func member
// failed the call (the member was read as a wrong-typed value). The member is
// left out; a taskType / outputDimensionality beside it still applies.
func TestR116verifydroppedEmbeddingOptionsFuncMemberIsOmitted(t *testing.T) {
	for _, key := range []string{"taskType", "outputDimensionality", "content", "unknown"} {
		rec := r116sweepdropped2Server()
		p := New(Config{APIKey: "k", BaseURL: rec.srv.URL})
		m, err := p.EmbeddingModel("gemini-embedding-001")
		if err != nil {
			t.Fatal(err)
		}
		po := map[string]interface{}{"taskType": "CLASSIFICATION", key: func() {}}
		if key == "taskType" {
			po = map[string]interface{}{"outputDimensionality": 8, key: func() {}}
		}
		_, err = m.DoEmbed(context.Background(), "hi", &provider.EmbedModelOptions{ProviderOptions: map[string]interface{}{"google": po}})
		rec.srv.Close()
		if rec.n() != 1 {
			t.Errorf("%s: err=%v requests=%d, want the request to be sent", key, err, rec.n())
			continue
		}
		want := `"taskType":"CLASSIFICATION"`
		if key == "taskType" {
			want = `"outputDimensionality":8`
		}
		if !strings.Contains(rec.bodies[0], want) || strings.Contains(rec.bodies[0], "func") {
			t.Errorf("%s: body %s lacks %s", key, rec.bodies[0], want)
		}
	}
}
