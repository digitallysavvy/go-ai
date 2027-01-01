package providerutils_test

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// A shared-value ladder inside provider options reaches the option readers'
// entry points (parse and validate, normalize, encodability check) and each
// returns in bounded time: with an error or with a result.
func TestR116verifyrevredactOptionEntryPointsBoundedOnLadders(t *testing.T) {
	limit := 40 * time.Second
	for _, l := range adversarial.Ladders {
		if raceBuild && l.Name != "slice" {
			continue // about 2 s of reflection work per walk: one shape under -race
		}
		ladder := l.Build(40)
		po := map[string]interface{}{"p": map[string]interface{}{"x": ladder, "n": 3}}
		entries := map[string]func(){
			"ParseProviderOptions": func() {
				_, _ = providerutils.ParseProviderOptions("p", po, providerutils.OptionSchema{"n": providerutils.OptNumber})
			},
			"NormalizeOptionsJSON":          func() { _ = providerutils.NormalizeOptionsJSON(po) },
			"CheckProviderOptionsEncodable": func() { _ = providerutils.CheckProviderOptionsEncodable(po, "p") },
			"CheckOptionCycle":              func() { _ = providerutils.CheckOptionCycle("p", po["p"]) },
		}
		for name, f := range entries {
			f := f
			t.Run(l.Name+"/"+name, func(t *testing.T) {
				done := make(chan struct{})
				go func() { defer close(done); f() }()
				select {
				case <-done:
				case <-time.After(limit):
					t.Errorf("not finished in %v (exponential walk)", limit)
					<-done // the late walk does not run on beside the next subtests
				}
			})
		}
	}
}
