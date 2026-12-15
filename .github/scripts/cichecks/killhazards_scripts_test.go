package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// killWord finds a kill command in a line of shell or of embedded perl.
var killWord = regexp.MustCompile(`(^|[^A-Za-z0-9_$-])kill([ \t(]|$)`)

// The dev scripts never signal a pid they remember: bash reaps its children
// as they exit (SIGCHLD), so a remembered pid, or a group id named after one,
// can be reused by an unrelated process before the signal. The only signal is
// the one the heartbeat leader sends to its OWN process group while it is
// alive (it is a member, so the group id cannot be reused). `kill -0` is an
// existence probe and sends nothing.
func TestScriptsSignalOnlyTheirOwnLiveGroup(t *testing.T) {
	root := repoRoot(t)
	allowed := map[string][]string{
		"heartbeat.sh": {`kill("-$_[0]", $$)`},
		"gate.sh":      nil,
	}
	for file, allow := range allowed {
		b, err := os.ReadFile(filepath.Join(root, "scripts", file))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			code := strings.TrimSpace(line)
			if strings.HasPrefix(code, "#") || !killWord.MatchString(code) {
				continue
			}
			ok := false
			for _, m := range killWord.FindAllStringIndex(code, -1) {
				rest := code[m[0]:]
				if strings.Contains(rest[:min(len(rest), 12)], "kill -0 ") {
					ok = true
					continue
				}
				ok = false
				for _, a := range allow {
					if strings.Contains(code, a) {
						ok = true
					}
				}
				if !ok {
					break
				}
			}
			if !ok {
				t.Errorf("scripts/%s:%d signals something other than its own live group: %s", file, i+1, code)
			}
		}
	}
}
