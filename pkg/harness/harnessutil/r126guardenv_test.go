//go:build !windows

package harnessutil

import (
	"regexp"
	"strings"
	"unicode"
)

// The guard runs every script in a fresh shell with an empty environment
// (guardedWriteLaunch: env -i). The tests' sandboxes still need to hand their
// own variables to the shims and hooks the tests put on PATH (R_*, R115_* ...):
// r126inject writes them into the command line, right after `env -i`, as
// NAME=value arguments. It is a test seam only; anything else in the process
// environment (including what a test means as an attack: sb.poison) is dropped by
// env -i, which is what the tests of the poisoned environment check.
var r126channel = regexp.MustCompile(`^(R[0-9]*_|TMPDIR=)`)

func r126isChannel(kv string) bool { return r126channel.MatchString(kv) }

// r126inject adds the channel variables of env to a command that starts with
// guardedWriteLaunch (a later entry of the same name wins).
func r126inject(command string, env []string) string {
	var channel []string
	for _, kv := range env {
		if r126isChannel(kv) {
			channel = append(channel, kv)
		}
	}
	return r126injectPairs(command, channel)
}

// r126injectPairs writes NAME=value pairs into the command line after env -i.
func r126injectPairs(command string, pairs []string) string {
	const marker = "exec env -i "
	if !strings.HasPrefix(command, marker) {
		return command
	}
	last := map[string]string{}
	var order []string
	for _, kv := range pairs {
		name := kv[:strings.IndexByte(kv, '=')]
		if _, ok := last[name]; !ok {
			order = append(order, name)
		}
		last[name] = kv
	}
	var b strings.Builder
	b.WriteString(marker)
	for _, n := range order {
		b.WriteString(ShellQuote(last[n]))
		b.WriteByte(' ')
	}
	return b.String() + strings.TrimPrefix(command, marker)
}

// r126scriptOf is the script inside a guard command line: guardedWriteLaunch
// followed by the one single-quoted argument of bash -c (with the injected
// channel variables of r126inject, if any, in between).
func r126scriptOf(command string) string {
	i := strings.Index(command, "bash --noprofile --norc -c ")
	if i < 0 {
		return command
	}
	q := strings.TrimPrefix(command[i:], "bash --noprofile --norc -c ")
	return strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(q, "'"), "'"), `'\''`, "'")
}

const r126ModeSubstitution = `$(printf '%o' $(( snap_mode & 511 )))`

// r126AllowedCommands are the whole commands (words joined by single spaces,
// trailing output redirections removed, see r126redirects) that may create,
// change or remove a file, or run other code, anywhere in a guard script. Every
// other command that starts with a name in r126Dangerous is a finding.
var r126AllowedCommands = map[string]bool{
	`rm -f -- "./$tmp"`:             true,
	`rm -f -- "./$base"`:            true,
	`rm -f -- "./$probe_tmp"`:       true,
	`rm -rf -- "$probe_dir"`:        true,
	`chmod 751 /dev/fd/3`:           true,
	`mv -fT -- f l`:                 true,
	`mv -fT -- "$tmp" "./$base"`:    true,
	`mkdir d`:                       true,
	`mkdir l`:                       true,
	`mkdir -- "./$seg"`:             true,
	`ln -s d l`:                     true,
	`ln -s f lf`:                    true,
	`ln -s nothing ld`:              true,
	`find "$1" -mindepth 1 -print0`: true,

	`chmod "` + r126ModeSubstitution + `" /dev/fd/3`:   true,
	`find "$resolved" -prune -type f -links +1 -print`: true,
}

// r126redirects are the trailing output redirections that may follow an allowed
// command (and nothing else may: a redirection to a name is a by-name write).
var r126redirects = []string{" 2>&1", " >/dev/null", " 2>/dev/null"}

// r126allowedTraps are the whole trap commands (body in single quotes).
var r126allowedTraps = map[string]bool{
	`trap 'rm -f -- "./$tmp"' EXIT`: true,
	`trap - EXIT`:                   true,
	`trap 'if [ -n "$probe_tmp" ]; then rm -f -- "./$probe_tmp"; fi' EXIT`: true,
}

