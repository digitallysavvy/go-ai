package providers_test

import (
	"math"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// r116vKeys lists, per provider directory, the providerOptions keys its readers
// accept (documented key and aliases), beside the directory name.
var r116vKeys = map[string][]string{
	"fishaudio": {"fishAudio", "fishaudio"}, "bedrock": {"amazonBedrock", "bedrock"}, "googlevertex": {"googleVertex", "vertex", "google", "googlevertex"},
	"moonshot": {"moonshotai", "moonshot"}, "together": {"togetherai", "together"}, "bfl": {"blackForestLabs", "bfl"}, "typesafeai": {"typesafe", "typesafeai"},
	"openresponses": {"openResponses", "open-responses", "openai"}, "azure": {"azure", "openai"}, "gemini": {"googlevertex", "google"}, "anthropicaws": {"anthropic"},
	"vercel": {"vercel", "gateway"}, "huggingface": {"huggingface"}, "zai": {"zai"}, "xai": {"xai"},
}

// r116vCandidates are single provider options the readers of some provider read;
// a value of the wrong type for a provider fails validation in both calls and is
// then not informative.
var r116vCandidates = []struct {
	k string
	v interface{}
}{
	{"language", "fr"}, {"languageCode", "fr"}, {"user", "u-r116"}, {"seed", 7}, {"temperature", 0.3}, {"topP", 0.4}, {"voice", "v-r116"}, {"speed", 1.5},
	{"format", "mp3"}, {"instructions", "ins-r116"}, {"prompt", "pr-r116"}, {"metadata", map[string]interface{}{"a": "b-r116"}}, {"store", true},
	{"reasoningEffort", "low"}, {"quality", "low"}, {"style", "s-r116"}, {"size", "512x512"}, {"steps", 2}, {"width", 512}, {"height", 512},
	{"aspectRatio", "1:1"}, {"diarize", true}, {"keywords", []interface{}{"kw-r116"}}, {"dimensions", 8}, {"truncate", "END"}, {"inputType", "query"},
	{"encodingFormat", "float"}, {"maxTokens", 33}, {"topK", 5}, {"stop", []interface{}{"stp-r116"}}, {"parallelToolCalls", false}, {"serviceTier", "auto"},
	{"promptCacheKey", "pck-r116"}, {"safetyIdentifier", "sid-r116"}, {"truncation", "auto"}, {"include", []interface{}{"inc-r116"}}, {"negativePrompt", "np-r116"},
	{"outputFormat", "png"}, {"guidanceScale", 2.5}, {"numInferenceSteps", 3}, {"model", "m-r116"}, {"timestampGranularities", []interface{}{"word"}},
	{"responseFormat", "json"}, {"punctuate", true}, {"smartFormat", true}, {"sampleRate", 16000}, {"stability", 0.5}, {"similarityBoost", 0.5},
	{"labels", map[string]interface{}{"lbl": "lv-r116"}}, {"thinking", map[string]interface{}{"type": "enabled", "budgetTokens": 2000}}, {"cacheControl", map[string]interface{}{"type": "ephemeral"}},
	{"returnDocuments", true}, {"outputDimensionality", 8}, {"taskType", "RETRIEVAL_QUERY"}, {"title", "t-r116"}, {"maxTokensPerDoc", 9}, {"priority", 3}, {"rankFields", []interface{}{"a-r116"}},
	{"description", "d-r116"}, {"samples", 2}, {"cfg_scale", 0.5}, {"encoding", "linear16"}, {"container", "wav"}, {"tag", "tag-r116"}, {"model_id", "mid-r116"}, {"userId", "uid-r116"},
	{"waitForCompletion", false}, {"callback", "cb-r116"}, {"webhook", "wh-r116"}, {"numSpeakers", 2}, {"vocabulary", []interface{}{"voc-r116"}}, {"stream", false}, {"input", "in-r116"}, {"topN", 1}, {"maxChunksPerDoc", 2}, {"duration", 5}, {"resolution", "720p"}, {"fps", 24}, {"mode", "std"}, {"cfgScale", 0.5},
}

var r116vBoundary = regexp.MustCompile(`--[0-9a-f]{20,}(--)?|boundary=[0-9a-f]+`)

func r116vBody(o confOut) (string, bool) {
	if len(o.reqs) == 0 {
		return "", false
	}
	var b strings.Builder
	for _, r := range o.reqs {
		b.WriteString(r.Method + " " + r.URI + "\n" + string(r.Body) + "\n")
	}
	return r116vBoundary.ReplaceAllString(b.String(), "B"), true
}

// A NaN member next to a valid option must never make the call go out without
// that valid option: the call fails with zero requests, or the valid option is
// still in the request. Differential over every provider, model kind and
// candidate option: A = {k: v}, B = {k: v, zz: NaN}; the option has an effect
// when A differs from the call without options; a drop is B equal to the call
// without options.
func TestR116verifyrevredactNaNSiblingNeverDropsOption(t *testing.T) {
	var table []string
	var drops []string
	dirs := make([]string, 0, len(confProviderCtors))
	for d := range confProviderCtors {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	only := map[string]bool{}
	for _, d := range strings.Split(os.Getenv("R116V_DIRS"), ",") {
		if d != "" {
			only[d] = true
		}
	}
	if len(only) == 0 && os.Getenv("R116V_SWEEP") == "" {
		// The default run covers the providers whose readers were fixed in
		// round 116; R116V_SWEEP=1 runs every provider (about 5 minutes).
		for _, d := range []string{"fishaudio", "cartesia", "revai", "xai", "openai", "prodia", "openresponses", "gladia", "assemblyai", "deepgram"} {
			only[d] = true
		}
	}
	for _, dir := range dirs {
		if len(only) > 0 && !only[dir] {
			continue
		}
		cells, err := confCells(dir)
		if err != nil {
			continue
		}
		keys := append([]string{dir}, r116vKeys[dir]...)
		seen := map[string]bool{}
		for _, cell := range cells {
			if cell.Variant.axis != "C-options" || cell.Variant.name != "absent" {
				continue
			}
			id := cell.Kind + "/" + cell.Method
			if seen[id] {
				continue
			}
			seen[id] = true
			var baseBody string
			var baseSent bool
			for try := 0; try < 3 && !baseSent; try++ {
				baseBody, baseSent = r116vBody(confExecute(dir, cell, confCall{kind: cell.Kind, method: cell.Method}))
			}
			if !baseSent {
				table = append(table, dir+"\t"+id+"\tno request without options (skipped)")
				continue
			}
			effective := map[string]bool{}
			dropped := map[string]bool{}
			nanErr, nanSent := 0, 0
			for _, key := range keys {
				for _, c := range r116vCandidates {
					a := confExecute(dir, cell, confCall{kind: cell.Kind, method: cell.Method, po: map[string]interface{}{key: map[string]interface{}{c.k: c.v}}})
					aBody, aSent := r116vBody(a)
					if !aSent || aBody == baseBody {
						continue
					}
					effective[key+"."+c.k] = true
					b := confExecute(dir, cell, confCall{kind: cell.Kind, method: cell.Method, po: map[string]interface{}{key: map[string]interface{}{c.k: c.v, "zzNaN": math.NaN()}}})
					bBody, bSent := r116vBody(b)
					if !bSent {
						nanErr++
						continue
					}
					nanSent++
					if bBody == baseBody {
						dropped[key+"."+c.k] = true
					}
				}
			}
			verdict := "ok"
			if len(effective) == 0 {
				verdict = "no probe option had an effect (not informative)"
			}
			if len(dropped) > 0 {
				var ds []string
				for k := range dropped {
					ds = append(ds, k)
				}
				sort.Strings(ds)
				verdict = "DROP " + strings.Join(ds, ",")
				drops = append(drops, dir+"/"+id+": "+verdict)
			}
			table = append(table, dir+"\t"+id+"\t"+verdict+"\teffective="+itoa3(len(effective))+" failedWithNaN="+itoa3(nanErr)+" keptWithNaN="+itoa3(nanSent))
		}
	}
	if p := os.Getenv("R116V_TABLE"); p != "" {
		_ = os.WriteFile(p, []byte(strings.Join(table, "\n")+"\n"), 0o644)
	}
	for _, d := range drops {
		t.Errorf("option dropped beside a NaN member: %s", d)
	}
}

func itoa3(n int) string {
	return strings.TrimSpace(strings.Repeat(" ", 0) + string(rune('0'+n/100%10)) + string(rune('0'+n/10%10)) + string(rune('0'+n%10)))
}
