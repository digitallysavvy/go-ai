package telemetry

import (
	"bytes"
)

// redactTextBody redacts a request or response body held as text or bytes
// (the grammar and the rules are in redact_tree.go). The decision is made on
// the structure of the text, never on substrings. It is redactText at layer 0.
func redactTextBody(raw []byte) ([]byte, bool) { return redactText(raw, 0) }

func splice(raw []byte, start, end int, mid []byte) []byte {
	out := make([]byte, 0, start+len(mid)+len(raw)-end)
	out = append(out, raw[:start]...)
	out = append(out, mid...)
	return append(out, raw[end:]...)
}

func isJSONSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// trimJSONSpace returns the bounds of raw without a leading BOM and JSON
// whitespace at either end.
func trimJSONSpace(raw []byte) (int, int) {
	start, end := 0, len(raw)
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		start = 3
	}
	for start < end && isJSONSpace(raw[start]) {
		start++
	}
	for end > start && isJSONSpace(raw[end-1]) {
		end--
	}
	return start, end
}

// redactSSE redacts the data payloads of a server-sent-event text. ok is
// false when text has no data line. Every other line is an SSE line: a field
// the redaction does not read, or an unknown or cut-off one, which the SSE
// rules ignore (a stream cut in the middle of a line is still a stream).
func redactSSE(text []byte, layer int) (out []byte, changed, ok bool) {
	if !bytes.Contains(text, []byte("data")) {
		return nil, false, false // no data line can exist: skip the line split of a large plain text
	}
	lines := splitSSELines(text)
	hasData := false
	for _, l := range lines {
		switch sseField(l.text) {
		case sseData:
			hasData = true
		}
	}
	if !hasData {
		return nil, false, false
	}
	var res bytes.Buffer
	for i := 0; i < len(lines); {
		if sseField(lines[i].text) != sseData {
			res.Write(lines[i].text)
			res.Write(lines[i].term)
			i++
			continue
		}
		// One event's data lines are contiguous data lines (any other field
		// line or a blank line ends the group, which keeps the rewrite local;
		// the SSE data of an event is the lines joined by "\n").
		j := i
		var payload []byte
		for j < len(lines) && sseField(lines[j].text) == sseData {
			if j > i {
				payload = append(payload, '\n')
			}
			payload = append(payload, ssePayload(lines[j].text)...)
			j++
		}
		repl, rChanged := redactSSEPayload(payload, layer)
		if !rChanged {
			for k := i; k < j; k++ {
				res.Write(lines[k].text)
				res.Write(lines[k].term)
			}
		} else {
			changed = true
			res.WriteString("data: ")
			res.Write(repl)
			res.Write(lines[j-1].term)
		}
		i = j
	}
	if !changed {
		return nil, false, true
	}
	return res.Bytes(), true, true
}

func redactSSEPayload(payload []byte, layer int) ([]byte, bool) {
	start, end := trimJSONSpace(payload)
	if start >= end {
		return nil, false
	}
	switch payload[start] {
	case '{', '[', '"':
	default:
		return nil, false
	}
	if string(payload[start:end]) == "[DONE]" {
		// The end-of-stream sentinel of the OpenAI-style streams.
		return nil, false
	}
	out, changed, ok := redactJSONValues(payload, layer)
	if !ok {
		return placeholderJSON, true
	}
	if !changed {
		return nil, false
	}
	// An SSE data line cannot hold a newline: the re-encoded values are
	// compact, but formatting kept from the raw payload could carry one.
	return bytes.ReplaceAll(bytes.ReplaceAll(out, []byte("\r"), nil), []byte("\n"), []byte(" ")), true
}

type sseLine struct{ text, term []byte }

// splitSSELines splits on CRLF, LF and CR (the SSE line terminators),
// keeping each terminator.
func splitSSELines(b []byte) []sseLine {
	var lines []sseLine
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] != '\r' && b[i] != '\n' {
			continue
		}
		end := i + 1
		if b[i] == '\r' && i+1 < len(b) && b[i+1] == '\n' {
			end = i + 2
		}
		lines = append(lines, sseLine{b[start:i], b[i:end]})
		start, i = end, end-1
	}
	if start < len(b) {
		lines = append(lines, sseLine{b[start:], nil})
	}
	return lines
}

type sseKind int

const (
	sseBlank sseKind = iota
	sseData
	sseOther // event, id, retry, comment, or any other field name (ignored)
)

func sseField(line []byte) sseKind {
	if len(line) == 0 {
		return sseBlank
	}
	if line[0] == ':' {
		return sseOther
	}
	name := line
	if i := bytes.IndexByte(line, ':'); i >= 0 {
		name = line[:i]
	}
	if string(name) == "data" {
		return sseData
	}
	return sseOther
}

// ssePayload is the value of a data line: after the first colon, minus one
// leading space.
func ssePayload(line []byte) []byte {
	i := bytes.IndexByte(line, ':')
	if i < 0 {
		return nil
	}
	v := line[i+1:]
	if len(v) > 0 && v[0] == ' ' {
		v = v[1:]
	}
	return v
}

// sseStructured reports whether any data payload of an SSE text claims to be
// JSON (starts with `{`, `[` or `"`).
func sseStructured(text []byte) bool {
	if !bytes.Contains(text, []byte("data")) {
		return false
	}
	for _, l := range splitSSELines(text) {
		if sseField(l.text) != sseData {
			continue
		}
		if p := bytes.TrimLeft(ssePayload(l.text), " \t"); len(p) > 0 && (p[0] == '{' || p[0] == '[' || p[0] == '"') {
			return true
		}
	}
	return false
}
