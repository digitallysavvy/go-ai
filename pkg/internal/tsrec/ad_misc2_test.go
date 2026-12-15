package tsrec

import (
	"sort"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

func init() {
	pureFiles = append(pureFiles,
		// resolveFullMediaType({ part }): the Go entry point takes the media
		// type, the inline bytes and whether the data is inline.
		pureFile{Pkg: "provider-utils", TestFile: "src/resolve-full-media-type.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"resolveFullMediaType": func(args []interface{}) (interface{}, error) {
				o, ok := arg(args, 0).(map[string]interface{})
				if !ok {
					return nil, argErr("resolveFullMediaType", arg(args, 0))
				}
				if err := onlyKeys(o, "part"); err != nil {
					return nil, err
				}
				part, _ := o["part"].(map[string]interface{})
				mt, _ := part["mediaType"].(string)
				data, _ := part["data"].(map[string]interface{})
				var b []byte
				inline := false
				if data["type"] == "data" {
					inline = true
					switch d := data["data"].(type) {
					case []byte:
						b = d
					case string:
						if dec, err := types.DecodeFileDataString(d); err == nil {
							b = dec
						} else {
							b = []byte(d)
						}
					default:
						return nil, untranslatable("inline data of type %T", d)
					}
				}
				r, err := prompt.ResolveFullMediaType(mt, b, inline)
				if err != nil {
					return nil, err
				}
				return r, nil
			},
		}}},
		// filterActiveTools({ tools, activeTools }): Go filters a slice of
		// named tools; the result is the kept tools as the TS record keyed
		// by name (each value is the recorded tool of that name).
		pureFile{Pkg: "ai", TestFile: "src/generate-text/filter-active-tools.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"filterActiveTools": func(args []interface{}) (interface{}, error) {
				o, ok := arg(args, 0).(map[string]interface{})
				if !ok {
					return nil, argErr("filterActiveTools", arg(args, 0))
				}
				if err := onlyKeys(o, "tools", "activeTools"); err != nil {
					return nil, err
				}
				var tools []types.Tool
				rec, hasTools := o["tools"].(map[string]interface{})
				names := make([]string, 0, len(rec))
				for n := range rec {
					names = append(names, n)
				}
				sort.Strings(names)
				if hasTools {
					tools = []types.Tool{}
					for _, n := range names {
						tools = append(tools, types.Tool{Name: n})
					}
				}
				var active []string
				if a, ok := o["activeTools"].([]interface{}); ok {
					active = []string{}
					for _, e := range a {
						s, _ := e.(string)
						active = append(active, s)
					}
				}
				out := ai.FilterActiveTools(tools, active)
				if out == nil {
					return Undefined{}, nil
				}
				res := map[string]interface{}{}
				for _, t := range out {
					res[t.Name] = rec[t.Name]
				}
				return res, nil
			},
		}}},
	)
}
