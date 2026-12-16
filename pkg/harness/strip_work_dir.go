package harness

import (
	"encoding/json"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// StripWorkDir removes the session working-directory prefix from path-bearing
// fields of a stream part, returning a new part for display to consumers.
//
// Harness adapters run the agent in a per-session working directory that is a
// subdirectory of the sandbox root, and the adapter's tools use absolute
// paths so they resolve against the root regardless of where the runtime
// process operates. The absolute paths are correct but noisy in a UI, so this
// strips the prefix for the consumer-facing projection only. Mirrors TS
// `stripWorkDir` (internal/strip-work-dir.ts).
//
// Boundary-aware prefix replacement (rather than rewriting known path fields)
// is used deliberately: ToolResultPart.Result is free-form text — command
// stdout, grep output — where paths can appear anywhere and field-aware
// rewriting is impossible.
func StripWorkDir(part StreamPart, sessionWorkDir string) StreamPart {
	if sessionWorkDir == "" || part == nil {
		return part
	}

	switch p := part.(type) {
	case *ToolInputDeltaPart:
		cp := *p
		cp.Delta = stripString(p.Delta, sessionWorkDir)
		return &cp
	case *ToolCallPart:
		cp := *p
		cp.Input = stripString(p.Input, sessionWorkDir)
		return &cp
	case *ToolResultPart:
		cp := *p
		cp.Result = stripDeep(p.Result, sessionWorkDir)
		return &cp
	case *FileChangePart:
		cp := *p
		cp.Path = stripString(p.Path, sessionWorkDir)
		return &cp
	default:
		return part
	}
}

// stripString replaces occurrences of the working directory in value. A
// reference to the directory followed by a path separator becomes
// workspace-relative (`/work/dir/src/a.ts` -> `src/a.ts`); a bare reference to
// the directory itself becomes `.`.
func stripString(value, workDir string) string {
	out, _ := stripStreamingStringWithPending(value, workDir, true, "", false)
	return out
}

// stripDeep recursively strips workDir from every string nested in an
// arbitrary JSON-like value (as produced by encoding/json.Unmarshal into
// interface{}: map[string]interface{}, []interface{}, string, and other
// scalar leaves left unchanged).
//
// A host tool's output reaches it as the caller built it, so a map or slice
// that contains itself (or is nested past cycleguard.MaxDepth) is kept as the
// caller's own value at that point: the copy ends there instead of recursing
// until the stack overflows, and the part's encoding reports the cycle.
func stripDeep(value interface{}, workDir string) interface{} {
	return stripDeepPath(value, workDir, cycleguard.New())
}

// stripDeepPath is stripDeepMemo with a memo of its own.
func stripDeepPath(value interface{}, workDir string, path *cycleguard.Path) interface{} {
	return stripDeepMemo(value, workDir, path, map[cycleguard.Ref]interface{}{})
}

// stripDeepMemo copies value with every string stripped. memo holds the copy
// of every container already finished, so a container the value reaches along
// several paths (a Go-built DAG) is copied once and the copy keeps the
// sharing: the work is linear in the distinct containers, not in the paths.
func stripDeepMemo(value interface{}, workDir string, path *cycleguard.Path, memo map[cycleguard.Ref]interface{}) interface{} {
	id, shareable := cycleguard.RefOf(value)
	if shareable {
		if done, ok := memo[id]; ok {
			return done
		}
	}
	ref, err := path.Enter(value)
	if err != nil {
		return value
	}
	defer path.Leave(ref)
	switch v := value.(type) {
	case string:
		return stripString(v, workDir)
	case []interface{}:
		out := make([]interface{}, len(v))
		for i, item := range v {
			out[i] = stripDeepMemo(item, workDir, path, memo)
		}
		if shareable {
			memo[id] = out
		}
		return out
	case map[string]interface{}:
		out := make(map[string]interface{}, len(v))
		for k, val := range v {
			out[k] = stripDeepMemo(val, workDir, path, memo)
		}
		if shareable {
			memo[id] = out
		}
		return out
	case json.RawMessage:
		var decoded interface{}
		if err := json.Unmarshal(v, &decoded); err != nil {
			return v
		}
		return stripDeepMemo(decoded, workDir, path, memo)
	default:
		return value
	}
}

// stripParsedToolInputWorkDir strips the session working-directory prefix
// from every string nested in an already-parsed tool-call input value
// (map[string]interface{}/[]interface{}/string, as produced by
// encoding/json.Unmarshal), returning a copy for consumer display. Mirrors TS
// `stripParsedToolInputWorkDir`: the input may come from a user's own repair
// function or an object a tool mutates in place, so like TS it copes with
// cycles, shared references and any depth. A container the value reaches more
// than once is copied once and the copy keeps the sharing (a cycle becomes a
// cycle of copies); the caller's value is never modified. The walk keeps its
// own work list instead of recursing, so depth costs heap, not stack.
func stripParsedToolInputWorkDir(value interface{}, sessionWorkDir string) interface{} {
	if sessionWorkDir == "" {
		return value
	}
	type pending struct{ src, dst interface{} }
	// A map or slice is one container by address and length; empty ones carry
	// no references, so they are copied without being tracked.
	type containerID struct {
		ptr   uintptr
		n     int
		slice bool
	}
	copies := map[containerID]interface{}{}
	var work []pending
	// convert returns the stripped copy of v. A map or slice is returned empty
	// and filled from the work list, so a container met again (a cycle or a
	// shared reference) is the same copy.
	convert := func(v interface{}) interface{} {
		switch x := v.(type) {
		case string:
			return stripString(x, sessionWorkDir)
		case []interface{}:
			id, tracked := containerID{reflect.ValueOf(x).Pointer(), len(x), true}, len(x) > 0
			if tracked {
				if done, ok := copies[id]; ok {
					return done
				}
			}
			out := make([]interface{}, len(x))
			if tracked {
				copies[id] = out
			}
			work = append(work, pending{x, out})
			return out
		case map[string]interface{}:
			id, tracked := containerID{reflect.ValueOf(x).Pointer(), len(x), false}, len(x) > 0
			if tracked {
				if done, ok := copies[id]; ok {
					return done
				}
			}
			out := make(map[string]interface{}, len(x))
			if tracked {
				copies[id] = out
			}
			work = append(work, pending{x, out})
			return out
		default:
			return v
		}
	}
	root := convert(value)
	for len(work) > 0 {
		next := work[len(work)-1]
		work = work[:len(work)-1]
		switch src := next.src.(type) {
		case []interface{}:
			dst := next.dst.([]interface{})
			for i, item := range src {
				dst[i] = convert(item)
			}
		case map[string]interface{}:
			dst := next.dst.(map[string]interface{})
			for k, item := range src {
				dst[k] = convert(item)
			}
		}
	}
	return root
}

// toolInputWorkDirStripper strips the working directory from a streaming
// sequence of tool-input-start/delta/end parts, buffering a delta's trailing
// bytes when they might be a partial match of workDir until either more
// input arrives or the block ends. Mirrors TS
// `createToolInputWorkDirStripper`.
type toolInputWorkDirStripper struct {
	sessionWorkDir string
	state          map[string]*toolInputStripState
}

type toolInputStripState struct {
	pending            string
	precedingCharacter string
	havePrecedingChar  bool
}

// NewToolInputWorkDirStripper returns a stateful stripper for one turn's
// tool-input-start/delta/end parts.
func NewToolInputWorkDirStripper(sessionWorkDir string) func(part StreamPart) []StreamPart {
	s := &toolInputWorkDirStripper{sessionWorkDir: sessionWorkDir, state: map[string]*toolInputStripState{}}
	return s.strip
}

func (s *toolInputWorkDirStripper) strip(part StreamPart) []StreamPart {
	if s.sessionWorkDir == "" {
		return []StreamPart{part}
	}

	switch p := part.(type) {
	case *ToolInputStartPart:
		s.state[p.ID] = &toolInputStripState{}
		return []StreamPart{part}

	case *ToolInputDeltaPart:
		st := s.state[p.ID]
		if st == nil {
			st = &toolInputStripState{}
			s.state[p.ID] = st
		}
		value := st.pending + p.Delta
		var preceding string
		havePreceding := st.havePrecedingChar
		if havePreceding {
			preceding = st.precedingCharacter
		}
		output, pending := stripStreamingStringWithPending(value, s.sessionWorkDir, false, preceding, havePreceding)
		pendingStart := len(value) - len(pending)
		if len(pending) > 0 {
			if pendingStart > 0 {
				st.precedingCharacter = lastRuneString(value[:pendingStart])
				st.havePrecedingChar = true
			}
			// else: keep the previous preceding character (nothing consumed
			// yet from this delta).
		} else if len(value) > 0 {
			st.precedingCharacter = lastRuneString(value)
			st.havePrecedingChar = true
		}
		st.pending = pending
		if len(output) == 0 {
			return nil
		}
		cp := *p
		cp.Delta = output
		return []StreamPart{&cp}

	case *ToolInputEndPart:
		st := s.state[p.ID]
		delete(s.state, p.ID)
		if st == nil || st.pending == "" {
			return []StreamPart{part}
		}
		output := stripString(st.pending, s.sessionWorkDir)
		if output == "" {
			return []StreamPart{part}
		}
		return []StreamPart{&ToolInputDeltaPart{ID: p.ID, Delta: output}, part}

	default:
		return []StreamPart{part}
	}
}

// stripStreamingStringWithPending incrementally strips workDir occurrences
// from value. When final is false, a trailing fragment that might still
// become a match once more input arrives is held back in the returned
// pending string instead of being emitted.
func stripStreamingStringWithPending(value, workDir string, final bool, precedingCharacter string, havePrecedingCharacter bool) (output string, pending string) {
	remaining := value
	characterBeforeRemaining := precedingCharacter
	haveChar := havePrecedingCharacter

	for len(remaining) > 0 {
		matchIndex := indexOf(remaining, workDir)
		if matchIndex >= 0 {
			followingIndex := matchIndex + len(workDir)
			hasBoundary := isPathBoundary(remaining, matchIndex, characterBeforeRemaining, haveChar)

			if hasBoundary && followingIndex == len(remaining) && !final {
				return output + remaining[:matchIndex], remaining[matchIndex:]
			}

			isPath := hasBoundary && (followingIndex == len(remaining) ||
				remaining[followingIndex] == '/' ||
				isPathTerminatorByte(remaining, followingIndex))

			if !isPath {
				output += remaining[:followingIndex]
				if followingIndex > 0 {
					characterBeforeRemaining = lastRuneString(remaining[:followingIndex])
					haveChar = true
				}
				remaining = remaining[followingIndex:]
			} else if followingIndex < len(remaining) && remaining[followingIndex] == '/' {
				output += remaining[:matchIndex]
				characterBeforeRemaining = "/"
				haveChar = true
				remaining = remaining[followingIndex+1:]
			} else {
				output += remaining[:matchIndex] + "."
				remaining = remaining[followingIndex:]
				haveChar = false
			}
			continue
		}

		if final {
			return output + remaining, ""
		}

		pendingLength := len(remaining)
		if pendingLength > len(workDir)-1 {
			pendingLength = len(workDir) - 1
		}
		for pendingLength > 0 {
			suffix := remaining[len(remaining)-pendingLength:]
			if hasPrefix(workDir, suffix) && isPathBoundary(remaining, len(remaining)-pendingLength, characterBeforeRemaining, haveChar) {
				break
			}
			pendingLength--
		}
		outputLength := len(remaining) - pendingLength
		return output + remaining[:outputLength], remaining[outputLength:]
	}

	return output, ""
}

func indexOf(s, substr string) int {
	if substr == "" {
		return -1
	}
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

// isJSSpace reports whether r matches the JavaScript regex class `\s`, which
// (unlike Go's ASCII-only `\s`) includes the vertical tab, no-break space,
// the Unicode space separators, the line/paragraph separators and the BOM:
// the same set String.prototype.trim strips.
func isJSSpace(r rune) bool { return providerutils.IsJSWhiteSpace(r) }

func isPathBoundary(value string, index int, precedingCharacter string, havePrecedingCharacter bool) bool {
	var r rune
	if index == 0 {
		if !havePrecedingCharacter {
			return true
		}
		r, _ = utf8.DecodeLastRuneInString(precedingCharacter)
	} else {
		r, _ = utf8.DecodeLastRuneInString(value[:index])
	}
	return isJSSpace(r) || r == '"' || r == '\'' || r == '`' || r == '='
}

func isPathTerminatorByte(value string, index int) bool {
	if index >= len(value) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(value[index:])
	return isJSSpace(r) || strings.ContainsRune("\"'`;|&<>()", r)
}

// lastRuneString returns the final character of s (a whole UTF-8 sequence,
// not its last byte).
func lastRuneString(s string) string {
	r, _ := utf8.DecodeLastRuneInString(s)
	return string(r)
}
