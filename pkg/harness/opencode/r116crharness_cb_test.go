package opencode

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
)

// No exported struct of this package has a func-typed exported field (the
// lint sees through named func types of the package and *Func / *Callback
// names); a new one needs a cell here. opencode's Settings.MintBridgeToken is
// a harness.MintBridgeTokenCallback that is never called
// (TestR116opencodefsmMintBridgeTokenIsNeverCalled).
func TestR116crharnessCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", cbcell.Table{}, map[string]string{})
}
