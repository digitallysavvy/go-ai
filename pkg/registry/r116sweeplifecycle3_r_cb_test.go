package registry

import (
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r116sl3cbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

var r116sl3cbTable = cbcell.Table{
	// FilesFactory / SkillsFactory run synchronously inside Registry.Files /
	// Skills (and the provider's own Files()/Skills()) on the caller's
	// goroutine, outside the registry lock: a panic reaches the caller and the
	// registry stays usable.
	"CustomProviderOptions": {Zero: CustomProviderOptions{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116sl3cbCatch(func() string {
			opts := CustomProviderOptions{Name: "c", FilesFactory: func() provider.FilesAPI { return nil }, SkillsFactory: func() provider.SkillsAPI { return nil }}
			plug(&opts)
			r := NewRegistry()
			r.RegisterProvider("c", NewCustomProvider(opts))
			first := r116sl3cbCatch(func() string { _, err := r.Files("c"); return fmt.Sprint("files err=", err) })
			second := r116sl3cbCatch(func() string { _, err := r.Skills("c"); return fmt.Sprint("skills err=", err) })
			// the registry (its lock) is still usable after the panic
			r.RegisterAlias("a", "c:m")
			return first + " | " + second
		})
	}},
	// ToolEntry.Factory is stored and handed back (cloned) by Lookup/ListTools;
	// the registry never calls it, the caller does.
	"ToolEntry": {Zero: ToolEntry{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116sl3cbCatch(func() string {
			e := ToolEntry{Name: "t", Factory: func() types.Tool { return types.Tool{} }}
			plug(&e)
			r := NewRegistry()
			if err := r.RegisterTool(e); err != nil {
				return "error: " + err.Error()
			}
			got, err := r.LookupTool("t")
			_ = r.ListTools()
			if err != nil {
				return "error: " + err.Error()
			}
			// the caller calls it: the panic reaches the caller, not a registry goroutine
			return r116sl3cbCatch(func() string { got.Factory(); return "factory returned" })
		})
	}},
}

func TestR116SweepLifecycle3RegistryCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3cbTable) }
func TestR116SweepLifecycle3RegistryCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3cbTable, "TestR116SweepLifecycle3RegistryCallbackCellChild")
}
func TestR116SweepLifecycle3RegistryCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3cbTable, map[string]string{})
}
