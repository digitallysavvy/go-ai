package providerutils

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118 caller sweep: ExtractionLanguageModel runs one call of the
// caller's LanguageModel per field group on goroutines of its own. A fault of
// the model's DoGenerate is the DoExtract error, the siblings are cancelled,
// nothing is left running.
func TestR118callersweepExtractionGroupCells(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range faultcell.Faults {
		for _, which := range []string{"first-group", "every-group"} {
			f, which := f, which
			cells = append(cells, faultcell.Cell{Name: "extraction/" + which + "/" + f.Name, Run: func(t *testing.T) {
				fields, order := portcarryMany()
				o := portcarryOptions()
				o.Fields, o.FieldOrder = fields, order
				var calls atomic.Int32
				s := portcarryNew(t, portcarryInt(16), func(ctx context.Context, g *provider.GenerateOptions) (*types.GenerateResult, error) {
					if n := calls.Add(1); which == "every-group" || n == 1 {
						f.Fire()
					}
					return portcarryRespond(g), nil
				})
				var err error
				faultcell.Within(t, "DoExtract", func() { _, err = s.model.DoExtract(context.Background(), o) })
				if err == nil || !faultcell.IsFaultText(err.Error()) {
					t.Fatalf("DoExtract error = %v, want the fault", err)
				}
			}})
		}
	}
	faultcell.RunAll(t, cells)
}

// The caller's credential function runs on a goroutine of its own
// (callCredentialFunc): every fault is a LoadAPIKeyError.
func TestR118callersweepCredentialFuncFaults(t *testing.T) {
	var cells []faultcell.Cell
	for _, f := range faultcell.Faults {
		f := f
		cells = append(cells, faultcell.Cell{Name: "credential/" + f.Name, Run: func(t *testing.T) {
			var err error
			faultcell.Within(t, "ResolveAPIKey", func() {
				_, err = ResolveAPIKey(context.Background(), ResolveAPIKeyOptions{
					Description: "X",
					APIKeyFunc:  func(context.Context) (string, error) { f.Fire(); return "k", nil },
				})
			})
			if err == nil {
				t.Fatal("no error")
			}
		}})
	}
	faultcell.RunAll(t, cells)
}
