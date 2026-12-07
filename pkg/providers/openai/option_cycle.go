package openai

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

// checkOptionCycle fails a call whose provider options hold a reference cycle
// under one of keys (the keys the model reads) or under the options key of the
// host provider built on this one (Config.OptionsName). A cyclic member must
// end the call before any request: the option readers would skip it and send
// the request without it.
func (p *Provider) checkOptionCycle(providerOptions map[string]interface{}, keys ...string) error {
	for _, k := range keys {
		if err := providerutils.CheckOptionCycle(k, providerOptions[k]); err != nil {
			return err
		}
	}
	n := p.config.OptionsName
	if n == "" {
		n = p.config.Name
	}
	if n != "" && n != "openai" {
		for _, k := range keys {
			if k == n {
				return nil
			}
		}
		return providerutils.CheckOptionCycle(n, providerOptions[n])
	}
	return nil
}
