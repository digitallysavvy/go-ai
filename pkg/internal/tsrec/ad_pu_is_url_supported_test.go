package tsrec

import "github.com/digitallysavvy/go-ai/pkg/providerutils"

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "provider-utils", TestFile: "src/is-url-supported.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		// isUrlSupported({mediaType, url, supportedUrls}) -> boolean
		"isUrlSupported": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("isUrlSupported", arg(args, 0))
			}
			mt, _ := o["mediaType"].(string)
			url, _ := o["url"].(string)
			pats := map[string][]string{}
			su, _ := o["supportedUrls"].(map[string]interface{})
			for k, l := range su {
				items, _ := l.([]interface{})
				for _, it := range items {
					switch r := it.(type) {
					case *RegexVal:
						pats[k] = append(pats[k], jsRegexSource(*r))
					case string:
						pats[k] = append(pats[k], r)
					}
				}
				if len(items) == 0 {
					pats[k] = nil
				}
			}
			return providerutils.MatchesSupportedURL(providerutils.CompileSupportedURLPatterns(pats), mt, url), nil
		},
	}}})
}
