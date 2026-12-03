package gateway

import (
	"context"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

var r116gwcbTable = cbcell.Table{
	"VercelOIDCTokenOptions": {Zero: VercelOIDCTokenOptions{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		o := VercelOIDCTokenOptions{ProjectID: "prj", TeamID: "team"}
		plug(&o)
		_, err := VercelOIDCTokenFunc(o)(context.Background())
		return fmt.Sprint("returned, err=", err)
	}},
}

func TestR116Sweep2bGatewayCallbackCellChild(t *testing.T) { cbcell.Child(t, r116gwcbTable) }
func TestR116Sweep2bGatewayCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116gwcbTable, "TestR116Sweep2bGatewayCallbackCellChild")
}
func TestR116Sweep2bGatewayCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116gwcbTable, map[string]string{
		"Config": "TestR116Sweep2bGatewayMetadataPanic (reflection over every field)",
	})
}
