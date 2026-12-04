package providers_test

// Round 117, providers slice, item 2: provider options below the first level
// at the message / part / tool-call positions. For each recorded option (the
// positions of r116dropped_positions.tsv) a valid value is mutated at every
// node (wrong kinds, an emptied container, an unknown key) and sent. A mutant
// that is not null / empty and whose request equals the request without the
// option at all, with no error, was silently dropped.
// R117_NESTED_TSV=<file> writes the rows.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

type r117nsCase struct {
	dir, key string
	v0       interface{}
	only     string // comma list of position names ("" = all)
}

func TestR117providersNestedMessageOptions(t *testing.T) {
	if testing.Short() {
		t.Skip("runs providers")
	}
	cases := []r117nsCase{
		{"anthropic", "cacheControl", o("type", "ephemeral", "ttl", "1h"), ""},
		{"anthropic", "citations", o("enabled", true), "file-part-options"},
		{"anthropic", "title", "titlezz", "file-part-options"},
		{"anthropic", "context", "contextzz", "file-part-options"},
		{"anthropic", "cacheControl", o("type", "ephemeral", "ttl", "1h"), "toolcall-tool-metadata"},
		{"alibaba", "cacheControl", o("type", "ephemeral"), ""},
		{"bedrock", "cachePoint", o("type", "default", "ttl", "1h"), ""},
		{"openai", "promptCacheBreakpoint", o("type", "ephemeral"), "text-part-options,file-part-options,assistant-text-options"},
		{"openai", "name", "nmzz", "msg-options"},
		{"openai", "detail", "low", "image-part-options"},
		{"azure", "detail", "low", "image-part-options"},
		{"google", "thoughtSignature", "sigzz", "assistant-text-options"},
		{"xai", "itemId", "itemzz", "assistant-text-options"},
		{"openresponses", "itemId", "itemzz", "assistant-text-options"},
	}
	positions := map[string]r116sweepPos{}
	for _, p := range r116sweepPositions() {
		positions[p.name] = p
	}
	var rows []string
	checked := 0
	rigs := map[string]*r116rig{}
	defer func() {
		for _, r := range rigs {
			r.stop()
		}
	}()
	for _, cs := range cases {
		rig := rigs[cs.dir]
		if rig == nil {
			var err error
			if rig, err = r116newRig(cs.dir); err != nil {
				t.Fatalf("%s: %v", cs.dir, err)
			}
			rigs[cs.dir] = rig
		}
		names := []string{"msg-options", "text-part-options", "image-part-options", "file-part-options", "toolcall-provider-metadata", "assistant-text-options"}
		if cs.only != "" {
			names = strings.Split(cs.only, ",")
		}
		for _, pn := range names {
			pos := positions[pn]
			run := func(v interface{}, absent bool) r111prov2Out {
				c := &r111prov2Call{}
				if absent {
					pos.apply(cs.dir, "zzAbsent", "x", c)
				} else {
					pos.apply(cs.dir, cs.key, v, c)
				}
				return rig.run("language", "generate", c)
			}
			base := run(nil, true)
			valid := run(cs.v0, false)
			if base.reqs == 0 || valid.reqs == 0 || valid.bodies == base.bodies {
				continue // the position does not reach a request or the option has no effect here
			}
			for _, mu := range r117rsMutants(cs.v0) {
				if strings.HasSuffix(mu.path, "=>null") || strings.HasSuffix(mu.path, "=>emptyobj") || strings.HasSuffix(mu.path, "+unknownKey") {
					continue
				}
				checked++
				o := run(mu.val, false)
				switch {
				case o.err != nil && o.reqs == 0:
				case o.reqs > 0 && o.bodies == base.bodies && r117nsAccepted(cs.dir, cs.key, mu.path) == "":
					rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s\tdropped entirely", cs.dir, pn, cs.key, mu.path))
				}
			}
		}
	}
	sort.Strings(rows)
	if outp := os.Getenv("R117_NESTED_TSV"); outp != "" {
		_ = os.WriteFile(outp, []byte(strings.Join(rows, "\n")+"\n"), 0o644)
	}
	t.Logf("%d mutants checked, %d rows", checked, len(rows))
	if len(rows) > 0 {
		t.Errorf("%d rows; first: %s", len(rows), rows[0])
	}
}

// r117nsAccepted names the mutants that are not defects.
func r117nsAccepted(dir, key, path string) string {
	switch {
	case (key == "cacheControl" || key == "cachePoint" || key == "context" || key == "title") && path == "$=>emptystr":
		return "TS getCacheControl treats a falsy value as no cache control"
	case dir == "xai" && key == "itemId":
		return "TS convert-to-xai-responses-input: typeof itemId === 'string' ? itemId : undefined"
	case key == "detail" && (dir == "openai" || dir == "azure"):
		return "CR r117-providers-to-integrator item 1: providerutils/prompt reads imageDetail / detail only as a string (TS forwards any value)"
	}
	return ""
}
