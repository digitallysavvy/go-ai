package langchain

import (
	"context"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var r116lcbTable = cbcell.Table{
	"LangSmithDeploymentTransportOptions": {Zero: LangSmithDeploymentTransportOptions{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		o := LangSmithDeploymentTransportOptions{URL: "http://127.0.0.1:1"}
		plug(&o)
		tr := NewLangSmithDeploymentTransport(o)
		chunks, errs := tr.SendMessagesWithCallbacks(context.Background(), []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}, nil)
		for range chunks {
		}
		return fmt.Sprint("returned, err=", <-errs)
	}},
}

func TestR116Sweep2bLangchainTransportCellChild(t *testing.T) { cbcell.Child(t, r116lcbTable) }
func TestR116Sweep2bLangchainTransportCells(t *testing.T) {
	cbcell.Parent(t, r116lcbTable, "TestR116Sweep2bLangchainTransportCellChild")
}
func TestR116Sweep2bLangchainCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116lcbTable, map[string]string{
		"StreamCallbacks": "TestR116Sweep2bLangchainCallbackPanic (reflection over every field)",
	})
}
