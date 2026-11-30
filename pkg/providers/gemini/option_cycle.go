package gemini

import (
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// checkOptionCycles fails a call whose provider options hold a reference cycle
// under a key this model reads (ProviderOptionsKeys) or, for Vertex, under its
// own name. It runs before any option parsing or request: the option readers
// would otherwise skip a cyclic member and send the request without it.
func (m *LanguageModel) checkOptionCycles(opts *provider.GenerateOptions) error {
	if opts == nil || len(opts.ProviderOptions) == 0 {
		return nil
	}
	for _, key := range m.cfg.ProviderOptionsKeys {
		if err := providerutils.CheckOptionCycle(key, opts.ProviderOptions[key]); err != nil {
			return err
		}
	}
	if m.cfg.IsVertex {
		return providerutils.CheckOptionCycle("googlevertex", opts.ProviderOptions["googlevertex"])
	}
	return nil
}