// r126Dangerous are the command names that change the file system or run other
// code. A command whose name (after any path, `command`, `builtin`, `exec`,
// `env`) is one of them must be a whole allowed command.
var r126Dangerous = map[string]bool{
	"rm": true, "mv": true, "chmod": true, "chown": true, "chgrp": true, "mkdir": true, "rmdir": true, "ln": true,
	"touch": true, "cp": true, "tee": true, "dd": true, "install": true, "cat": true, "sed": true, "truncate": true,
	"unlink": true, "find": true, "mkfifo": true, "mknod": true, "shred": true, "rsync": true, "xargs": true,
	"eval": true, "source": true, ".": true, "bash": true, "sh": true, "dash": true, "env": true, "perl": true,
	"python": true, "python3": true, "awk": true, "gawk": true, "nohup": true, "setsid": true, "timeout": true,
}

var r126prefixWords = map[string]bool{
	"if": true, "then": true, "else": true, "elif": true, "do": true, "while": true, "until": true, "!": true,
	"time": true, "command": true, "builtin": true, "exec": true, "fd3_retry": true, "{": true, "}": true,
	"fi": true, "done": true, "esac": true, "in": true, "case": true,
}

// r126commands splits a script into its simple commands: separators outside
// single quotes are ; & | ( ) { } ` newline; spaces and tabs separate words. The
// contents of command substitutions are scanned separately. Only the mode
// substitution is kept verbatim in its containing command. A single-quoted
// string is data, except the body of a trap (see r126ScanScript).
func r126commands(script string) []string {
	var cmds []string
	var cur strings.Builder
	flush := func() {
		if c := strings.TrimSpace(cur.String()); c != "" {
			cmds = append(cmds, c)
		}
		cur.Reset()
	}
	inS, inD := false, false
	rs := []rune(script)
	// matching returns the index of the ) that closes the ( at rs[open].
	matching := func(open int) int {
		depth, q := 0, false
		for j := open; j < len(rs); j++ {
			switch {
			case q:
				if rs[j] == '\'' {
					q = false
				}
			case rs[j] == '\'':
				q = true
			case rs[j] == '(':
				depth++
			case rs[j] == ')':
				depth--
				if depth == 0 {
					return j
				}
			}
		}
		return len(rs) - 1
	}
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case inS:
			cur.WriteRune(c)
			if c == '\'' {
				inS = false
			}
		case c == '\\' && i+1 < len(rs):
			cur.WriteRune(c)
			i++
			cur.WriteRune(rs[i])
		case c == '\'' && !inD:
			inS = true
			cur.WriteRune(c)
		case c == '"':
			inD = !inD
			cur.WriteRune(c)
		case c == '#' && !inD && cur.Len() == 0:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			flush()
		case c == '$' && i+1 < len(rs) && rs[i+1] == '(' && (i+2 >= len(rs) || rs[i+2] != '('):
			end := matching(i + 1)
			cmds = append(cmds, r126commands(string(rs[i+2:end]))...)
			substitution := string(rs[i : end+1])
			if substitution == r126ModeSubstitution {
				cur.WriteString(substitution)
			} else {
				cur.WriteString("$(..)")
			}
			i = end
		case c == '$' && i+2 < len(rs) && rs[i+1] == '(' && rs[i+2] == '(':
			end := matching(i + 1)
			cur.WriteString(string(rs[i : end+1]))
			i = end
		case c == '$' && i+1 < len(rs) && rs[i+1] == '{':
			j := i
			for j < len(rs) && rs[j] != '}' {
				j++
			}
			cur.WriteString(string(rs[i:min(j+1, len(rs))]))
			i = j
		case c == '&' && i > 0 && (rs[i-1] == '>' || rs[i-1] == '<'):
			cur.WriteRune(c) // 2>&1, >&3
		case c == ';' || c == '&' || c == '|' || c == '\n' || c == '`' || c == '(' || c == ')':
			flush()
		case (c == '{' || c == '}') && !inD && (i == 0 || unicode.IsSpace(rs[i-1]) || rs[i-1] == ';' || rs[i-1] == '(') && (i+1 >= len(rs) || unicode.IsSpace(rs[i+1]) || rs[i+1] == ';' || rs[i+1] == ')'):
			flush() // a brace group's { and } are words of their own
		default:
			cur.WriteRune(c)
		}
	}
	flush()
	return cmds
}

// r126words splits a command into words at spaces and tabs outside quotes.
func r126words(cmd string) []string {
	var words []string
	var cur strings.Builder
	inS, inD := false, false
	for _, c := range cmd {
		switch {
		case inS:
			cur.WriteRune(c)
			if c == '\'' {
				inS = false
			}
		case c == '\'' && !inD:
			inS = true
			cur.WriteRune(c)
		case c == '"':
			inD = !inD
			cur.WriteRune(c)
		case (c == ' ' || c == '\t') && !inD:
			if cur.Len() > 0 {
				words = append(words, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(c)
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

// r126ScanScript returns a problem for every command of the script that is
// dangerous and not one of the allowed whole commands, every trap that is not an
// allowed whole trap, and every redirection to a name.
func r126ScanScript(script string) []string {
	var problems []string
	for _, cmd := range r126commands(script) {
		words := r126words(cmd)
		// a case pattern list or assignment prefix is not a command: `a=b cmd`,
		// `pat) cmd` (the `)` is a separator, so the arm's command starts a command)
		for len(words) > 0 && (r126prefixWords[words[0]] || strings.Contains(words[0], "=") && !strings.ContainsAny(words[0], `"'$`) && !strings.HasPrefix(words[0], "=")) {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		name := words[0]
		if i := strings.LastIndexByte(name, '/'); i >= 0 && !strings.ContainsAny(name, `"'$`) {
			name = name[i+1:]
		}
		if name == "trap" {
			whole := strings.Join(words, " ")
			if !r126allowedTraps[whole] {
				problems = append(problems, "a trap outside the allowed forms: "+whole)
			}
			if len(words) >= 2 && strings.HasPrefix(words[1], "'") && strings.HasSuffix(words[1], "'") && len(words[1]) >= 2 {
				problems = append(problems, r126ScanScript(words[1][1:len(words[1])-1])...)
			}
			continue
		}
		if !r126Dangerous[name] {
			continue
		}
		whole := strings.Join(words, " ")
		if i := strings.LastIndexByte(words[0], '/'); i >= 0 {
			whole = strings.Join(append([]string{name}, words[1:]...), " ")
			problems = append(problems, "a command by path: "+strings.Join(words, " "))
		}
		for again := true; again; {
			again = false
			for _, redirect := range r126redirects {
				if strings.HasSuffix(whole, redirect) {
					whole = strings.TrimSuffix(whole, redirect)
					again = true
				}
			}
		}
		if !r126AllowedCommands[whole] {
			problems = append(problems, "a command outside the allowed whole commands: "+strings.Join(words, " "))
		}
	}
	// redirections to a name: only the exclusive creations under noclobber, the
	// probe's noclobber probes and the descriptor / null forms
	redir := regexp.MustCompile(`[0-9]?>>?\s*[^&\s);]+`)
	okRedir := regexp.MustCompile(`^(2>/dev/null|>/dev/null|3>"\./\$tmp"|3>"\./\$probe_tmp"|5>\./(f|lf|ld)|>f|>&3)$`)
	for _, l := range strings.Split(script, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#") {
			continue
		}
		l = strings.ReplaceAll(l, "2>&1", "")
		for _, m := range redir.FindAllString(l, -1) {
			if !okRedir.MatchString(strings.ReplaceAll(m, "> ", ">")) {
				problems = append(problems, "a redirection to a name outside the allowed forms: "+m+" in "+l)
			}
		}
	}
	return problems
}
