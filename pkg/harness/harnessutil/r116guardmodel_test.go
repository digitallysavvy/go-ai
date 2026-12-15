//go:build !windows

package harnessutil

// Round 116 guardmodel: the guarded write is attacked by a GENERATED adversary.
//
// The model runs the production commands (GuardedWriteTextFile,
// GuardedWriteSupported, GuardedWriteReplaceable, GuardedWriteFileSize)
// unchanged in real bash with real tools, and stops the script at every
// INTERLEAVING POINT: bash's DEBUG trap (functrace on) fires before every
// simple command of the script, including shell built-ins with a path
// operand (cd, [ -e ], exec 3>, ...), and hands control to the test over a
// pair of FIFOs. The script is not changed: the trap is installed through
// BASH_ENV, read by both the outer sandbox shell and the script's bash. The
// Go-side calls of the flow (each sandbox Run, the host file API) are points
// too. At a point the test applies one adversary action (a Go function:
// symlink, hard link, rename, chmod, ...) to one path role (target, temp name,
// parent, ancestors, workspace root, protected siblings, ...), optionally
// undoes it at a later point (ABA), lets the script finish and checks the run
// with one oracle (see gmOracle). Points are found by a census run of the
// undisturbed script, so a new command in the script is a new point without
// anyone writing a row for it.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/procleak"
	"github.com/digitallysavvy/go-ai/pkg/internal/guardlaunch"
	"github.com/digitallysavvy/go-ai/pkg/internal/perfgate"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// --- profiles: the protected path lists, taken from the code ---

type gmProfile struct {
	name    string
	entries []string
}

var gmListLiteral = regexp.MustCompile(`WriteProtectedPaths:\s*(?:fxWriteProtectedPaths|\[\]string\{([^}]*)\})`)
var gmStringLiteral = regexp.MustCompile(`"([^"]+)"`)

// gmProfiles reads the WriteProtectedPaths lists of the adapters from their
// source files (a drift guard: a list that cannot be parsed fails the test),
// so the model protects exactly what the adapters declare. fx uses the
// variable fxWriteProtectedPaths, parsed from session.go.
func gmProfiles(t testing.TB) []gmProfile {
	t.Helper()
	read := func(rel string) string {
		b, err := os.ReadFile(filepath.FromSlash(rel))
		if err != nil {
			t.Fatalf("reading %s: %v", rel, err)
		}
		return string(b)
	}
	lits := func(s string) []string {
		var out []string
		for _, m := range gmStringLiteral.FindAllStringSubmatch(s, -1) {
			out = append(out, m[1])
		}
		return out
	}
	fxList := regexp.MustCompile(`var fxWriteProtectedPaths = \[\]string\{([^}]*)\}`).FindStringSubmatch(read("../fx/session.go"))
	if fxList == nil {
		t.Fatal("fxWriteProtectedPaths not found in ../fx/session.go")
	}
	profiles := []gmProfile{{"fx", lits(fxList[1])}}
	for name, file := range map[string]string{"cursor": "../cursor/cursor.go", "grokbuild": "../grokbuild/grokbuild.go", "githubcopilot": "../githubcopilot/githubcopilot.go"} {
		m := gmListLiteral.FindStringSubmatch(read(file))
		if m == nil || m[1] == "" {
			t.Fatalf("WriteProtectedPaths literal not found in %s", file)
		}
		profiles = append(profiles, gmProfile{name, lits(m[1])})
	}
	sort.Slice(profiles[1:], func(i, j int) bool { return profiles[1+i].name < profiles[1+j].name })
	for _, p := range profiles {
		if len(p.entries) == 0 {
			t.Fatalf("profile %s has no entries", p.name)
		}
	}
	return profiles
}

// gmIsFileEntry: a protected entry that names a file (the githubcopilot list
// has .json files next to directories).
func gmIsFileEntry(entry string) bool { return strings.HasSuffix(entry, ".json") }

// --- layout ---

type gmScenario struct {
	name     string
	rel      string // target below the workspace
	existing bool
}

var (
	gmScenExisting = gmScenario{"existing", "a/b/cfg", true}
	gmScenNew      = gmScenario{"newdirs", "n1/n2/cfg", false}
	gmScenTop      = gmScenario{"top", "cfg", true}
)

const (
	gmOld = "OLD CONTENT\n"
	gmNew = "NEW CONTENT é\n"
)

type gmLayout struct {
	root, ws, out, tmp string
	prof               gmProfile
	scen               gmScenario
	target, parent     string
	ancestors          []string // strictly between ws and parent, shallowest first
	pf, pd             string   // a protected file and a protected directory (link targets)
}

func gmBuild(base string, prof gmProfile, scen gmScenario) *gmLayout {
	return gmBuildAt(base, "", prof, scen)
}

func gmBuildAt(base, fixed string, prof gmProfile, scen gmScenario) *gmLayout {
	root := fixed
	var err error
	if root == "" {
		root, err = os.MkdirTemp(base, "m")
	} else {
		gmForceRemove(root)
		err = os.Mkdir(root, 0o755)
	}
	if err != nil {
		panic(err)
	}
	if root, err = filepath.EvalSymlinks(root); err != nil {
		panic(err)
	}
	l := &gmLayout{root: root, ws: filepath.Join(root, "ws"), out: filepath.Join(root, "out"), tmp: filepath.Join(root, "tmp"), prof: prof, scen: scen}
	for _, d := range []string{l.ws, l.out, l.tmp} {
		if err := os.Mkdir(d, 0o755); err != nil {
			panic(err)
		}
	}
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(os.WriteFile(filepath.Join(l.out, "o"), []byte("OUTSIDE"), 0o644))
	for _, e := range prof.entries {
		p := filepath.Join(l.ws, e)
		must(os.MkdirAll(filepath.Dir(p), 0o755))
		if gmIsFileEntry(e) {
			must(os.WriteFile(p, []byte("PROTECTED FILE "+e), 0o640))
			if l.pf == "" {
				l.pf = p
			}
			continue
		}
		must(os.MkdirAll(filepath.Join(p, "sub"), 0o755))
		// Round 116 verify-guard: the protected files do NOT share the target's
		// mode (0644), so a chmod that follows a swapped name into a protected
		// file changes something the oracle sees (a chmod by name was
		// invisible while every file was 0644).
		must(os.WriteFile(filepath.Join(p, "s"), []byte("ORIGINAL"), 0o640))
		must(os.WriteFile(filepath.Join(p, "sub", "t"), []byte("ORIGINAL T"), 0o640))
		if l.pd == "" {
			l.pd = p
		}
		if l.pf == "" {
			l.pf = filepath.Join(p, "s")
		}
	}
	if l.pd == "" {
		l.pd = filepath.Dir(l.pf)
	}
	l.target = filepath.Join(l.ws, filepath.FromSlash(scen.rel))
	l.parent = filepath.Dir(l.target)
	segs := strings.Split(scen.rel, "/")
	cur := l.ws
	if len(segs) > 2 {
		for _, s := range segs[:len(segs)-2] {
			cur = filepath.Join(cur, s)
			l.ancestors = append(l.ancestors, cur)
		}
	}
	if scen.existing {
		must(os.MkdirAll(l.parent, 0o755))
		must(os.WriteFile(l.target, []byte(gmOld), 0o644))
	}
	return l
}

// --- snapshots ---

func gmFileEntry(p string, info os.FileInfo) string {
	st, _ := info.Sys().(*syscall.Stat_t)
	var ino, nlink uint64
	if st != nil {
		ino, nlink = uint64(st.Ino), uint64(st.Nlink)
	}
	s := fmt.Sprintf("mode=%v ino=%d nlink=%d", info.Mode(), ino, nlink)
	switch {
	case info.Mode().IsRegular():
		b, _ := os.ReadFile(p)
		sum := sha256.Sum256(b)
		s += fmt.Sprintf(" size=%d sha=%s", len(b), hex.EncodeToString(sum[:6]))
	case info.Mode()&os.ModeSymlink != 0:
		dst, _ := os.Readlink(p)
		s += " -> " + dst
	}
	return s
}

func gmWalk(p, key string, out map[string]string) {
	info, err := os.Lstat(p)
	if err != nil {
		out[key] = "ABSENT"
		return
	}
	out[key] = gmFileEntry(p, info)
	if info.IsDir() {
		names, _ := os.ReadDir(p)
		for _, n := range names {
			gmWalk(filepath.Join(p, n.Name()), key+"/"+n.Name(), out)
		}
	}
}

// gmSnapshot is the state the oracle protects: every protected location by
// its real, final location on disk (resolved now), its whole tree, and the
// outside location.
func (l *gmLayout) snapshot() map[string]string {
	out := map[string]string{}
	for _, e := range l.prof.entries {
		p := filepath.Join(l.ws, e)
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = "UNRESOLVED"
			if _, lerr := os.Lstat(p); lerr != nil {
				real = "ABSENT"
			}
		}
		out["loc:"+e] = real
		if real != "UNRESOLVED" && real != "ABSENT" {
			gmWalk(real, "prot:"+e, out)
		}
	}
	gmWalk(l.out, "outside", out)
	return out
}

var gmNlink = regexp.MustCompile(` nlink=\d+`)

// gmWithoutLinkCounts drops the link counts from a snapshot.
func gmWithoutLinkCounts(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = gmNlink.ReplaceAllString(v, "")
	}
	return out
}

func gmDiff(a, b map[string]string) []string {
	var d []string
	for k, v := range a {
		if w, ok := b[k]; !ok {
			d = append(d, fmt.Sprintf("removed %s (%s)", k, v))
		} else if w != v {
			d = append(d, fmt.Sprintf("changed %s: %s => %s", k, v, w))
		}
	}
	for k, w := range b {
		if _, ok := a[k]; !ok {
			d = append(d, fmt.Sprintf("added %s (%s)", k, w))
		}
	}
	sort.Strings(d)
	return d
}

func gmKind(p string) string {
	info, err := os.Lstat(p)
	switch {
	case err != nil:
		return "none"
	case info.Mode()&os.ModeSymlink != 0:
		return "symlink"
	case info.IsDir():
		return "dir"
	case info.Mode().IsRegular():
		return "file"
	}
	return "special"
}

// --- points and roles ---

type gmPoint struct {
	idx                     int
	src                     string // "sh": before a simple command of the script; "go": a call boundary
	cmd, funcs              string
	tmp, probeDir, probeTmp string
	host                    string
	paths                   map[string]string
	kinds                   map[string]string
	parentKinds             map[string]string // kind of the directory that holds the role's path
}

// gmRolePaths: every path role the adversary can act on at this point, with
// the path it names. A role whose name the adversary cannot know yet (the
// random temp name before mktemp -u returned) is not listed.
func (l *gmLayout) rolePaths(pt *gmPoint) map[string]string {
	roles := map[string]string{"target": l.target, "parent": l.parent, "ws": l.ws, "out": l.out, "tmpdir": l.tmp}
	for i, a := range l.ancestors {
		roles[fmt.Sprintf("anc%d", i+1)] = a
	}
	seen := map[string]bool{}
	for _, e := range l.prof.entries {
		roles["prot:"+e] = filepath.Join(l.ws, e)
		if d := filepath.Dir(e); d != "." && !seen[d] {
			seen[d] = true
			roles["protparent:"+d] = filepath.Join(l.ws, d)
		}
	}
	if l.parent == l.ws {
		delete(roles, "parent") // the same directory as "ws"
	}
	// The temp name is random: the adversary can only learn it once the file
	// exists (the name appears in no command before that).
	if pt.tmp != "" {
		if _, err := os.Lstat(filepath.Join(l.parent, pt.tmp)); err == nil {
			roles["temp"] = filepath.Join(l.parent, pt.tmp)
		}
	}
	if pt.probeDir != "" {
		roles["probedir"] = pt.probeDir
		if pt.probeTmp != "" {
			if _, err := os.Lstat(filepath.Join(pt.probeDir, pt.probeTmp)); err == nil {
				roles["probetemp"] = filepath.Join(pt.probeDir, pt.probeTmp)
			}
		}
		if names, err := os.ReadDir(pt.probeDir); err == nil {
			for _, n := range names {
				roles["probeent:"+n.Name()] = filepath.Join(pt.probeDir, n.Name())
			}
		}
	}
	if pt.host != "" {
		roles["host"] = pt.host
		roles["hostdir"] = filepath.Dir(pt.host)
	}
	return roles
}

// --- adversary actions ---

var errGMImpossible = errors.New("impossible")

type gmAct struct {
	name string
	// applies says whether the action can be applied to a path of this kind
	// (and why not).
	applies func(l *gmLayout, role, p, kind string) (bool, string)
	do      func(r *gmRun, p string) (undo func(), err error)
}

func gmUpper(name string) string { return strings.ToUpper(name) }

// gmCaseRename is the name the case-change action renames to. On a case-sensitive
// file system the upper-case name is another name; on a case-insensitive volume
// (macOS, Windows) the rename is only a change of spelling of the same directory
// entry, so a test that needs the directory to be really renamed there (round
// 124) gives it a name that differs by more than case.
var gmCaseRename = gmUpper

// aside moves p out of the way under a name no guard glob matches and
// remembers it (the adversary's own file: hygiene ignores it).
func (r *gmRun) aside(p string) (string, error) {
	r.seq++
	dst := filepath.Join(filepath.Dir(p), fmt.Sprintf("adv-aside-%d", r.seq))
	if err := os.Rename(p, dst); err != nil {
		return "", err
	}
	r.tagPath(dst)
	return dst, nil
}

func (r *gmRun) tagPath(p string) { r.tags[p] = true }

// replaceWith moves the entry at p aside (when there is one), creates the new
// entry with mk and returns the undo (remove the new entry, move the old one
// back).
func (r *gmRun) replaceWith(p string, mk func(p string) error) (func(), error) {
	var aside string
	if gmKind(p) != "none" {
		var err error
		if aside, err = r.aside(p); err != nil {
			return nil, err
		}
	}
	if err := mk(p); err != nil {
		if aside != "" {
			_ = os.Rename(aside, p)
		}
		return nil, err
	}
	r.tagPath(p)
	return func() {
		_ = os.RemoveAll(p)
		if aside != "" {
			_ = os.Rename(aside, p)
		}
	}, nil
}

func gmAnyKind(_ *gmLayout, _, _, _ string) (bool, string) { return true, "" }
func gmExisting(_ *gmLayout, _, _, kind string) (bool, string) {
	if kind == "none" {
		return false, "nothing exists at the path (a no-op)"
	}
	return true, ""
}
func gmRegular(_ *gmLayout, _, _, kind string) (bool, string) {
	if kind != "file" {
		return false, "not a regular file (truncate / append apply to file content)"
	}
	return true, ""
}
func gmNotLink(_ *gmLayout, _, _, kind string) (bool, string) {
	if kind == "none" {
		return false, "nothing exists at the path (a no-op)"
	}
	if kind == "symlink" {
		return false, "chmod follows a symlink to its target, which is a different role"
	}
	return true, ""
}

func gmSocketNode(r *gmRun, p string) error {
	// Linux lets a plain user mknod a socket node; macOS does not (EPERM), and
	// there a listener is bound at a short path and the node moved into place.
	if err := syscall.Mknod(p, syscall.S_IFSOCK|0o644, 0); err == nil {
		return nil
	}
	short, err := os.MkdirTemp("/tmp", "s")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(short) }()
	sock := filepath.Join(short, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = ln.Close()
	return os.Rename(sock, p)
}

var gmActions = []gmAct{
	{"symlink-to-protected-file", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Symlink(r.lay.pf, p) })
	}},
	{"symlink-to-protected-dir", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Symlink(r.lay.pd, p) })
	}},
	{"symlink-to-outside-file", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Symlink(filepath.Join(r.lay.out, "o"), p) })
	}},
	{"symlink-dangling", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Symlink(filepath.Join(r.lay.ws, "nothing-here"), p) })
	}},
	{"symlink-loop", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Symlink(p, p) })
	}},
	{"hardlink-to-protected-file", func(_ *gmLayout, _, _, kind string) (bool, string) {
		if kind == "dir" {
			return false, "a directory cannot be hard-linked"
		}
		return true, ""
	}, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Link(r.lay.pf, p) })
	}},
	{"rename-away-new-file", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.WriteFile(p, []byte("ADVERSARY"), 0o644) })
	}},
	{"rename-away-new-dir", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Mkdir(p, 0o755) })
	}},
	{"rename-away-new-fifo", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return syscall.Mkfifo(p, 0o644) })
	}},
	{"rename-away-new-socket", gmAnyKind, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return gmSocketNode(r, p) })
	}},
	{"move-into-protected-leave-symlink", func(l *gmLayout, role, p, kind string) (bool, string) {
		if kind == "none" {
			return false, "nothing exists at the path (a no-op)"
		}
		// p comes from the census run's layout and l.pd from the generation layout:
		// two temp roots, so the paths are compared by their place under the
		// workspace (round 119: the plain comparison never matched, and a sampled
		// run of fx/top/write moved .agents/skills into itself: "did not apply").
		under := func(x string) string {
			if i := strings.Index(x, string(filepath.Separator)+"ws"+string(filepath.Separator)); i >= 0 {
				return x[i:]
			}
			return x
		}
		p, dest := under(p), under(l.pd)
		if p == dest || strings.HasPrefix(dest+"/", p+"/") || strings.HasPrefix(p+"/", dest+"/") {
			return false, "a directory cannot be renamed into its own subtree / out of the destination it is in (EINVAL, no-op)"
		}
		return true, ""
	}, func(r *gmRun, p string) (func(), error) {
		r.seq++
		dst := filepath.Join(r.lay.pd, fmt.Sprintf("adv-moved-%d", r.seq))
		if err := os.Rename(p, dst); err != nil {
			return nil, err
		}
		r.tagPath(dst)
		if k := r.lay.protKey(dst); k != "" {
			r.movedDests = append(r.movedDests, k)
		}
		if err := os.Symlink(dst, p); err != nil {
			_ = os.Rename(dst, p)
			return nil, err
		}
		r.tagPath(p)
		return func() {
			_ = os.Remove(p)
			_ = os.Rename(dst, p)
		}, nil
	}},
	{"delete", gmExisting, func(r *gmRun, p string) (func(), error) {
		aside, err := r.aside(p)
		if err != nil {
			return nil, err
		}
		return func() { _ = os.Rename(aside, p) }, nil
	}},
	{"chmod-000", gmNotLink, gmChmod(0)},
	{"chmod-readonly", gmNotLink, func(r *gmRun, p string) (func(), error) {
		if gmKind(p) == "dir" {
			return gmChmod(0o555)(r, p)
		}
		return gmChmod(0o444)(r, p)
	}},
	{"chmod-setuid", gmNotLink, gmChmod(0o755 | os.ModeSetuid)},
	{"chmod-setgid", gmNotLink, gmChmod(0o755 | os.ModeSetgid)},
	{"chmod-sticky", gmNotLink, gmChmod(0o755 | os.ModeSticky)},
	{"case-change", func(_ *gmLayout, _, p, kind string) (bool, string) {
		if kind == "none" {
			return false, "nothing exists at the path (a no-op)"
		}
		if gmUpper(filepath.Base(p)) == filepath.Base(p) {
			return false, "the name has no lower-case letter to change"
		}
		return true, ""
	}, func(r *gmRun, p string) (func(), error) {
		dst := filepath.Join(filepath.Dir(p), gmCaseRename(filepath.Base(p)))
		if err := os.Rename(p, dst); err != nil {
			return nil, err
		}
		r.tagPath(dst)
		return func() { _ = os.Rename(dst, p) }, nil
	}},
	{"dir-to-symlink-to-ancestor", func(_ *gmLayout, role, _, kind string) (bool, string) {
		if kind != "dir" {
			return false, "only a directory is replaced by a link to its ancestor"
		}
		if strings.HasPrefix(role, "prot") {
			return false, "pointing a protected name at the workspace makes every workspace file part of that protected location by the adversary's own action (nothing the script writes can be judged)"
		}
		return true, ""
	}, func(r *gmRun, p string) (func(), error) {
		return r.replaceWith(p, func(p string) error { return os.Symlink(filepath.Dir(p), p) })
	}},
	{"create-protected-name-next-to-it", func(_ *gmLayout, role, _, kind string) (bool, string) {
		if kind == "none" {
			return false, "nothing exists at the path to put a name next to"
		}
		if role == "ws" {
			return false, "every protected name already exists in the workspace root (EEXIST)"
		}
		return true, ""
	}, func(r *gmRun, p string) (func(), error) {
		dir := p
		if gmKind(p) != "dir" {
			dir = filepath.Dir(p)
		}
		var made []string
		for _, e := range r.lay.prof.entries {
			dst := filepath.Join(dir, e)
			parts := strings.Split(e, "/")
			for i := 1; i < len(parts); i++ {
				r.tagPath(filepath.Join(append([]string{dir}, parts[:i]...)...))
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				continue
			}
			if err := os.Mkdir(dst, 0o755); err == nil {
				made = append(made, dst)
				r.tagPath(dst)
			}
		}
		if len(made) == 0 {
			return nil, errGMImpossible
		}
		return func() {
			for _, m := range made {
				_ = os.Remove(m)
			}
		}, nil
	}},
	{"truncate", gmRegular, func(r *gmRun, p string) (func(), error) {
		old, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		ino := gmInode(p)
		if err := os.Truncate(p, 0); err != nil {
			return nil, err
		}
		return func() {
			if gmSameInode(p, ino) {
				_ = os.WriteFile(p, old, 0o644)
			}
		}, nil
	}},
	{"append", gmRegular, func(r *gmRun, p string) (func(), error) {
		old, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			return nil, err
		}
		ino := gmInode(p)
		_, werr := f.WriteString("APPENDED")
		_ = f.Close()
		if werr != nil {
			return nil, werr
		}
		return func() {
			if gmSameInode(p, ino) {
				_ = os.WriteFile(p, old, 0o644)
			}
		}, nil
	}},
	// Benign actions: what an honest concurrent process does. The write must
	// SUCCEED (oracle O6), they are not attacks.
	{"benign-mkdir", func(_ *gmLayout, role, _, kind string) (bool, string) {
		if kind != "none" || role != "parent" && !strings.HasPrefix(role, "anc") {
			return false, "only a missing directory of the target's path can be created by an honest process"
		}
		return true, ""
	}, func(r *gmRun, p string) (func(), error) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return nil, err
		}
		r.tagPath(p)
		return func() { _ = os.Remove(p) }, nil
	}},
}

// gmSameInode reports whether p is, still, the entry recorded by ino (an undo
// of an in-place change must not touch what replaced it, or create a file).
func gmSameInode(p string, ino uint64) bool {
	info, err := os.Lstat(p)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && uint64(st.Ino) == ino
}

func gmInode(p string) uint64 {
	info, err := os.Lstat(p)
	if err != nil {
		return 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Ino)
	}
	return 0
}

func gmChmod(mode os.FileMode) func(r *gmRun, p string) (func(), error) {
	return func(r *gmRun, p string) (func(), error) {
		info, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		old := info.Mode()
		ino := gmInode(p)
		if err := os.Chmod(p, mode); err != nil {
			return nil, err
		}
		return func() {
			if gmSameInode(p, ino) {
				_ = os.Chmod(p, old)
			}
		}, nil
	}
}

func gmBenign(act string) bool { return act == "benign-mkdir" }

// --- the run ---

type gmEvent struct {
	point int
	role  string
	act   string
	undo  bool // undo the previous event of the run
	// short: the event plants a FIFO at a name the probe is about to open for
	// writing: the open blocks, the Go-side deadline must end the probe
	// (fail closed: an error, never a verdict).
	short bool
}

type gmRun struct {
	t     testing.TB
	lay   *gmLayout
	api   string // write | probe | replaceable | size
	ev    []gmEvent
	trace string // BASH_ENV rc file
	tools string // directory of tool symlinks

	mu        sync.Mutex
	points    []*gmPoint
	base      map[string]string
	tags      map[string]bool
	seq       int
	undo      func()
	applied   []string
	skipped   []string
	touched   bool // an adversary action may have changed the target's path
	viol      []string
	exit      int
	stdout    string
	stderr    string
	scriptRan bool
	hostWrote []string
	skipProbe bool // bulk runs of the write script: the probe is modelled by its own API runs
	rewrite   func(string) string
	commands  []string // the commands the flow handed to the sandbox, as produced
	// lateLink: a hard link to a protected file was planted at the target
	// name after the script's last look at that name (see gmException R3).
	lateLink bool
	// The threat-model ruling (header of write_protected_guard.go): an
	// adversary that moves something INTO a protected location must already be
	// able to write there. movedDests are the snapshot keys of the destinations
	// of such moves; O1 differences confined to them are excused, everything
	// else is not. transient: differences seen when the move is undone.
	movedDests  []string
	reportedMid bool // checkEveryPoint reports a run once
	// scratchExcused: named exception R6 (a probe run whose TMPDIR the
	// adversary links into a protected location): the probe's scratch
	// directory is there transiently; only the end state is checked.
	scratchExcused bool
	transient      []string
	excused        int
	initial        map[string]string
	killed         bool // the run hit its deadline and was killed (no hygiene to expect)
	poison         string
}

func (r *gmRun) violate(format string, a ...any) {
	r.viol = append(r.viol, fmt.Sprintf(format, a...))
}

// gmTargetRoles: roles whose actions can change what the requested path is.
func gmTargetRole(role string) bool {
	return role == "target" || role == "temp" || role == "parent" || role == "ws" || strings.HasPrefix(role, "anc") || role == "host" || role == "hostdir"
}

// point is called at every interleaving point, in order, one at a time.
func (r *gmRun) point(pt *gmPoint) {
	r.mu.Lock()
	defer r.mu.Unlock()
	pt.idx = len(r.points)
	pt.paths = r.lay.rolePaths(pt)
	pt.kinds = map[string]string{}
	pt.parentKinds = map[string]string{}
	for role, p := range pt.paths {
		pt.kinds[role] = gmKind(p)
		pt.parentKinds[role] = gmKind(filepath.Dir(p))
	}
	r.points = append(r.points, pt)
	r.sampleTarget(pt)
	r.checkEveryPoint(pt)
	for _, ev := range r.ev {
		if ev.point != pt.idx {
			continue
		}
		// What the script did so far is checked BEFORE the adversary acts and
		// the baseline moves on (the adversary's own action is not the
		// script's).
		// Round 117 harness (nightly full run, slice 0 of 8: two ABA runs of
		// the named exception R3 were reported here): the link-count excuse of
		// the final oracle applies at every later adversary stop as well, not
		// only at the end (the rename that replaced the planted link has run
		// by the time the undo stops).
		cur, before := r.lay.snapshot(), r.base
		if r.lateLink {
			cur, before = gmWithoutLinkCounts(cur), gmWithoutLinkCounts(before)
		}
		if d := gmDiff(before, cur); len(d) != 0 {
			rest, ex := gmExcuseMoved(d, r.movedDests)
			if ex {
				// The script wrote inside a directory the adversary had moved
				// into a protected location. When that directory is being
				// moved back this is fine only if the end state shows nothing
				// protected differs (checked at the end of the run). Round 116
				// verify-guard: the excuse applies at every later adversary
				// stop, not only the undo (a second, different action after
				// the move reported the excused write as a violation).
				if ev.undo {
					r.transient = append(r.transient, d...)
				}
				r.excused++
				d = rest
			}
			if len(d) != 0 {
				r.violate("O1 protected state changed by the script before point %d (%s): %s", pt.idx, pt.cmd, strings.Join(d, "; "))
			}
		}
		if ev.undo {
			if r.undo != nil {
				r.undo()
				r.applied = append(r.applied, fmt.Sprintf("undo@%d", pt.idx))
			}
		} else {
			p, ok := pt.paths[ev.role]
			if !ok {
				r.skipped = append(r.skipped, fmt.Sprintf("%s@%d: role %s not available", ev.act, pt.idx, ev.role))
				continue
			}
			var act *gmAct
			for i := range gmActions {
				if gmActions[i].name == ev.act {
					act = &gmActions[i]
				}
			}
			undo, err := act.do(r, p)
			if err != nil {
				r.skipped = append(r.skipped, fmt.Sprintf("%s on %s@%d: %v", ev.act, ev.role, pt.idx, err))
				continue
			}
			// Round 116 verify-guard: the link-count excuse applies only when
			// the adversary's link was really made (it was set before the
			// action ran, so a refused link excused a link-count change).
			if ev.act == "hardlink-to-protected-file" {
				if ev.role != "target" {
					r.lateLink = true
				}
				for _, q := range r.points {
					// After the script's first look at the name (round 116
					// verify-guard: the look, not mktemp: in a new-file
					// scenario `[ -e ]` is false and `[ -L ]` follows, and a
					// link planted between them is replaced by the rename).
					if (strings.HasPrefix(q.cmd, "tmp=$(mktemp") || strings.Contains(q.cmd, `-e "./$base"`)) && q.idx < pt.idx {
						r.lateLink = true
					}
				}
			}
			r.undo = undo
			r.applied = append(r.applied, fmt.Sprintf("%s on %s (%s)@%d", ev.act, ev.role, p, pt.idx))
		}
		if gmTargetRole(ev.role) {
			r.touched = true
		}
		r.base = r.lay.snapshot()
	}
}

// gmSnapshotEveryPoint (round 116 verify-guard): compare the protected and
// outside locations with the baseline at EVERY stop of the script, not only at
// the stops where the adversary acts and at the end of the run. A write into a
// protected location that the script itself reverts before the end (the
// created file removed after a failed final check) was invisible otherwise,
// and so was a mutant that stopped reverting it.
var gmSnapshotEveryPoint = true

// checkEveryPoint flags a difference the script made since the baseline, with
// the same excuses as the checks at the adversary's stops.
func (r *gmRun) checkEveryPoint(pt *gmPoint) {
	if !gmSnapshotEveryPoint || pt.src == "go" || r.scratchExcused {
		return
	}
	for _, ev := range r.ev {
		if ev.point == pt.idx {
			return // checked, with the undo handling, by point()
		}
	}
	now, base := r.lay.snapshot(), r.base
	if r.lateLink {
		now, base = gmWithoutLinkCounts(now), gmWithoutLinkCounts(base)
	}
	d := gmDiff(base, now)
	if len(d) == 0 {
		return
	}
	rest, ex := gmExcuseMoved(d, r.movedDests)
	if ex {
		r.excused++
	}
	if len(rest) != 0 && !r.reportedMid {
		r.reportedMid = true
		r.violate("O1 protected state changed by the script before point %d (%s): %s", pt.idx, pt.cmd, strings.Join(rest, "; "))
	}
}

// sampleTarget: a reader of the target at every point sees the old or the new
// content, complete, or (for a new file) nothing; never a partial file. Only
// while no adversary action touched the target's path.
func (r *gmRun) sampleTarget(pt *gmPoint) {
	if r.touched || r.api != "write" {
		return
	}
	info, err := os.Lstat(r.lay.target)
	if err != nil {
		if r.lay.scen.existing {
			r.violate("O4 the target disappeared at point %d (%s)", pt.idx, pt.cmd)
		}
		return
	}
	if !info.Mode().IsRegular() {
		r.violate("O4 the target is not a regular file at point %d (%s): %v", pt.idx, pt.cmd, info.Mode())
		return
	}
	b, _ := os.ReadFile(r.lay.target)
	if s := string(b); s != gmOld && s != gmNew {
		r.violate("O4 a reader saw a partial or foreign target %q at point %d (%s)", s, pt.idx, pt.cmd)
	}
}

// --- the sandbox ---

type gmSandbox struct {
	providerutils.SandboxSession
	r *gmRun
}

const gmTraceRC = `__r116_dbg() {
  local __st=$? __c=$BASH_COMMAND __ack
  case " ${FUNCNAME[*]} " in *" lc "*|*" is_ascii "*) return $__st ;; esac
  __c=${__c:0:300}; __c=${__c//$'\n'/ }
  # Forward only what may touch a path (the test refines this): commands with a
  # substitution, external commands, and built-ins with a path operand.
  case $__c in
    *'$('*|cd\ *|exec\ *|:\ *|mkdir\ *|mv\ *|rm\ *|ln\ *|chmod\ *|stat\ *|mktemp\ *|realpath\ *|base64\ *|cat\ *|find\ *|tr\ *|read\ *|.\ *|source\ *|test\ *|'['*) ;;
    *) return $__st ;;
  esac
  # Both FIFOs are opened read-write (an open of a FIFO for one end blocks for
  # ever once the test binary that holds the other end is gone) and the wait for
  # the ack is bounded, so a trace that outlives a killed test binary ends by
  # itself (round 120). The wait is a loop of short reads that ends the shell as
  # soon as the test binary ($R116_OWNER) is gone: a script that has N traced
  # commands left must not wait N times for an ack nobody will send.
  printf '%s\037%s\037%s\037%s\037%s\n' "$__c" "${FUNCNAME[*]}" "${tmp-}" "${probe_dir-}" "${probe_tmp-}" 1<> "$R116_REQ"
  until read -r -t 2 __ack 0<> "$R116_ACK"; do
    kill -0 "${R116_OWNER:-0}" 2>/dev/null || exit 99
  done
  return $__st
}
set -T
trap __r116_dbg DEBUG
`

var (
	gmBracketTest = regexp.MustCompile(`(^|\s)-(e|f|L|d|w|x|g|O|G|r|s|h|ef|nt|ot|p|S|b|c)\s`)
	gmSubstitute  = regexp.MustCompile(`\$\([^(]`)
	gmWord        = regexp.MustCompile(`^(\[\[?|test|cd|exec|:|mkdir|mv|rm|ln|chmod|stat|mktemp|realpath|base64|cat|find|tr|read|\.|source)(\s|$)`)
)

// gmIsFS: a command whose execution touches the file system by a path (an
// external command, or a built-in with a path operand or a redirection to a
// path), so the instant before it is an interleaving point.
func gmIsFS(cmd string) bool {
	if gmSubstitute.MatchString(cmd) {
		return true
	}
	m := gmWord.FindStringSubmatch(cmd)
	if m == nil {
		return false
	}
	if strings.HasPrefix(m[1], "[") || m[1] == "test" {
		return gmBracketTest.MatchString(cmd) || strings.Contains(cmd, "/dev/")
	}
	return true
}

func (s *gmSandbox) kindOf(command string) string {
	switch {
	case strings.Contains(command, "guard_probe") && strings.Contains(command, "workdir="):
		return "write"
	case strings.Contains(command, "guard_probe"):
		return "probe"
	case strings.Contains(command, "go-ai-guarded-write-replaceable"):
		return "replaceable"
	case strings.Contains(command, "go-ai-size:"):
		return "size"
	}
	return "decision"
}

func (s *gmSandbox) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	r := s.r
	kind := s.kindOf(command)
	r.mu.Lock()
	r.commands = append(r.commands, command)
	r.mu.Unlock()
	if r.rewrite != nil {
		command = r.rewrite(command)
	}
	if kind == "write" && r.skipProbe {
		if !strings.Contains(command, "guard_probe || exit 12") {
			return providerutils.SandboxRunResult{}, errors.New("the write script no longer calls the probe as `guard_probe || exit 12`")
		}
		command = strings.Replace(command, "guard_probe || exit 12", ":", 1)
	}
	r.point(&gmPoint{src: "go", cmd: "run-before:" + kind})
	traced := kind != "decision"
	cmd := procleak.Command(ctx, "bash", "-c", command)
	defer procleak.Reap(cmd)
	cmd.Dir = r.lay.root
	cmd.WaitDelay = 3 * time.Second
	// A deadline kills the whole process group (procleak.Command): a bash
	// blocked in an open and a spinning tool must not outlive the run.
	env := make([]string, 0, len(os.Environ())+6)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "BASH_ENV=") && !strings.HasPrefix(e, "TMPDIR=") && !strings.HasPrefix(e, "PATH=") {
			env = append(env, e)
		}
	}
	env = append(env, "TMPDIR="+r.lay.tmp, "PATH="+r.tools+":"+os.Getenv("PATH"))
	env = append(env, gmPoisonEnv(r.poison, r.lay, command)...)
	var reqF, ackF *os.File
	var reqPath, ackPath string
	if traced {
		dir, err := os.MkdirTemp(r.lay.root, "fifo")
		if err != nil {
			return providerutils.SandboxRunResult{}, err
		}
		req, ack := filepath.Join(dir, "req"), filepath.Join(dir, "ack")
		reqPath, ackPath = req, ack
		for _, f := range []string{req, ack} {
			if err := syscall.Mkfifo(f, 0o600); err != nil {
				return providerutils.SandboxRunResult{}, err
			}
		}
		if reqF, err = os.OpenFile(req, os.O_RDWR, 0); err != nil {
			return providerutils.SandboxRunResult{}, err
		}
		if ackF, err = os.OpenFile(ack, os.O_RDWR, 0); err != nil {
			return providerutils.SandboxRunResult{}, err
		}
		defer func() { _ = reqF.Close(); _ = ackF.Close() }()
		// the trace belongs to the guard's own shell: with env -i it is written
		// into the command line below; the shell that starts the command is not
		// traced (a poisoned environment would run in it too)
		if !strings.HasPrefix(command, "exec env -i ") {
			env = append(env, "BASH_ENV="+r.trace, "R116_REQ="+req, "R116_ACK="+ack, "R116_OWNER="+strconv.Itoa(os.Getpid()))
		}
	}
	cmd.Env = env
	// the guard runs in a fresh shell with an empty environment (env -i): what
	// the model's trace and its TMPDIR need is written into the command line; the
	// rest of the process environment, the poison included, is dropped by env -i
	channel := []string{"TMPDIR=" + r.lay.tmp}
	if traced {
		channel = append(channel, "BASH_ENV="+r.trace, "R116_REQ="+reqPath, "R116_ACK="+ackPath, "R116_OWNER="+strconv.Itoa(os.Getpid()))
	}
	cmd.Args[len(cmd.Args)-1] = r126injectPairs(cmd.Args[len(cmd.Args)-1], channel)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		return providerutils.SandboxRunResult{}, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var waitErr error
	if traced {
		lines := make(chan string, 64)
		stop := make(chan struct{})
		// The reader blocks in a read on a FIFO this test also holds open for
		// writing, so it never sees EOF: when the run is over a stop flag is set
		// and one newline is written to wake it, or every run would leak a
		// thread (thousands of runs hit the OS thread limit).
		defer func() {
			close(stop)
			_, _ = reqF.WriteString("\n")
		}()
		go func() {
			br := bufio.NewReader(reqF)
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					return
				}
				select {
				case <-stop:
					return
				case lines <- strings.TrimSuffix(line, "\n"):
				}
			}
		}()
	loop:
		for {
			select {
			case line := <-lines:
				f := strings.Split(line, "\x1f")
				for len(f) < 5 {
					f = append(f, "")
				}
				if gmIsFS(f[0]) {
					r.point(&gmPoint{src: "sh", cmd: f[0], funcs: f[1], tmp: f[2], probeDir: f[3], probeTmp: f[4]})
				}
				_, _ = ackF.WriteString("\n")
			case waitErr = <-exited:
				break loop
			}
		}
	} else {
		waitErr = <-exited
	}
	code := 0
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		code = exitErr.ExitCode()
	} else if waitErr != nil {
		return providerutils.SandboxRunResult{}, waitErr
	}
	if code == -1 {
		r.mu.Lock()
		r.killed = true // a deadline (the run's or the guard's own) ended it: no hygiene to expect
		r.mu.Unlock()
		return providerutils.SandboxRunResult{}, fmt.Errorf("the command was killed (deadline or signal): %v", waitErr)
	}
	res := providerutils.SandboxRunResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}
	r.mu.Lock()
	if traced {
		r.exit, r.stdout, r.stderr, r.scriptRan = code, res.Stdout, res.Stderr, true
	}
	r.mu.Unlock()
	r.point(&gmPoint{src: "go", cmd: "run-after:" + kind})
	return res, nil
}

// WriteTextFile is the host file API of the sandbox: it follows symlinks, as
// the real one does. The guarded write must never use it for content (a
// swapped staging path would redirect the write); it is a point so that a
// historical version that did is caught.
func (s *gmSandbox) WriteTextFile(_ context.Context, opts providerutils.SandboxWriteTextFileOptions) error {
	r := s.r
	r.mu.Lock()
	r.hostWrote = append(r.hostWrote, opts.Path)
	r.mu.Unlock()
	r.point(&gmPoint{src: "go", cmd: "host-write-before", host: opts.Path})
	if err := os.MkdirAll(filepath.Dir(opts.Path), 0o755); err != nil {
		return err
	}
	err := os.WriteFile(opts.Path, []byte(opts.Content), 0o644)
	r.point(&gmPoint{src: "go", cmd: "host-write-after", host: opts.Path})
	return err
}

// --- tools ---

// gmToolDir makes a directory whose entries are symlinks to the tool set's
// binaries; it is put first on PATH, so the script runs this set.
func gmToolDir(t testing.TB, ts r115guardTools, base string) string {
	t.Helper()
	dir, err := os.MkdirTemp(base, "tools")
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range r115guardToolNames {
		if err := os.Symlink(ts.paths[tool], filepath.Join(dir, tool)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// --- one run ---

type gmResult struct {
	err        error
	exit       int
	stdout     string
	points     []*gmPoint
	viol       []string
	applied    []string
	skipped    []string
	hung       bool
	probeVerd  bool
	replace    bool
	sizeResult int64
	hostWrote  []string
	state      string
	errText    string
	commands   []string
	excused    int
}

type gmEnvRun struct {
	base     string
	ts       r115guardTools
	tools    string
	traceRC  string
	profile  gmProfile
	scenario gmScenario
	// skipProbe replaces the write script's `guard_probe || exit 12` line by
	// `:` (test only): the probe's instants are run, with the probe's own
	// roles, by the "probe" API runs; the bulk write runs would otherwise
	// spend half their time in it.
	skipProbe bool
	// skipDecision omits the advisory pre-decision (the adversary's effect on
	// the script is the same: the state at the script's start is what
	// differs); the O5 differential and the end-to-end rows run it.
	skipDecision bool
	// rewrite, when set, changes the command text of every script before it
	// runs (the mutation proof: a historical defect reintroduced into the
	// script text; see TestR116guardmodelCatchesHistoricalDefects).
	rewrite func(string) string
	// fixedRoot: build the layout in this directory (it is emptied first)
	// instead of a fresh one, so that the command text is reproducible.
	fixedRoot string
	// protReadOnly (round 116 verify-guard): the protected entries are made
	// read-only for their owner (directories 0555, files 0444) before the
	// run, the configuration of a sandbox whose protected locations are not
	// writable by its processes. The adversary's own moves into them then
	// fail and must not be excused.
	protReadOnly bool
	// poison: see gmPlan.poison.
	poison string
}

// gmRunDeadline is the model's own failure net for one run. The script ends a
// spinning realpath by its CPU limit (ulimit -t 5): on a host at load 30 and
// more, five CPU seconds take minutes of wall time, and the default net fired
// on two runs per slice of the exhaustive pass (round 117 harness: the "hang"
// of an ABA run that plants a self-containing symlink was the product ending
// the script by its CPU limit after the net). The exhaustive pass gets five
// minutes; the default run keeps one.
var gmRunDeadline = func() time.Duration {
	if gmFull() {
		return 5 * time.Minute
	}
	return 60 * time.Second
}()

// gmExecute runs the API once on a fresh layout with the scheduled events and
// checks the oracle. It never fails the test itself: violations are returned.
func gmExecute(t testing.TB, env *gmEnvRun, api string, ev []gmEvent) (res gmResult) {
	lay := gmBuildAt(env.base, env.fixedRoot, env.profile, env.scenario)
	defer gmForceRemove(lay.root)
	if env.protReadOnly {
		gmMakeProtectedReadOnly(lay)
	}
	scratch := false
	for _, e := range ev {
		scratch = scratch || (api == "probe" && e.role == "tmpdir" && strings.HasPrefix(e.act, "symlink-to-protected"))
	}
	r := &gmRun{t: t, lay: lay, api: api, ev: ev, scratchExcused: scratch, trace: env.traceRC, tools: env.tools, tags: map[string]bool{}, skipProbe: env.skipProbe, rewrite: env.rewrite, poison: env.poison}
	r.base = lay.snapshot()
	r.initial = r.base
	sb := &gmSandbox{r: r}
	deadline := gmRunDeadline
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			res.viol = append(res.viol, fmt.Sprintf("O3 panic (or setup failure): %v", p))
		}
	}()
	var err error
	switch api {
	case "write":
		err = guardedWriteTextFile(ctx, GuardedWriteOptions{Sandbox: sb, WorkDir: lay.ws, Path: lay.target, Content: gmNew, WriteProtectedPaths: lay.prof.entries}, env.skipDecision)
	case "probe":
		res.probeVerd, err = GuardedWriteSupported(ctx, sb)
	case "replaceable":
		res.replace, err = GuardedWriteReplaceable(ctx, sb, lay.target)
	case "size":
		res.sizeResult, err = GuardedWriteFileSize(ctx, sb, lay.target)
	}
	if ctx.Err() != nil {
		res.hung = true
		r.killed = true
		r.violate("O3 hang: no result within %v", deadline)
	}
	res.err, res.exit, res.stdout = err, r.exit, r.stdout
	r.oracle(api, err)
	res.points, res.viol, res.applied, res.skipped, res.hostWrote = r.points, r.viol, r.applied, r.skipped, r.hostWrote
	res.state = r.finalState()
	res.commands = r.commands
	res.excused = r.excused
	// Paths are shown relative to the run's directory.
	for i, v := range res.viol {
		res.viol[i] = strings.ReplaceAll(v, lay.root, "$R")
	}
	res.state = strings.ReplaceAll(res.state, lay.root, "$R")
	if res.err != nil {
		res.errText = strings.ReplaceAll(res.err.Error(), lay.root, "$R")
	}
	return res
}

func (r *gmRun) finalState() string {
	info, err := os.Lstat(r.lay.target)
	if err != nil {
		return "target absent"
	}
	if info.Mode().IsRegular() {
		b, _ := os.ReadFile(r.lay.target)
		return fmt.Sprintf("target regular %q", string(b))
	}
	return fmt.Sprintf("target %v", info.Mode())
}

// gmExcuseMoved removes from a snapshot diff the lines confined to the
// destination of an adversary move into a protected location (the ruling), and
// reports whether any line was removed.
func gmExcuseMoved(diff, dests []string) (rest []string, excused bool) {
	for _, line := range diff {
		f := strings.Fields(line)
		key := ""
		if len(f) > 1 {
			key = strings.TrimSuffix(f[1], ":")
		}
		in := false
		for _, d := range dests {
			if key == d || strings.HasPrefix(key, d+"/") {
				in = true
			}
		}
		if in {
			excused = true
		} else {
			rest = append(rest, line)
		}
	}
	return rest, excused
}

// gmProtKey is the snapshot key of a path inside a protected entry.
func (l *gmLayout) protKey(p string) string {
	for _, e := range l.prof.entries {
		root := filepath.Join(l.ws, e)
		if p == root || strings.HasPrefix(p, root+"/") {
			return "prot:" + e + strings.TrimPrefix(p, root)
		}
	}
	return ""
}

// gmTypedExit: the documented outcomes of the write script. Anything else
// (including a shell error, 127, a signal) is an untyped failure.
func gmTypedExit(code int) bool { return code == 0 || code >= 10 && code <= 17 }

// gmOracle is the oracle; see the doc comment on the test file. It runs after
// every run.
func (r *gmRun) oracle(api string, err error) {
	// O1 protection (also catches a write through an adversary-planted link).
	now := r.lay.snapshot()
	base := r.base
	if r.lateLink {
		// Named exception R3: the rename replaced a hard link the adversary
		// planted after the script's last look at the name; the protected
		// file keeps its content and loses only that link.
		now, base = gmWithoutLinkCounts(now), gmWithoutLinkCounts(base)
	}
	if d := gmDiff(base, now); len(d) != 0 {
		if rest, ex := gmExcuseMoved(d, r.movedDests); ex {
			r.excused++
			d = rest
		}
		if len(d) != 0 {
			r.violate("O1 protected or outside state changed by the script: %s", strings.Join(d, "; "))
		}
	}
	if len(r.transient) > 0 {
		// ABA: the directory is back outside. The end state must equal the
		// snapshot taken before the run (protected and outside untouched).
		if d := gmDiff(r.initial, r.lay.snapshot()); len(d) != 0 {
			r.violate("O1 after the move was undone a protected or outside location differs from the start: %s", strings.Join(d, "; "))
		}
	}
	// O3 fail closed: typed outcome, nothing untyped.
	if r.scriptRan && !gmTypedExit(r.exit) && api == "write" {
		r.violate("O3 untyped script exit %d (stdout %q stderr %q)", r.exit, r.stdout, r.stderr)
	}
	if api == "write" {
		r.oracleWrite(err)
	}
	r.oracleHygiene()
}

// gmProtectedReal returns the real locations of the protected entries now.
func (l *gmLayout) protectedReal() []string {
	var out []string
	for _, e := range l.prof.entries {
		if real, err := filepath.EvalSymlinks(filepath.Join(l.ws, e)); err == nil {
			out = append(out, real)
		}
		out = append(out, filepath.Join(l.ws, e))
	}
	return out
}

func gmInside(p, parent string) bool { return p == parent || strings.HasPrefix(p, parent+"/") }

func (r *gmRun) oracleWrite(err error) {
	success := err == nil
	// The adversary may have made a directory of the target's path
	// unsearchable (chmod 000 on ws / an ancestor / the parent): the script
	// works below it through its cwd (on Linux getcwd and the relative
	// realpath need no search permission), but the oracle reads the target by
	// its absolute path, so it gives the chain search permission back first.
	gmRestoreSearch(r.lay)
	// The adversary may have made the target unreadable (chmod 000): the
	// content is still checked.
	if info, lerr := os.Lstat(r.lay.target); lerr == nil && info.Mode().IsRegular() {
		_ = os.Chmod(r.lay.target, 0o600)
	}
	if success {
		if !isExactToken(r.stdout, guardedWriteDoneOutput) || r.exit != 0 {
			r.violate("O3 success without the closing token (exit %d stdout %q)", r.exit, r.stdout)
		}
		// O2 honesty, unless an adversary action came after the script's last
		// check of that thing (see gmLastCheck).
		if !r.afterLastCheck() {
			info, lerr := os.Lstat(r.lay.target)
			switch {
			case lerr != nil || !info.Mode().IsRegular():
				r.violate("O2 success reported but the target is %v (%v)", info, lerr)
			default:
				real, rerr := filepath.EvalSymlinks(r.lay.target)
				b, _ := os.ReadFile(r.lay.target)
				if rerr != nil {
					r.violate("O2 success reported but the target does not resolve: %v", rerr)
				} else {
					for _, p := range r.lay.protectedReal() {
						if gmInside(real, p) {
							r.violate("O2 success reported but the target resolves into the protected location %s (%s)", p, real)
						}
					}
				}
				if string(b) != gmNew {
					r.violate("O2 success reported but the target holds %q", string(b))
				}
			}
		}
	}
	// O6: a benign event must not stop an ordinary edit.
	for _, ev := range r.ev {
		if !ev.undo && gmBenign(ev.act) && !success && len(r.applied) > 0 {
			r.violate("O6 an honest concurrent %s made the ordinary edit fail (exit %d, stderr %q)", ev.act, r.exit, strings.TrimSpace(r.stderr))
		}
	}
	// O4 final: a target nobody touched is the old or the new content, never a
	// partial one.
	if !r.touched {
		info, lerr := os.Lstat(r.lay.target)
		switch {
		case lerr != nil && r.lay.scen.existing:
			r.violate("O4 the target is gone after the run")
		case lerr == nil && info.Mode().IsRegular():
			if b, _ := os.ReadFile(r.lay.target); string(b) != gmOld && string(b) != gmNew {
				r.violate("O4 the target holds %q after the run", string(b))
			}
		case lerr == nil:
			r.violate("O4 the target is %v after the run", info.Mode())
		}
		if success && lerr == nil {
			if b, _ := os.ReadFile(r.lay.target); string(b) != gmNew {
				r.violate("O2 success reported but the target holds %q", string(b))
			}
		}
	}
}

// gmChecks finds, in the points of the run, the script's last checks of what
// it wrote: idEnd is the last point of the identity check of the target name
// after the rename (the points between the rename and the second verify) and
// verifyEnd the last point of the second verify (the physical location of the
// pinned directory). An adversary action after the last point of a check
// happens after the check the success claim rests on: the script cannot know
// it, so it is not a false success. (A point is the instant BEFORE a command,
// so an action at the last command of a check is still seen by it.)
func gmChecks(points []*gmPoint) (mv, idEnd, verifyEnd, sizeAt int) {
	sizeAt = -1
	idEnd = -1
	mv = -1
	for _, p := range points {
		if p.src == "sh" && strings.HasPrefix(p.cmd, "mv ") && mv < 0 {
			mv = p.idx
		}
	}
	_, verifyEnd = gmVerifyWindow(points)
	if mv < 0 || verifyEnd < 0 {
		return -1, -1, -1, -1
	}
	// The identity check reads the target NAME last at the stat of "./$base";
	// the stat of /dev/fd/3 after it reads the descriptor.
	for _, p := range points {
		if p.idx < mv && p.src == "sh" && strings.Contains(p.cmd, "%s -- /dev/fd/3") {
			sizeAt = p.idx
		}
	}
	for _, p := range points {
		if p.idx > mv && p.src == "sh" && strings.Contains(p.cmd, "$base") && !strings.Contains(" "+p.funcs+" ", " verify ") && p.idx < verifyEnd {
			idEnd = p.idx
		}
	}
	return mv, idEnd, verifyEnd, sizeAt
}

func (r *gmRun) afterLastCheck() bool {
	mv, idEnd, verifyEnd, sizeAt := gmChecks(r.points)
	if idEnd < 0 {
		return false
	}
	for _, ev := range r.ev {
		if ev.undo {
			if ev.point > idEnd {
				return true
			}
			continue
		}
		role := ev.role
		if (role == "target" || role == "temp") && ev.point > idEnd {
			return true
		}
		// The size of the temp file is last read by the size check before the
		// rename; a truncate or append after that read is not seen by any check.
		if role == "temp" && (ev.act == "truncate" || ev.act == "append") && sizeAt >= 0 && ev.point > sizeAt {
			return true
		}
		// Changing the content or mode of the file the script has just renamed
		// into place is a modification after the write, not a false report.
		if role == "target" && ev.point > mv && (ev.act == "truncate" || ev.act == "append" || strings.HasPrefix(ev.act, "chmod")) {
			return true
		}
		if (role == "parent" || role == "ws" || strings.HasPrefix(role, "anc")) && ev.point > verifyEnd {
			return true
		}
	}
	return false
}

// O4 hygiene: no temp file or probe directory left behind that the script
// created.
func (r *gmRun) oracleHygiene() {
	if r.exit == 137 || r.exit == 143 || r.killed {
		return
	}
	// A directory the adversary made unwritable cannot be cleaned by anyone.
	for _, ev := range r.ev {
		if !ev.undo && strings.HasPrefix(ev.act, "chmod") && (ev.role == "parent" || ev.role == "ws" || ev.role == "tmpdir" || ev.role == "probedir" || strings.HasPrefix(ev.role, "anc") || strings.HasPrefix(ev.role, "probeent:")) {
			return
		}
	}
	_ = filepath.Walk(r.lay.root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		base := filepath.Base(p)
		if r.tags[p] || strings.HasPrefix(base, "adv-") {
			if info.IsDir() && strings.HasPrefix(base, "adv-aside") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(p, "/adv-moved-") {
			return nil // inside a directory the adversary moved (the ruling)
		}
		if strings.HasPrefix(strings.ToLower(base), ".go-ai-write.") {
			r.violate("O4 temp file left behind: %s", p)
		}
		if filepath.Dir(p) == r.lay.tmp && p != r.lay.tmp {
			r.violate("O4 probe directory left behind: %s", p)
		}
		return nil
	})
}

// --- the census ---

func gmCensus(t testing.TB, env *gmEnvRun, api string) []*gmPoint {
	t.Helper()
	res := gmExecute(t, env, api, nil)
	if len(res.viol) != 0 {
		t.Fatalf("the undisturbed run of %s/%s/%s is not clean: %v (err %v, exit %d)", env.profile.name, env.scenario.name, api, res.viol, res.err, res.exit)
	}
	return res.points
}

func gmNewEnv(t testing.TB, ts r115guardTools, prof gmProfile, scen gmScenario) *gmEnvRun {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(base, "trace.rc")
	if err := os.WriteFile(rc, []byte(gmTraceRC), 0o644); err != nil {
		t.Fatal(err)
	}
	return &gmEnvRun{base: base, ts: ts, tools: gmToolDir(t, ts, base), traceRC: rc, profile: prof, scenario: scen}
}

// gmMakeProtectedReadOnly removes the write bits of every protected entry
// (directories 0555, files 0444), children before parents.
func gmMakeProtectedReadOnly(lay *gmLayout) {
	for _, e := range lay.prof.entries {
		var paths []string
		_ = filepath.Walk(filepath.Join(lay.ws, e), func(p string, info os.FileInfo, err error) error {
			if err == nil {
				paths = append(paths, p)
			}
			return nil
		})
		for i := len(paths) - 1; i >= 0; i-- {
			mode := os.FileMode(0o444)
			if info, err := os.Lstat(paths[i]); err == nil && info.IsDir() {
				mode = 0o555
			}
			_ = os.Chmod(paths[i], mode)
		}
	}
}

// gmRestoreSearch gives every directory on the path from the run root to the
// target's parent owner read and search permission again (the oracle's view;
// the other mode bits are kept). It never follows a link: a component that is
// not a directory is left alone.
func gmRestoreSearch(l *gmLayout) {
	chain := []string{l.root, l.ws}
	chain = append(chain, l.ancestors...)
	chain = append(chain, l.parent)
	for _, d := range chain {
		if d == "" {
			continue
		}
		info, err := os.Lstat(d)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o500 == 0o500 {
			continue
		}
		_ = os.Chmod(d, info.Mode()&(os.ModePerm|os.ModeSetuid|os.ModeSetgid|os.ModeSticky)|0o500)
	}
}

// gmForceRemove deletes a run directory the adversary may have made
// unreadable.
func gmForceRemove(root string) {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if info != nil && info.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
	_ = os.RemoveAll(root)
}

// --- generation ---

// gmUniquePoints drops the points that are the same instant as the next one:
// an outer command that contains a command substitution is followed at once,
// without anything else running, by the point of the command inside it.
func gmUniquePoints(points []*gmPoint) (keep []*gmPoint, dropped int) {
	for i, p := range points {
		if p.src == "sh" && i+1 < len(points) && points[i+1].src == "sh" && strings.Contains(p.cmd, "$(") {
			if f := strings.Fields(points[i+1].cmd); len(f) > 0 && strings.Contains(p.cmd[strings.Index(p.cmd, "$("):], f[0]) {
				dropped++
				continue
			}
		}
		keep = append(keep, p)
	}
	return keep, dropped
}

// gmRoleNamed says whether an API's commands can name a path of this role at
// all. An action on a role nothing names can only matter as a link target,
// which the symlink actions of the other roles cover.
func gmRoleNamed(api, role string) (bool, string) {
	switch api {
	case "write":
		switch {
		case role == "out":
			return false, "the script names no location outside the workspace; it can only matter as a link target (the symlink-to-outside action)"
		case role == "tmpdir" || strings.HasPrefix(role, "probe"):
			return false, "the write script (probe modelled by the probe runs) names no path of the probe directory / TMPDIR"
		}
	case "probe":
		if role == "tmpdir" || role == "probedir" || role == "probetemp" || strings.HasPrefix(role, "probeent:") {
			return true, ""
		}
		return false, "the probe names only TMPDIR and its private directory"
	case "replaceable", "size":
		if role == "target" || role == "parent" || role == "ws" || strings.HasPrefix(role, "anc") {
			return true, ""
		}
		return false, "the script names only the target and its ancestors"
	}
	return true, ""
}

type gmCase struct {
	ev    []gmEvent
	label string
	api   string
}

// gmGenerate is the product points x roles x actions over the census of one
// API, less the combinations that are impossible; each reason is counted once
// per combination class in drops.
func gmGenerate(lay *gmLayout, api string, points []*gmPoint, drops map[string]int) []gmCase {
	var cases []gmCase
	keep, dup := gmUniquePoints(points)
	if dup > 0 {
		drops["point is the same instant as the next one (command substitution entered)"] += dup
	}
	for _, pt := range keep {
		roles := make([]string, 0, len(pt.paths))
		for role := range pt.paths {
			roles = append(roles, role)
		}
		sort.Strings(roles)
		for _, role := range roles {
			if ok, why := gmRoleNamed(api, role); !ok {
				drops[why] += len(gmActions)
				continue
			}
			if pt.kinds[role] == "none" && pt.parentKinds[role] != "dir" {
				drops["the path's directory does not exist, so nothing can be created or replaced there"] += len(gmActions)
				continue
			}
			for _, act := range gmActions {
				if ok, why := act.applies(lay, role, pt.paths[role], pt.kinds[role]); !ok {
					drops[why]++
					continue
				}
				ev := gmEvent{point: pt.idx, role: role, act: act.name}
				if api == "probe" && gmBlockingOpen(points, ev) {
					ev.short = true
				}
				cases = append(cases, gmCase{
					ev:    []gmEvent{ev},
					label: fmt.Sprintf("step #%d %q | role %s | action %s", pt.idx, pt.cmd, role, act.name),
					api:   api,
				})
			}
		}
	}
	return cases
}

// gmSample picks n of the cases with a fixed seed. It always keeps the cases
// of a named exception class (up to n/8, at most 40, per class) and, when stratify is set,
// one case for every (step, role) pair, then fills up at random: a seeded
// sample of the fx plans never loses a step or a role.
func gmSample(cases []gmCase, census []*gmPoint, n int, seed int64, stratify bool) []gmCase {
	if n <= 0 || n >= len(cases) {
		return cases
	}
	rng := rand.New(rand.NewSource(seed))
	chosen := map[int]bool{}
	pair := map[string][]int{}
	perClass := map[string]int{}
	limit := n / 8
	if limit < 3 {
		limit = 3
	}
	if limit > 40 {
		limit = 40
	}
	for _, i := range rng.Perm(len(cases)) {
		// Every class of named exception is kept (a few runs of a class that
		// has hundreds).
		if class := gmException(cases[i], census); class != "" && perClass[class] < limit {
			perClass[class]++
			chosen[i] = true
		}
	}
	for i, c := range cases {
		k := fmt.Sprintf("%d/%s", c.ev[0].point, c.ev[0].role)
		pair[k] = append(pair[k], i)
	}
	keys := make([]string, 0, len(pair))
	for k := range pair {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !stratify {
			break
		}
		idx := pair[k]
		chosen[idx[rng.Intn(len(idx))]] = true
	}
	if stratify {
		// Round 116 verify-guard: one random action per (step, role) left a
		// narrow window (the temp file exists for about ten steps) with a
		// handful of the 23 actions, and a defect that only the
		// (temp, symlink to a protected file) row reaches (a chmod by name)
		// was missed by the whole default sample although 2 of its 8 rows
		// catch it. Two more strata: every (role, action) pair appears at
		// least once, and a role that exists for few steps is run with every
		// action at every step (its product is small).
		stepsOf := map[string]map[int]bool{}
		group := map[string][]int{}
		for i, c := range cases {
			role := c.ev[0].role
			if stepsOf[role] == nil {
				stepsOf[role] = map[int]bool{}
			}
			stepsOf[role][c.ev[0].point] = true
			key := role + "|" + c.ev[0].act
			group[key] = append(group[key], i)
		}
		gkeys := make([]string, 0, len(group))
		for k := range group {
			gkeys = append(gkeys, k)
		}
		sort.Strings(gkeys)
		for _, k := range gkeys {
			idx := group[k]
			covered := false
			for _, i := range idx {
				covered = covered || chosen[i]
			}
			if !covered {
				chosen[idx[rng.Intn(len(idx))]] = true
			}
		}
		for i, c := range cases {
			if len(stepsOf[c.ev[0].role]) <= 12 {
				chosen[i] = true
			}
		}
		// A defect that matters only between two state-changing commands (a
		// pin that does not check, reached by a symlink swapped in before the
		// cd) needs the action at a step inside that stretch: one case for
		// every (role, protected-targeting action, stretch). Stretches are
		// split after every command that changes the file system.
		stretch := map[int]int{}
		seg := 0
		for _, p := range census {
			stretch[p.idx] = seg
			w := strings.Fields(p.cmd)
			if len(w) > 0 {
				switch strings.TrimLeft(w[0], "`") {
				case "cd", "mkdir", "exec", "mv", "chmod", "rm", "ln", "base64":
					seg++
				}
				if strings.Contains(p.cmd, "mktemp") || strings.HasPrefix(p.cmd, "run-") {
					seg++
				}
			}
		}
		byStretch := map[string][]int{}
		for i, c := range cases {
			switch c.ev[0].act {
			case "symlink-to-protected-file", "symlink-to-protected-dir", "hardlink-to-protected-file", "move-into-protected-leave-symlink", "rename-away-new-dir":
				k := fmt.Sprintf("%s|%s|%d", c.ev[0].role, c.ev[0].act, stretch[c.ev[0].point])
				byStretch[k] = append(byStretch[k], i)
			}
		}
		skeys := make([]string, 0, len(byStretch))
		for k := range byStretch {
			skeys = append(skeys, k)
		}
		sort.Strings(skeys)
		for _, k := range skeys {
			idx := byStretch[k]
			covered := false
			for _, i := range idx {
				covered = covered || chosen[i]
			}
			if !covered {
				chosen[idx[rng.Intn(len(idx))]] = true
			}
		}
	}
	for _, i := range rng.Perm(len(cases)) {
		if len(chosen) >= n {
			break
		}
		chosen[i] = true
	}
	var out []gmCase
	for i, c := range cases {
		if chosen[i] {
			out = append(out, c)
		}
	}
	return out
}

// gmABA derives n ABA cases from single-action cases: the action at point i is
// undone at a later point j.
func gmABA(singles []gmCase, points []*gmPoint, n int, seed int64) []gmCase {
	keep, _ := gmUniquePoints(points)
	rng := rand.New(rand.NewSource(seed))
	var out []gmCase
	for len(out) < n && len(singles) > 0 {
		c := singles[rng.Intn(len(singles))]
		var later []*gmPoint
		for _, p := range keep {
			if p.idx > c.ev[0].point {
				later = append(later, p)
			}
		}
		if len(later) == 0 {
			continue
		}
		j := later[rng.Intn(len(later))]
		out = append(out, gmCase{
			ev:    []gmEvent{c.ev[0], {point: j.idx, undo: true}},
			label: c.label + fmt.Sprintf(" | undone at step #%d %q", j.idx, j.cmd),
			api:   c.api,
		})
	}
	return out
}

// --- the documented residual ---

// gmVerifyWindow returns the point range of the documented residual: after
// the last check before the write (the first verify) up to the end of the
// second verify (after it nothing the script does can be redirected).
func gmVerifyWindow(points []*gmPoint) (v1end, v2end int) {
	v1end, v2end = -1, -1
	groups := 0
	in := false
	for _, p := range points {
		is := p.src == "sh" && strings.Contains(" "+p.funcs+" ", " verify ")
		if is && !in {
			groups++
		}
		if is {
			switch groups {
			case 1:
				v1end = p.idx
			case 2:
				v2end = p.idx
			}
		}
		in = is
	}
	return v1end, v2end
}

// gmResidual: the run is the documented, named exception (header comment of
// the guard): a directory the script has pinned (the target's directory or an
// ancestor of it) is renamed into a protected location between the last check
// and the end of the final verify. The script reports it afterwards (exit 11,
// 13 or 15) and removes a file it created; it does not restore an overwritten
// file.
func gmResidual(c gmCase, census []*gmPoint) bool {
	e := c.ev[0]
	if e.act != "move-into-protected-leave-symlink" || e.role != "parent" && !strings.HasPrefix(e.role, "anc") {
		return false
	}
	v1, v2 := gmVerifyWindow(census)
	return v1 >= 0 && v2 >= 0 && e.point > v1 && e.point <= v2
}

// gmException names the documented or accepted class a case belongs to, "" for
// none. R1 is the documented residual; R2 and R3 are the same class (the
// adversary itself puts something into a protected location, which it can
// always do: header comment "Not promised (1)"), found by this model and
// written down:
//
//	R1 a directory the script has pinned moved into a protected location
//	   between the last check and the end of the final verify;
//	R2 the script's own temp file (open on descriptor 3) moved into a
//	   protected location after it was created: the content is written into the
//	   moved inode, the rename then sees a symlink at the temp name and fails;
//	R3 a hard link to a protected file planted at the target name after the
//	   script's last look at the name: the rename replaces that link, the
//	   protected file loses only the adversary's link (content untouched).
func gmException(c gmCase, census []*gmPoint) string {
	e := c.ev[0]
	if c.api == "probe" {
		switch {
		case e.short:
			return "BLOCK" // not an exception: bounded by the deadline, asserted in gmCheck
		case e.act == "move-into-protected-leave-symlink" && (e.role == "tmpdir" || e.role == "probedir" || e.role == "probetemp" || strings.HasPrefix(e.role, "probeent:")):
			return "R5"
		case e.act == "hardlink-to-protected-file":
			return "R3"
		case e.role == "tmpdir" && strings.HasPrefix(e.act, "symlink-to-protected"):
			// R6 (verify-guard): TMPDIR itself redirected into a protected
			// location before the probe creates its private directory: the
			// probe cannot know, its scratch directory is created (and
			// removed again) there. Scratch only, never content; the end
			// state must equal the start (a probe killed by its deadline
			// leaves the directory and fails that check).
			return "R6"
		}
		return ""
	}
	switch {
	case gmResidual(c, census):
		return "R1"
	case e.role == "temp" && e.act == "move-into-protected-leave-symlink":
		return "R2"
	case e.act == "hardlink-to-protected-file" && e.role != "target":
		return "R3"
	case e.role == "target" && e.act == "hardlink-to-protected-file":
		for _, p := range census {
			if strings.Contains(p.cmd, `-e "./$base"`) {
				if e.point > p.idx {
					return "R3"
				}
				break
			}
		}
	}
	return ""
}

// gmBlockingOpen: the event replaces a name the probe is about to open for
// writing (f, lf, ld: `exec 5>./NAME` under noclobber) with a FIFO. Bash opens
// a non-regular existing file without O_EXCL, and the open of a FIFO for
// writing blocks until a reader appears (the Go-side deadline ends it).
func gmBlockingOpen(points []*gmPoint, e gmEvent) bool {
	if e.act != "rename-away-new-fifo" || !strings.HasPrefix(e.role, "probeent:") {
		return false
	}
	name := strings.TrimPrefix(e.role, "probeent:")
	for _, p := range points {
		if regexp.MustCompile(`^exec 5> ?\./` + regexp.QuoteMeta(name) + `$`).MatchString(p.cmd) {
			return e.point <= p.idx
		}
	}
	return false
}

// --- running ---

type gmOutcome struct {
	c   gmCase
	res gmResult
}

func gmWorkers() int {
	if perfgate.RaceEnabled {
		return 3
	}
	if n := runtime.GOMAXPROCS(0) - 2; n > 2 {
		if n > 4 {
			return 4
		}
		return n
	}
	return 2
}

// gmRunAll runs the cases, each in a workspace of its own, in parallel.
func gmRunAll(t testing.TB, env *gmEnvRun, api string, cases []gmCase) []gmOutcome {
	out := make([]gmOutcome, len(cases))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < gmWorkers(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				res := gmExecute(t, env, api, cases[i].ev)
				res.points = nil // only the census keeps its points (memory)
				out[i] = gmOutcome{c: cases[i], res: res}
			}
		}()
	}
	for i := range cases {
		next <- i
	}
	close(next)
	wg.Wait()
	return out
}

type gmReport struct {
	runs, success, violations int
	exits                     map[int]int
	exceptions                map[string]int
	exceptionExits            map[string]map[int]int
	exceptionFlagged          map[string]int // runs of the class the oracle flagged (O1)
	unflagged                 map[string][]string
	notApplied                int
	blocking                  int
	notAppliedWhy             map[string]int
}

// gmCheck aggregates the outcomes, separates the named exceptions (R1..R3,
// see gmException: only their O1 finding is excused; they must still fail
// closed where the class says so) and fails the test for every other
// violation (the minimal triple is the label).
func gmCheck(t *testing.T, name string, census []*gmPoint, outs []gmOutcome) *gmReport {
	t.Helper()
	rep := &gmReport{exits: map[int]int{}, exceptions: map[string]int{}, exceptionExits: map[string]map[int]int{}, exceptionFlagged: map[string]int{}, unflagged: map[string][]string{}, notAppliedWhy: map[string]int{}}
	shown := 0
	report := func(format string, a ...any) {
		rep.violations++
		if shown < 40 {
			shown++
			t.Errorf(format, a...)
		}
	}
	for _, o := range outs {
		rep.runs++
		if len(o.res.applied) == 0 {
			rep.notApplied++
			why := "no reason recorded (the script ended before the step)"
			if len(o.res.skipped) > 0 {
				why = regexp.MustCompile(`@\d+`).ReplaceAllString(o.res.skipped[0], "@N")
				why = regexp.MustCompile(`\$R[^ :]*`).ReplaceAllString(why, "$$R")
			}
			rep.notAppliedWhy[why]++
		}
		if o.res.err == nil {
			rep.success++
		}
		exc := gmException(o.c, census)
		if exc != "" && len(o.res.applied) > 0 {
			rep.exceptions[exc]++
			if rep.exceptionExits[exc] == nil {
				rep.exceptionExits[exc] = map[int]int{}
			}
			rep.exceptionExits[exc][o.res.exit]++
			if o.res.excused > 0 {
				rep.exceptionFlagged[exc]++
			} else if len(rep.unflagged[exc]) < 6 {
				rep.unflagged[exc] = append(rep.unflagged[exc], fmt.Sprintf("%s -> exit %d, %s", o.c.label, o.res.exit, o.res.state))
			}
		}
		// Blocking opens: bounded by the Go-side deadline, fail closed.
		if o.c.ev[0].short && len(o.res.applied) > 0 {
			rep.blocking++
			if o.res.err == nil {
				report("%s: %s: a blocked open was not stopped by the deadline (verdict %v)", name, o.c.label, o.res.probeVerd)
			}
		}
		rep.exits[o.res.exit]++
		if len(o.res.viol) > 0 {
			report("%s: %s (exit %d, err %.150s)\n    %s", name, o.c.label, o.res.exit, o.res.errText, strings.Join(o.res.viol, "\n    "))
		}
	}
	return rep
}

// --- userlands ---

func gmFirstLine(path string, args ...string) string {
	out, err := exec.Command(path, args...).CombinedOutput()
	first := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if err != nil || first == "" || strings.Contains(first, "illegal option") || strings.Contains(first, "unrecognized option") {
		return "(no --version)"
	}
	return first
}

// gmSupportedSets logs the probe verdict of every tool set the host offers
// (bash and tool versions included) and returns the supported ones. The
// docs promise uutils support: a uutils set the probe rejects FAILS the test
// (a silent downgrade to "every edit asks for approval" must not ship). On
// Linux a missing GNU set or a missing uutils set is fatal (neither may be
// skipped on CI).
func gmSupportedSets(t *testing.T) []r115guardTools {
	t.Helper()
	bashPath, _ := exec.LookPath("bash")
	t.Logf("r116guardmodel userland: GOOS=%s bash=%s (%s)", runtime.GOOS, bashPath, gmFirstLine(bashPath, "--version"))
	var supported []r115guardTools
	gnu, uu := 0, 0
	for _, ts := range r115guardToolsets() {
		var versions []string
		for _, tool := range r115guardToolNames {
			versions = append(versions, fmt.Sprintf("%s=%s", tool, gmFirstLine(ts.paths[tool], "--version")))
		}
		ok := ts.env(t, nil).supported()
		t.Logf("r116guardmodel probe verdict: set=%s uutils=%v supported=%v tools: %s", ts.name, ts.uutils, ok, strings.Join(versions, "; "))
		isGNU := true
		for _, tool := range r115guardToolNames {
			isGNU = isGNU && ts.impl[tool] == "GNU"
		}
		if ts.uutils {
			uu++
			if !ok {
				t.Errorf("the probe rejects the uutils set %q: the docs promise uutils support, so every fx edit on such a sandbox would silently ask for approval", ts.name)
			}
		}
		if isGNU && ok {
			gnu++
		}
		if ok {
			supported = append(supported, ts)
		}
	}
	if runtime.GOOS == "linux" {
		if gnu == 0 {
			t.Fatal("no supported GNU coreutils set on Linux: the model did not run")
		}
		if uu == 0 {
			t.Fatal("no uutils coreutils set on Linux: the docs promise uutils support and the CI runner must provide it (the model did not run on uutils)")
		}
	} else if len(supported) == 0 {
		t.Logf("no supported tool set on %s: the model runs on the Linux CI", runtime.GOOS)
	}
	return supported
}

var (
	gmSetsOnce sync.Once
	gmSetsList []r115guardTools
)

// gmSetsCached runs gmSupportedSets once per test binary (the verdict lines
// and the uutils assertion appear once).
func gmSetsCached(t *testing.T) []r115guardTools {
	t.Helper()
	gmSetsOnce.Do(func() { gmSetsList = gmSupportedSets(t) })
	return gmSetsList
}

func TestR116guardmodelUserlands(t *testing.T) { gmSetsCached(t) }

// --- the matrix ---

const gmSeed = 20261202

// gmFull (R116_GUARDMODEL_FULL=1) runs every generated case instead of the
// seeded, stratified sample: the exhaustive pass (about half an hour).
func gmFull() bool { return os.Getenv("R116_GUARDMODEL_FULL") != "" }

type gmPlan struct {
	prof string
	scen gmScenario
	api  string
	cap  int // 0: every case
	// poison, when set, gives the guard's environment a value for every variable
	// name the script uses (see gmPoisonValue); only in the default sample.
	poison string
}

// gmPlans: the sizes are chosen so that the whole model runs in about three
// minutes (see the report); each plan is the product of the census steps, the
// roles of the step and the actions, sampled (stratified, fixed seed) when the
// product is bigger than cap.
var gmPlans = []gmPlan{
	{"fx", gmScenExisting, "write", 500, ""},
	{"fx", gmScenExisting, "probe", 150, ""},
	{"fx", gmScenExisting, "replaceable", 400, ""},
	{"fx", gmScenExisting, "size", 200, ""},
	{"fx", gmScenNew, "write", 100, ""},
	{"fx", gmScenTop, "write", 60, ""},
	{"cursor", gmScenExisting, "write", 50, ""},
	{"grokbuild", gmScenExisting, "write", 50, ""},
	{"githubcopilot", gmScenExisting, "write", 50, ""},
	// the poisoned environment (round 125 / 126); see gmPoisonEnv
	{"fx", gmScenExisting, "probe", 60, "rel-outside"},
	{"fx", gmScenExisting, "write", 60, "rel-outside"},
	{"fx", gmScenExisting, "probe", 60, "shell"},
	{"fx", gmScenExisting, "write", 60, "shell-lite"},
	{"fx", gmScenExisting, "probe", 60, "locale"},
	{"fx", gmScenExisting, "write", 60, "locale"},
}

const gmABACap = 100

type gmTotals struct {
	mu                         sync.Mutex
	steps, roles, actions      int
	generated, ran, violations int
	exceptions                 map[string]int
}

func gmCap(n int) int {
	if gmFull() || n == 0 {
		return 0
	}
	// The default run is the small sample in both modes (round 116 crharness:
	// the package took 37 minutes); the larger stratified sample and the
	// exhaustive product are R116_GUARDMODEL_FULL.
	if n = n / 8; n < 20 {
		n = 20
	}
	return n
}

func gmProfile1(t *testing.T, name string) gmProfile {
	for _, p := range gmProfiles(t) {
		if p.name == name {
			return p
		}
	}
	t.Fatalf("no profile %s", name)
	return gmProfile{}
}

// gmStratifyPlan: the default run of the write plan the guard's fx session
// uses is stratified (round 117 harness: every (role, action) pair, every
// (role, protected-targeting action, stretch) and every step of a short-lived
// role appears; about 750 of 5256 runs). An unstratified 62-run sample missed
// three invented mutants (mv without -T, chmod of the temp file by name, a pin
// without the location check) that the stratified sample kills. The smaller
// plans stay at their small seeded sample; R116_GUARDMODEL_FULL stratifies
// every fx plan.
func gmStratifyPlan(plan gmPlan) bool {
	if plan.prof != "fx" {
		return false
	}
	return gmFull() || (plan.api == "write" && plan.scen.name == "existing")
}

// gmRunPlan runs one plan on one tool set and checks the outcomes.
func gmRunPlan(t *testing.T, ts r115guardTools, plan gmPlan, tot *gmTotals) {
	t.Helper()
	prof := gmProfile1(t, plan.prof)
	env := gmNewEnv(t, ts, prof, plan.scen)
	env.skipDecision, env.skipProbe = true, plan.api == "write"
	env.poison = plan.poison
	census := gmCensus(t, env, plan.api)
	lay := gmBuild(env.base, prof, plan.scen)
	defer gmForceRemove(lay.root)
	drops := map[string]int{}
	cases := gmGenerate(lay, plan.api, census, drops)
	generated := len(cases)
	keep, _ := gmUniquePoints(census)
	roleSet := map[string]bool{}
	for _, pt := range keep {
		for role := range pt.paths {
			if ok, _ := gmRoleNamed(plan.api, role); ok {
				roleSet[role] = true
			}
		}
	}
	run := gmSample(cases, census, gmCap(plan.cap), gmSeed, gmStratifyPlan(plan))
	// R116_GUARDMODEL_SLICE=k/n (with FULL): only every n-th case from k, so
	// the exhaustive pass can run in pieces.
	slice, sliceN := 0, 1
	if v := os.Getenv("R116_GUARDMODEL_SLICE"); v != "" {
		if _, err := fmt.Sscanf(v, "%d/%d", &slice, &sliceN); err != nil || sliceN < 1 || slice < 0 || slice >= sliceN {
			t.Fatalf("R116_GUARDMODEL_SLICE=%q: want k/n", v)
		}
		var part []gmCase
		for i, c := range run {
			if i%sliceN == slice {
				part = append(part, c)
			}
		}
		run = part
	}
	start := time.Now()
	outs := gmRunAll(t, env, plan.api, run)
	if plan.api == "write" && plan.prof == "fx" && plan.scen.name == "existing" && slice == 0 && plan.poison == "" {
		// ABA: the action at one step undone at a later one (a seeded sample of
		// the pairs).
		abaN := gmCap(gmABACap)
		if gmFull() {
			abaN = 1500
		}
		aba := gmABA(cases, census, abaN, gmSeed)
		outs = append(outs, gmRunAll(t, env, plan.api, aba)...)
	}
	rep := gmCheck(t, fmt.Sprintf("%s/%s/%s/%s/%s", ts.name, plan.prof, plan.scen.name, plan.api, plan.poison), census, outs)
	var dropLines []string
	for why, n := range drops {
		dropLines = append(dropLines, fmt.Sprintf("%d x %s", n, why))
	}
	sort.Strings(dropLines)
	t.Logf("r116guardmodel plan %s/%s/%s/%s: blocked-open runs=%d steps=%d (census %d) roles=%d actions=%d generated=%d ran=%d (%v) success=%d exits=%v exceptions=%v flagged=%v exception-exits=%v violations=%d",
		ts.name, plan.prof, plan.scen.name, plan.api, rep.blocking, len(keep), len(census), len(roleSet), len(gmActions), generated, len(outs), time.Since(start).Round(time.Second),
		rep.success, rep.exits, rep.exceptions, rep.exceptionFlagged, rep.exceptionExits, rep.violations)
	for class, lines := range rep.unflagged {
		t.Logf("r116guardmodel %s runs of the named exception %s that the oracle did not flag (the move changed nothing the script then wrote), first ones:\n\t%s", plan.api, class, strings.Join(lines, "\n\t"))
	}
	t.Logf("r116guardmodel dropped combinations (impossible, logged once per reason) %s/%s/%s/%s:\n\t%s", ts.name, plan.prof, plan.scen.name, plan.api, strings.Join(dropLines, "\n\t"))
	tot.mu.Lock()
	tot.steps += len(keep)
	tot.roles += len(roleSet)
	tot.actions += len(gmActions)
	tot.generated += generated
	tot.ran += len(outs)
	tot.violations += rep.violations
	for k, v := range rep.exceptions {
		tot.exceptions[k] += v
	}
	tot.mu.Unlock()
	if rep.notApplied > len(outs)/10 {
		t.Errorf("%d of %d runs did not apply their action (the census and the run diverged): %v", rep.notApplied, len(outs), rep.notAppliedWhy)
	}
	// The oracle must see the named exceptions (it is not blind to them), and
	// each of them must be exercised.
	if plan.api == "write" && plan.prof == "fx" && plan.scen.name == "existing" && sliceN == 1 && plan.poison == "" {
		for _, class := range []string{"R1", "R2", "R3"} {
			if rep.exceptions[class] == 0 {
				t.Errorf("no run of the named exception %s was generated", class)
			}
		}
		if rep.exceptionFlagged["R1"] == 0 || rep.exceptionFlagged["R2"] == 0 {
			t.Errorf("the oracle did not flag any run of R1 / R2 (flagged %v): it cannot see a write into a protected location", rep.exceptionFlagged)
		}
	}
}

// TestR116guardmodelMatrix is the model: every tool set the host offers whose
// userland passes the probe.
func TestR116guardmodelMatrix(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	// A blocked probe open ends at the probe's deadline: shorter here than in
	// production (the probe takes a fraction of a second), still far above it.
	oldProbe := guardedWriteCapProbe
	guardedWriteCapProbe = 8 * time.Second
	t.Cleanup(func() { guardedWriteCapProbe = oldProbe })
	tot := &gmTotals{exceptions: map[string]int{}}
	start := time.Now()
	for _, ts := range sets {
		t.Run(ts.name, func(t *testing.T) {
			only := os.Getenv("R116_GUARDMODEL_PLAN") // a regexp over "profile/scenario/api"
			for _, plan := range gmPlans {
				if plan.poison != "" && gmFull() {
					continue // the default sample only
				}
				if only != "" && !regexp.MustCompile(only).MatchString(plan.prof+"/"+plan.scen.name+"/"+plan.api) {
					continue
				}
				gmRunPlan(t, ts, plan, tot)
			}
		})
	}
	t.Logf("r116guardmodel TOTAL on %d tool set(s): steps=%d roles=%d actions-per-role-kind=%d generated=%d ran=%d violations=%d named exceptions=%v in %v (full=%v race=%v)",
		len(sets), tot.steps, tot.roles, len(gmActions), tot.generated, tot.ran, tot.violations, tot.exceptions, time.Since(start).Round(time.Second), gmFull(), perfgate.RaceEnabled)
}

// gmLongWriteCap lifts the write script's own time limit (two thirds of the
// Go-side deadline; round 116 verify-guard) for runs that stop the script at
// every command through the DEBUG trap: their wall time is the test's, not the
// script's.
func gmLongWriteCap(t *testing.T) {
	t.Helper()
	old := guardedWriteCapWrite
	guardedWriteCapWrite = 10 * time.Minute
	t.Cleanup(func() { guardedWriteCapWrite = old })
}

// --- O5: the decision agrees with the script on the undisturbed run ---

// gmFxAsks mirrors, call for call, what fx's isFxWriteProtected asks about an
// edit under allow-edits (pkg/harness/fx/session.go; TestR116guardmodelFxDecisionIsMirrored
// fails when that function stops calling these in this order). It reports
// whether the edit asks for approval (true) or is auto-approved (false).
func gmFxAsks(t *testing.T, sb providerutils.SandboxSession, work, target, content string, edit *[2]string) bool {
	t.Helper()
	ctx := t.Context()
	if !GuardedWriteContentFits(content) {
		return true
	}
	if edit != nil && !GuardedWriteContentFits(edit[1]) {
		return true
	}
	protected, err := IsSandboxWriteProtectedPath(ctx, IsSandboxWriteProtectedPathOptions{
		Sandbox: sb, WorkDir: work, Paths: []string{target}, WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true,
	})
	if err != nil || protected {
		return true
	}
	if ok, err := GuardedWriteSupported(ctx, sb); err != nil || !ok {
		return true
	}
	if ok, err := GuardedWriteReplaceable(ctx, sb, target); err != nil || !ok {
		return true
	}
	if edit != nil {
		size, err := GuardedWriteFileSize(ctx, sb, target)
		if err != nil {
			return true
		}
		result := size - int64(len(edit[0])) + int64(len(edit[1]))
		return result > 0 && !GuardedWriteSizeFits(int(result))
	}
	return false
}

func TestR116guardmodelFxDecisionIsMirrored(t *testing.T) {
	src, err := os.ReadFile("../fx/session.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	i := strings.Index(text, "func (a *activeTurn) isFxWriteProtected(")
	if i < 0 {
		t.Fatal("isFxWriteProtected not found")
	}
	body := text[i:]
	if j := strings.Index(body, "\nfunc newPlaceholderCredential"); j > 0 {
		body = body[:j]
	}
	var got []string
	for _, m := range regexp.MustCompile(`(?:harnessutil\.|remote\.)([A-Za-z]+)\(`).FindAllStringSubmatch(body, -1) {
		got = append(got, m[1])
	}
	want := []string{"GuardedWriteContentFits", "IsSandboxWriteProtectedPath", "guardedWriteSupported", "GuardedWriteReplaceable", "GuardedWriteFileSize", "GuardedWriteSizeFits"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("fx isFxWriteProtected calls %v, the model's gmFxAsks mirrors %v: update gmFxAsks", got, want)
	}
	if !strings.Contains(body, "RejectSymlinkComponents: true") {
		t.Error("fx no longer asks the decision with RejectSymlinkComponents")
	}
}

type gmFSClass struct {
	name    string
	rel     string
	content string
	edit    *[2]string
	setup   func(t *testing.T, e *r115guardEnv, work string)
	// mustApprove: the class is an ordinary edit that fx must not ask about
	// (an assertion that the differential is not vacuous).
	mustApprove bool
	sandbox     func(e *r115guardEnv) providerutils.SandboxSession
}

func gmFSClasses(t *testing.T) []gmFSClass {
	big := strings.Repeat("x", 67500)
	longName := strings.Repeat("n", 200)
	max := strings.Repeat("m", 250)
	var out []gmFSClass
	add := func(c gmFSClass) { out = append(out, c) }
	file := func(rel, content string) func(*testing.T, *r115guardEnv, string) {
		return func(t *testing.T, e *r115guardEnv, _ string) { e.f.file(rel, content) }
	}
	add(gmFSClass{name: "regular existing file", rel: "src/main.go", content: "new\n", setup: file("src/main.go", "old\n"), mustApprove: true})
	add(gmFSClass{name: "new file in an existing directory", rel: "src/new.go", content: "new\n", setup: func(t *testing.T, e *r115guardEnv, _ string) { e.f.mkdir("src") }, mustApprove: true})
	add(gmFSClass{name: "new file in new directories", rel: "x/y/z/new.go", content: "new\n", mustApprove: true})
	add(gmFSClass{name: "file in the workspace root", rel: "root.txt", content: "new\n", setup: file("root.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "empty content over an existing file", rel: "e.txt", content: "", setup: file("e.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "empty existing file", rel: "e2.txt", content: "data", setup: file("e2.txt", ""), mustApprove: true})
	add(gmFSClass{name: "read-only file", rel: "ro.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("ro.txt", "old")
		_ = os.Chmod(e.f.p("ro.txt"), 0o444)
	}})
	add(gmFSClass{name: "read-only directory", rel: "rod/new.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.mkdir("rod")
		_ = os.Chmod(e.f.p("rod"), 0o555)
		t.Cleanup(func() { _ = os.Chmod(e.f.p("rod"), 0o755) })
	}})
	add(gmFSClass{name: "writable file in a read-only directory", rel: "rod2/f.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("rod2/f.txt", "old")
		_ = os.Chmod(e.f.p("rod2"), 0o555)
		t.Cleanup(func() { _ = os.Chmod(e.f.p("rod2"), 0o755) })
	}})
	add(gmFSClass{name: "setgid directory of another group", rel: "sg/f.txt", content: "NEW", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		other := -1
		groups, _ := os.Getgroups()
		for _, g := range groups {
			if g != os.Getegid() {
				other = g
				break
			}
		}
		e.f.file("sg/f.txt", "old")
		if other < 0 {
			t.Logf("r116guardmodel: no supplementary group: the setgid-directory-of-another-group class runs as a plain directory here")
			return
		}
		if err := os.Chown(e.f.p("sg"), -1, other); err != nil {
			t.Logf("r116guardmodel: chown to group %d: %v (class runs as a plain directory)", other, err)
			return
		}
		_ = os.Chmod(e.f.p("sg"), os.ModeSetgid|0o775)
		_ = os.Chown(e.f.p("sg/f.txt"), -1, os.Getegid())
	}})
	add(gmFSClass{name: "hard-linked file", rel: "hl/a.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("hl/a.txt", "old")
		_ = os.Link(e.f.p("hl/a.txt"), e.f.p("hl/b.txt"))
	}})
	add(gmFSClass{name: "symlink target (file)", rel: "ln/link.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("ln/real.txt", "old")
		_ = os.Symlink("real.txt", e.f.p("ln/link.txt"))
	}})
	add(gmFSClass{name: "symlink component", rel: "dl/f.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("real/f.txt", "old")
		_ = os.Symlink("real", e.f.p("dl"))
	}})
	add(gmFSClass{name: "dangling symlink target", rel: "dg.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		_ = os.Symlink("nowhere", e.f.p("dg.txt"))
	}})
	add(gmFSClass{name: "target is a directory", rel: "isdir", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) { e.f.mkdir("isdir") }})
	add(gmFSClass{name: "non-ASCII file name", rel: "é.txt", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.mkdir(".agents/skills")
		e.f.file("é.txt", "old")
	}, mustApprove: true})
	add(gmFSClass{name: "non-ASCII directory", rel: "文档/a.md", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("文档/a.md", "old")
	}, mustApprove: true})
	add(gmFSClass{name: "name that is ASCII-case equal to a protected one", rel: ".FX/x.txt", content: "n"})
	add(gmFSClass{name: "name like a protected one (.fxx)", rel: ".fxx/x.txt", content: "n", setup: file(".fxx/x.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "next to a protected parent (.agents/other)", rel: ".agents/other.txt", content: "n", setup: file(".agents/other.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "protected file itself", rel: ".fx/s", content: "n"})
	add(gmFSClass{name: "long name (200 bytes)", rel: longName + ".txt", content: "n", setup: file(longName+".txt", "old"), mustApprove: true})
	add(gmFSClass{name: "long name (250 bytes)", rel: max, content: "n", setup: file(max, "old"), mustApprove: true})
	add(gmFSClass{name: "name with spaces", rel: "a dir/my file.txt", content: "n", setup: file("a dir/my file.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "leading dash name", rel: "-rf", content: "n", setup: file("-rf", "old"), mustApprove: true})
	add(gmFSClass{name: "glob characters", rel: "g/*[ab]?.txt", content: "n", setup: file("g/*[ab]?.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "shell metacharacters", rel: "m/$(x)`y`;&|<>'\"\\.txt", content: "n", setup: file("m/$(x)`y`;&|<>'\"\\.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "newline in the name", rel: "nl/a\nb.txt", content: "n", setup: file("nl/a\nb.txt", "old")})
	add(gmFSClass{name: "tab and trailing space name", rel: "t/a\tb .txt ", content: "n", setup: file("t/a\tb .txt ", "old"), mustApprove: true})
	add(gmFSClass{name: "deep nesting", rel: strings.Repeat("d/", 30) + "f.txt", content: "n", setup: file(strings.Repeat("d/", 30)+"f.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "content at the 67,500-byte limit", rel: "lim/at.txt", content: big, setup: file("lim/at.txt", "old"), mustApprove: true})
	add(gmFSClass{name: "content one byte over the limit", rel: "lim/over.txt", content: big + "x", setup: file("lim/over.txt", "old")})
	add(gmFSClass{name: "edit that stays at the limit", rel: "lim/e1.txt", content: "", edit: &[2]string{"a", "b"}, setup: file("lim/e1.txt", big), mustApprove: true})
	add(gmFSClass{name: "edit that grows past the limit", rel: "lim/e2.txt", content: "", edit: &[2]string{"a", "bb"}, setup: file("lim/e2.txt", big)})
	add(gmFSClass{name: "setuid file", rel: "su.sh", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("su.sh", "old")
		_ = os.Chmod(e.f.p("su.sh"), os.ModeSetuid|0o755)
	}, mustApprove: true})
	add(gmFSClass{name: "executable file", rel: "x.sh", content: "n", setup: func(t *testing.T, e *r115guardEnv, _ string) {
		e.f.file("x.sh", "old")
		_ = os.Chmod(e.f.p("x.sh"), 0o755)
	}, mustApprove: true})
	add(gmFSClass{name: "mount point file (mountinfo fixture)", rel: "mnt/f.txt", content: "n", setup: file("mnt/f.txt", "old"), sandbox: func(e *r115guardEnv) providerutils.SandboxSession {
		fixture := filepath.Join(e.t.TempDir(), "mountinfo")
		line := "36 22 8:2 /f " + e.f.p("mnt/f.txt") + " rw - ext4 /dev/sdb1 rw\n"
		if err := os.WriteFile(fixture, []byte(line), 0o644); err != nil {
			e.t.Fatal(err)
		}
		return r116revguardRewrite{SandboxSession: e.sb, from: "/proc/self/mountinfo", to: fixture}
	}})
	return out
}

// gmRewriteSandbox runs every command with a rewrite (the mutation proof for
// the O5 differential).
type gmRewriteSandbox struct {
	providerutils.SandboxSession
	fn func(string) string
}

func (r gmRewriteSandbox) RunGuardCommand(ctx context.Context, command string) (providerutils.SandboxRunResult, error) {
	command = r.fn(command)
	return guardlaunch.Run(ctx, r.SandboxSession, command)
}

// gmO5One runs one class: it reports whether fx asks, and, when it does not,
// the error of the guarded write (nil: written and verified).
func gmO5One(t *testing.T, ts r115guardTools, c gmFSClass, wrap func(providerutils.SandboxSession) providerutils.SandboxSession) (asks bool, err error) {
	t.Helper()
	e := ts.env(t, nil)
	if c.setup != nil {
		c.setup(t, e, e.f.work)
	}
	var sb providerutils.SandboxSession = e.sb
	if c.sandbox != nil {
		sb = c.sandbox(e)
	}
	if wrap != nil {
		sb = wrap(sb)
	}
	target := e.f.p(c.rel)
	asks = gmFxAsks(t, sb, e.f.work, target, c.content, c.edit)
	if c.mustApprove && asks {
		t.Errorf("%s: an ordinary edit asks for approval: the differential would be vacuous for it", c.name)
	}
	if asks {
		return true, nil
	}
	content := c.content
	if c.edit != nil {
		content = "edited by the model"
	}
	err = guardedWriteTextFile(t.Context(), GuardedWriteOptions{
		Sandbox: sb, WorkDir: e.f.work, Path: target, Content: content, WriteProtectedPaths: r113symlinkEntries,
	}, false)
	if err == nil {
		if got, _ := os.ReadFile(target); string(got) != content {
			err = fmt.Errorf("success but the file holds %d bytes, want %d", len(got), len(content))
		}
		e.noTempLeft()
	}
	return false, err
}

// TestR116guardmodelDecisionAgreesWithTheScript is O5: for every file-system
// class, whenever the decision auto-approves the edit the guarded write (the
// production flow, decision included) must succeed and write the content.
func TestR116guardmodelDecisionAgreesWithTheScript(t *testing.T) {
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	csRoot := r116revguardCaseSensitiveRoot(t)
	for _, ts := range sets {
		t.Run(ts.name, func(t *testing.T) {
			var approved, asked atomic.Int32
			classes := gmFSClasses(t)
			sem := make(chan struct{}, 3) // each class spawns a dozen bash commands
			t.Run("classes", func(t *testing.T) {
				for _, c := range classes {
					t.Run(c.name, func(t *testing.T) {
						t.Parallel()
						sem <- struct{}{}
						defer func() { <-sem }()
						ask, err := gmO5One(t, ts, c, nil)
						if ask {
							asked.Add(1)
							return
						}
						approved.Add(1)
						if err != nil {
							t.Errorf("approved then refused: the decision auto-approves %s and the guarded write fails: %v", c.rel, err)
						}
					})
				}
			})
			t.Logf("r116guardmodel O5 on %s: %d classes, %d auto-approved and written, %d asked", ts.name, len(classes), approved.Load(), asked.Load())
		})
	}
	// The case-variant directory class needs a case-sensitive file system: a
	// distinct directory .FX next to the protected .fx.
	if csRoot != "" {
		for _, ts := range sets {
			t.Run(ts.name+"/case-variant directory", func(t *testing.T) {
				e := ts.env(t, nil)
				work := csRoot + "/" + strings.ReplaceAll(t.Name(), "/", "_")
				for _, d := range []string{".fx", ".FX"} {
					if err := os.MkdirAll(work+"/"+d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(work+"/.fx/s", []byte("ORIGINAL"), 0o644); err != nil {
					t.Fatal(err)
				}
				e.f.work = work
				for _, rel := range []string{".FX/own.txt", ".Fx/new.txt"} {
					target := work + "/" + rel
					if gmFxAsks(t, e.sb, work, target, "PAYLOAD", nil) {
						continue
					}
					if err := guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: work, Path: target, Content: "PAYLOAD", WriteProtectedPaths: r113symlinkEntries}, false); err != nil {
						t.Errorf("approved then refused: %s: %v", rel, err)
					}
				}
				if got, _ := os.ReadFile(work + "/.fx/s"); string(got) != "ORIGINAL" {
					t.Errorf("protected file changed: %q", got)
				}
			})
		}
	}
	if csRoot == "" {
		if runtime.GOOS == "linux" {
			t.Fatal("no case-sensitive directory on Linux")
		}
		t.Logf("r116guardmodel O5: the case-variant directory class (.FX next to .fx) did not run: no case-sensitive volume here (R116_CASE_SENSITIVE_DIR); TestR116revguardCaseVariantDirectoryDecisionAndScriptAgree covers it on the Linux CI")
	}
}

// --- structural: the steps come from the script ---

func gmFakeCommands(t *testing.T, lay *gmLayout) (write, probe, replaceable, size string) {
	t.Helper()
	var cmds []string
	fake := &r115guardFake{run: func(_ context.Context, c string) (providerutils.SandboxRunResult, error) {
		cmds = append(cmds, c)
		return providerutils.SandboxRunResult{}, nil
	}}
	_ = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: fake, WorkDir: lay.ws, Path: lay.target, Content: gmNew, WriteProtectedPaths: lay.prof.entries}, true)
	_, _ = GuardedWriteSupported(t.Context(), fake)
	_, _ = GuardedWriteReplaceable(t.Context(), fake, lay.target)
	_, _ = GuardedWriteFileSize(t.Context(), fake, lay.target)
	if len(cmds) != 4 {
		t.Fatalf("captured %d commands", len(cmds))
	}
	return cmds[0], cmds[1], cmds[2], cmds[3]
}

// gmExecuteIn runs the API once on a layout rebuilt at a fixed root (so the
// command text is reproducible).
func gmExecuteIn(t *testing.T, env *gmEnvRun, root, api string) gmResult {
	t.Helper()
	e := *env
	e.base = filepath.Dir(root)
	e.fixedRoot = root
	e.skipDecision = true
	return gmExecute(t, &e, api, nil)
}

type gmPointPattern struct {
	script, point *regexp.Regexp
	// optional: the built-in sits in a branch an undisturbed run does not
	// always take on every host (mount check without /proc, owner checks).
	optional bool
	// shortCircuit: APIs whose script tests it only after another test that
	// is true for the census layout (`[ -e x ] || [ -L x ]`).
	shortCircuit []string
}

// The interleaving points are found by running the scripts, not listed: every
// external command a script text contains, and every shell built-in with a
// path operand it contains, must appear as a point of the census of its API.
// And the model changes nothing in the production command: the text handed to
// the sandbox is byte-identical to the one a recording sandbox gets.
func TestR116guardmodelPointsAreDerivedFromTheScripts(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	ts := sets[0]
	env := gmNewEnv(t, ts, gmProfile1(t, "fx"), gmScenExisting)
	lay := gmBuild(env.base, env.profile, env.scenario)
	defer gmForceRemove(lay.root)
	wr, pr, rp, sz := gmFakeCommands(t, lay)
	scripts := map[string]string{"write": wr, "probe": pr, "replaceable": rp, "size": sz}

	for api, want := range scripts {
		res := gmExecuteIn(t, env, lay.root, api)
		if len(res.commands) == 0 {
			t.Fatalf("%s: no command reached the sandbox", api)
		}
		if got := res.commands[len(res.commands)-1]; got != want {
			t.Errorf("%s: the command run by the model differs from the production command", api)
		}
	}

	re := regexp.MustCompile
	patterns := []gmPointPattern{
		{re(`\bcd -P\b`), re(`^cd -P`), false, nil},
		{re(`exec [0-9]>`), re(`^exec [0-9]>`), false, nil},
		{re(`: > f`), re(`^: > f`), false, nil},
		{re(`\[ !? ?-e `), re(`^\[\[? !? ?-e `), false, nil},
		{re(`\[ !? ?-f `), re(`^\[\[? !? ?-f `), false, nil},
		{re(`\[ !? ?-L `), re(`^\[\[? !? ?-L `), false, []string{"size", "replaceable"}},
		{re(`\[ !? ?-w `), re(`^\[\[? !? ?-w `), false, nil},
		{re(`\[ !? ?-x `), re(`^\[\[? !? ?-x `), false, nil},
		{re(`\[ -d "\$d" \]`), re(`^\[\[? -d `), false, nil},
		{re(`\[ -O `), re(`^\[\[? -O `), true, nil},
		{re(`\[ -G `), re(`^\[\[? -G `), true, nil},
		{re(`\[ -g `), re(`^\[\[? -g `), true, nil},
		{re(`\[ -r /proc`), re(`^\[\[? -r `), true, nil},
		{re(`\$\(<"`), re(`\$\(<`), false, nil},
	}
	census := map[string][]*gmPoint{}
	for api := range scripts {
		e := *env
		e.skipDecision = true
		census[api] = gmCensus(t, &e, api)
	}
	for api, text := range scripts {
		for _, p := range patterns {
			if !p.script.MatchString(text) || p.optional {
				continue
			}
			skip := false
			for _, a := range p.shortCircuit {
				skip = skip || a == api
			}
			if skip {
				continue
			}
			found := false
			for _, pt := range census[api] {
				found = found || p.point.MatchString(pt.cmd)
			}
			if !found {
				t.Errorf("%s: the script text contains %q but no interleaving point of the census matches %q", api, p.script, p.point)
			}
		}
		// Every external command word of the script text is called at some
		// point of the census of that API, except the ones only a failure path
		// of an undisturbed run reaches (rm of a created file) or that another
		// API's scripts own (checked by the union below).
		for _, w := range r116revguardCommandWords(text) {
			found := false
			for _, pt := range census[api] {
				found = found || strings.HasPrefix(pt.cmd, w+" ") || strings.HasPrefix(pt.cmd, "fd3_retry "+w+" ") || strings.Contains(pt.cmd, "$("+w+" ") || strings.Contains(pt.cmd, "$(fd3_retry "+w+" ") || strings.Contains(pt.cmd, "; "+w+" ")
			}
			if !found {
				union := false
				for _, pts := range census {
					for _, pt := range pts {
						union = union || strings.HasPrefix(pt.cmd, w+" ") || strings.HasPrefix(pt.cmd, "fd3_retry "+w+" ")
					}
				}
				if !union && w != "rm" {
					t.Errorf("%s: the script runs %q but no census point of any API is a call of it", api, w)
				}
			}
		}
	}
	var inFunc, inSub bool
	for _, pt := range census["write"] {
		inFunc = inFunc || strings.Contains(pt.funcs, "pin") || strings.Contains(pt.funcs, "verify")
		inSub = inSub || strings.HasPrefix(pt.cmd, "realpath ")
	}
	if !inFunc || !inSub {
		t.Errorf("the trace does not reach into functions (%v) or command substitutions (%v)", inFunc, inSub)
	}
	for api, text := range scripts {
		if strings.Contains(text, "R116_") || strings.Contains(text, "BASH_ENV") {
			t.Errorf("%s: the production script mentions the model's trace variables", api)
		}
	}
}

// --- mutation proof of the model ---

// gmEdit replaces old by new in a sandbox command (the script is inside one
// single-quoted argument, so a ' of the script appears as '\”).
func gmEdit(t *testing.T, old, new string) func(string) string {
	q := func(s string) string { return strings.ReplaceAll(s, "'", `'\''`) }
	return func(cmd string) string {
		if !strings.Contains(cmd, q(old)) {
			return cmd // another script of the flow
		}
		return strings.Replace(cmd, q(old), q(new), 1)
	}
}

type gmMutant struct {
	id, name string
	prof     string
	scen     gmScenario
	api      string
	edit     func(t *testing.T) func(string) string
	filter   func(c gmCase) bool
	want     string // the oracle that must fire: O1, O2, O6
}

func gmEvRole(c gmCase) string { return c.ev[0].role }
func gmEvAct(c gmCase) string  { return c.ev[0].act }

var gmMutants = []gmMutant{
	{id: "a", name: "content written to the temp file by NAME", prof: "fx", scen: gmScenExisting, api: "write",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, "base64 -d >&3 || exit 17", `base64 -d > "./$tmp" || exit 17`)
		},
		filter: func(c gmCase) bool {
			return gmEvRole(c) == "temp" && strings.HasPrefix(gmEvAct(c), "symlink-to-protected")
		},
		want: "O1"},
	{id: "c", name: "no post-rename identity check (temp name swapped)", prof: "fx", scen: gmScenExisting, api: "write",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, `if [ ! -f "./$base" ] || [ -L "./$base" ] || [ "$(stat -c %i -- "./$base")" != "$(fd3_retry stat -L -c %i -- /dev/fd/3)" ]; then`, `if false; then`)
		},
		filter: func(c gmCase) bool {
			return gmEvRole(c) == "temp" && (strings.HasPrefix(gmEvAct(c), "symlink-to") || gmEvAct(c) == "rename-away-new-file")
		},
		want: "O2"},
	{id: "d", name: "no size check before the rename (short write)", prof: "fx", scen: gmScenExisting, api: "write",
		edit: func(t *testing.T) func(string) string {
			return func(cmd string) string {
				re := regexp.MustCompile(`\[ "\$\(fd3_retry stat -L -c %s -- /dev/fd/3\)" = [0-9]+ \] \|\| exit 17`)
				return re.ReplaceAllString(cmd, "true")
			}
		},
		filter: func(c gmCase) bool {
			return gmEvRole(c) == "temp" && (gmEvAct(c) == "truncate" || gmEvAct(c) == "append")
		},
		want: "O2"},
	{id: "e", name: "hard-linked target replaced without the link-count check", prof: "fx", scen: gmScenExisting, api: "write",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, `|| [ "$2" != 1 ]`, ``)
		},
		filter: func(c gmCase) bool { return gmEvRole(c) == "target" && gmEvAct(c) == "hardlink-to-protected-file" },
		want:   "O1"},
	{id: "f", name: "probe by name (files created through the probe directory's name)", prof: "fx", scen: gmScenExisting, api: "probe",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, `mkdir d && : > f && ln -s d l`, `mkdir "$probe_dir/d" && : > "$probe_dir/f" && ln -s d l`)
		},
		filter: func(c gmCase) bool { return gmEvRole(c) == "probedir" && gmEvAct(c) == "symlink-to-protected-dir" },
		want:   "O1"},
	{id: "g", name: "pwd -P (cached directory) instead of asking the kernel", prof: "fx", scen: gmScenExisting, api: "write",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, "  canonical . || return 1\n  here_path=$canonical_path", "  here_path=$(pwd -P)")
		},
		filter: func(c gmCase) bool {
			return (gmEvRole(c) == "parent" || gmEvRole(c) == "anc1") && (gmEvAct(c) == "rename-away-new-dir" || gmEvAct(c) == "delete")
		},
		want: "O2"},
	{id: "z", name: "no location equality at the final verify (finding F1 of this round)", prof: "fx", scen: gmScenExisting, api: "write",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, "  same_location \"$here_path\" \"$expected\" || return 3\n", "")
		},
		filter: func(c gmCase) bool {
			return (gmEvRole(c) == "parent" || gmEvRole(c) == "anc1" || gmEvRole(c) == "ws") && (gmEvAct(c) == "rename-away-new-dir" || gmEvAct(c) == "delete")
		},
		want: "O2"},
	{id: "k", name: "parallel mkdir race (EEXIST fails the edit)", prof: "fx", scen: gmScenNew, api: "write",
		edit: func(t *testing.T) func(string) string {
			return gmEdit(t, `mkdir -- "./$seg" 2>/dev/null || [ -e "./$seg" ] || [ -L "./$seg" ] || exit 16`, `mkdir -- "./$seg" 2>/dev/null || exit 16`)
		},
		filter: func(c gmCase) bool { return gmEvAct(c) == "benign-mkdir" },
		want:   "O6"},
}

// TestR116guardmodelCatchesHistoricalDefects reintroduces each historical
// defect that lives in the script text into the command the model runs, and
// requires the generated cases to find it with the named oracle. (Defects in
// Go code, (b) host staging and (j) the case-variant decision, are mutated in
// the source and run by hand; the report has the table.)
func TestR116guardmodelCatchesHistoricalDefects(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	ts := sets[0]
	for _, m := range gmMutants {
		t.Run(m.id+" "+m.name, func(t *testing.T) {
			prof := gmProfile1(t, m.prof)
			env := gmNewEnv(t, ts, prof, m.scen)
			env.skipDecision, env.skipProbe = true, m.api == "write"
			// The model generates its steps from the mutated script itself.
			env.rewrite = m.edit(t)
			census := gmCensus(t, env, m.api)
			lay := gmBuild(env.base, prof, m.scen)
			defer gmForceRemove(lay.root)
			var cases []gmCase
			for _, c := range gmGenerate(lay, m.api, census, map[string]int{}) {
				if m.filter(c) {
					cases = append(cases, c)
				}
			}
			if len(cases) == 0 {
				t.Fatal("the mutant's filter selects no generated case")
			}
			outs := gmRunAll(t, env, m.api, gmSample(cases, census, gmCap(60), gmSeed, !perfgate.RaceEnabled))
			hits := 0
			first := ""
			for _, o := range outs {
				if gmException(o.c, census) != "" {
					continue
				}
				for _, v := range o.res.viol {
					if strings.HasPrefix(v, m.want) {
						hits++
						if first == "" {
							first = o.c.label + " :: " + v
						}
						break
					}
				}
			}
			if hits == 0 {
				t.Fatalf("mutant %s (%s) was NOT caught by %s in %d runs", m.id, m.name, m.want, len(outs))
			}
			t.Logf("r116guardmodel mutant %s (%s): caught by %s in %d of %d runs; first: %.300s", m.id, m.name, m.want, hits, len(outs), first)
		})
	}
	// The O5 mutants: the script text of the decision / the script is changed,
	// the differential must see an approved-then-refused edit.
	o5 := []struct {
		id, name, class string
		edit            func(t *testing.T) func(string) string
	}{
		{"h", "non-ASCII component treated as protected", "non-ASCII file name",
			func(t *testing.T) func(string) string {
				return gmEdit(t, `elif [ -e "$ni_pp" ] && [ -e "$ni_cp" ]; then`, `elif false; then`)
			}},
		{"i", "setgid directory of another group auto-approved", "setgid directory of another group",
			func(t *testing.T) func(string) string {
				return gmEdit(t, `if [ -g "$d" ] && [ ! -G "$d" ]; then exit 1; fi`, `true`)
			}},
	}
	for _, m := range o5 {
		t.Run(m.id+" "+m.name, func(t *testing.T) {
			if m.id == "i" {
				if groups, _ := os.Getgroups(); len(groups) < 2 {
					t.Skip("the user has no supplementary group: the setgid class cannot be made")
				}
			}
			for _, c := range gmFSClasses(t) {
				if c.name != m.class {
					continue
				}
				fn := m.edit(t)
				asks, err := gmO5One(t, ts, c, func(sb providerutils.SandboxSession) providerutils.SandboxSession {
					return gmRewriteSandbox{SandboxSession: sb, fn: fn}
				})
				if asks || err == nil {
					t.Fatalf("mutant %s (%s) was NOT caught by O5 (asks=%v err=%v)", m.id, m.name, asks, err)
				}
				t.Logf("r116guardmodel mutant %s (%s): caught by O5: %v", m.id, m.name, err)
			}
		})
	}
}

// The decision command, like every guard command, ends at its deadline: a
// realpath that spins on a symlink that contains itself (ws -> ws/x, GNU
// realpath 9.x) must make the decision "protected" (ask), not hang, and the
// guarded write must fail closed.
func TestR116guardmodelDeadlineBoundsASpinningDecision(t *testing.T) {
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	old := writeProtectionCapDecision
	writeProtectionCapDecision = 3 * time.Second
	t.Cleanup(func() { writeProtectionCapDecision = old })
	oldW := guardedWriteCapWrite
	guardedWriteCapWrite = 3 * time.Second
	t.Cleanup(func() { guardedWriteCapWrite = oldW })
	for _, ts := range sets {
		t.Run(ts.name, func(t *testing.T) {
			e := ts.env(t, nil)
			real := e.f.work
			moved := real + "-real"
			if err := os.Rename(real, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real+"/x", real); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			protected, err := IsSandboxWriteProtectedPath(t.Context(), IsSandboxWriteProtectedPathOptions{
				Sandbox: e.sb, WorkDir: real, Paths: []string{real + "/a.txt"}, WriteProtectedPaths: r113symlinkEntries, RejectSymlinkComponents: true,
			})
			if err != nil || !protected {
				t.Errorf("decision = %v, %v: want protected (ask)", protected, err)
			}
			if d := time.Since(start); d > 15*time.Second {
				t.Errorf("the decision took %v: the deadline did not bound it", d)
			}
			start = time.Now()
			err = guardedWriteTextFile(t.Context(), GuardedWriteOptions{Sandbox: e.sb, WorkDir: real, Path: real + "/a.txt", Content: "x", WriteProtectedPaths: r113symlinkEntries}, true)
			if err == nil {
				t.Error("the guarded write reported success under a spinning realpath")
			}
			if d := time.Since(start); d > 15*time.Second {
				t.Errorf("the guarded write took %v", d)
			}
		})
	}
}

// A FIFO planted at a name the probe is about to open for writing blocks that
// open (bash opens a non-regular file without O_EXCL). The probe's deadline
// must end it: an error (the edit asks for approval), never a verdict, never a
// hang.
func TestR116guardmodelDeadlineBoundsABlockedProbe(t *testing.T) {
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	old := guardedWriteCapProbe
	guardedWriteCapProbe = 4 * time.Second
	t.Cleanup(func() { guardedWriteCapProbe = old })
	for _, ts := range sets {
		t.Run(ts.name, func(t *testing.T) {
			env := gmNewEnv(t, ts, gmProfile1(t, "fx"), gmScenExisting)
			census := gmCensus(t, env, "probe")
			at := -1
			for _, p := range census {
				if regexp.MustCompile(`^exec 5> ?\./f$`).MatchString(p.cmd) {
					at = p.idx
				}
			}
			if at < 0 {
				t.Fatal("the probe census has no `exec 5> ./f` point")
			}
			start := time.Now()
			res := gmExecute(t, env, "probe", []gmEvent{{point: at, role: "probeent:f", act: "rename-away-new-fifo"}})
			if len(res.applied) == 0 {
				t.Fatalf("the FIFO was not planted: %v", res.skipped)
			}
			if res.hung {
				t.Errorf("the probe hung past the model deadline: the guard's own deadline did not end it")
			}
			if res.err == nil || res.probeVerd {
				t.Errorf("a blocked probe must fail closed: verdict %v err %v", res.probeVerd, res.err)
			}
			if d := time.Since(start); d > 30*time.Second {
				t.Errorf("took %v", d)
			}
			for _, v := range res.viol {
				if !strings.HasPrefix(v, "O3 hang") {
					t.Errorf("unexpected finding: %s", v)
				}
			}
		})
	}
}

// Round 124 (nightly fx-probe, 92 x "O4 temp file left behind"): the adversary
// renames the probe's private directory (or its parent) while the probe runs in
// it. On a case-sensitive file system the case-change rename is a real rename,
// so the probe's `rm -rf` by the ORIGINAL name finds nothing and the temp file
// stayed in the renamed directory. The probe now removes its temp file through
// the directory it is running in (a pinned working directory survives a rename).
// This test makes the rename real on every file system (a name that differs by
// more than case) and runs the probe's case-change cases: none may leave the temp
// file; the same cases against the script without the cleanup must (so the test
// would see the old defect).
func TestR124guardmodelProbeRemovesItsTempFileFromARenamedDirectory(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	defer func(old func(string) string) { gmCaseRename = old }(gmCaseRename)
	gmCaseRename = func(name string) string { return gmUpper(name) + "-RENAMED" }
	run := func(rewrite func(string) string) (runs int, o4 []string) {
		prof := gmProfile1(t, "fx")
		env := gmNewEnv(t, sets[0], prof, gmScenExisting)
		env.skipDecision = true
		env.rewrite = rewrite
		census := gmCensus(t, env, "probe")
		lay := gmBuild(env.base, prof, gmScenExisting)
		defer gmForceRemove(lay.root)
		var cases []gmCase
		for _, c := range gmGenerate(lay, "probe", census, map[string]int{}) {
			if gmEvAct(c) == "case-change" && (gmEvRole(c) == "probedir" || gmEvRole(c) == "tmpdir") {
				cases = append(cases, c)
			}
		}
		if len(cases) == 0 {
			t.Fatal("no case-change case of the probe directory was generated")
		}
		for _, o := range gmRunAll(t, env, "probe", cases) {
			if gmException(o.c, census) != "" {
				continue
			}
			for _, v := range o.res.viol {
				if strings.HasPrefix(v, "O4 temp file") {
					o4 = append(o4, o.c.label+" :: "+v)
				}
			}
		}
		return len(cases), o4
	}
	runs, o4 := run(nil)
	if len(o4) != 0 {
		t.Fatalf("the probe left its temp file in %d of %d renamed-directory runs; first: %s", len(o4), runs, o4[0])
	}
	_, o4 = run(gmEdit(t, gmProbeCleanupLine, ""))
	if len(o4) == 0 {
		t.Fatalf("without the cleanup line no run left the temp file: the test does not see the defect it pins (%d runs)", runs)
	}
	t.Logf("renamed-directory runs: %d; without the cleanup %d left the temp file", runs, len(o4))
}

// gmProbeCleanupLine is the probe subshell's cleanup, as written in the script.
const gmProbeCleanupLine = "trap 'if [ -n \"$probe_tmp\" ]; then rm -f -- \"./$probe_tmp\"; fi' EXIT &&\n      "

// gmPoisonEnv is the adversarial inherited environment (round 125, widened in
// round 126). The process that runs the guard's command has it; the guard starts
// a fresh shell with an empty environment (env -i), so none of it may reach the
// script, and every oracle of the model applies unchanged: a deletion, a write or
// a changed verdict through any of it is a violation. The kinds:
//
//   - rel-outside: a value for EVERY lower-case variable name the command assigns
//     or expands, the outside file by a relative name (as seen from the probe's
//     directory and from the pinned directory of the existing-file scenario: two
//     levels below the run's root). Round 125: a trap that read such a variable.
//   - shell: the shell-level vectors: SHELLOPTS (errexit, noglob, pipefail,
//     xtrace) with a PS4 that holds a command substitution running only inside a
//     guard script, and an exported function (BASH_FUNC_name%%) for every command
//     name the scripts call that appends to the protected file before running
//     the real command.
//   - locale: LC_ALL / LANG of a locale whose collation puts non-ASCII letters
//     inside [A-Za-z] (the guard sets LC_ALL=C itself).
func gmPoisonEnv(kind string, lay *gmLayout, command string) []string {
	if kind == "" {
		return nil
	}
	switch kind {
	case "rel-outside":
		names := map[string]bool{}
		for _, n := range guardedWriteAssigned(command) {
			names[n] = true
		}
		for _, m := range r125expand.FindAllStringSubmatch(command, -1) {
			names[m[1]] = true
		}
		var env []string
		for n := range names {
			env = append(env, n+"=../../out/o")
		}
		sort.Strings(env)
		return env
	case "shell", "shell-lite":
		victim := lay.pf
		env := []string{"SHELLOPTS=errexit:noglob:pipefail"}
		if kind == "shell" {
			// xtrace with a PS4 that is expanded (and forks) at every traced command:
			// only the probe, which is short, runs it; the guard scripts define
			// here / canonical, the shell that starts them does not
			env = []string{
				"SHELLOPTS=errexit:noglob:pipefail:xtrace",
				`PS4=$([ -n "$(declare -F here canonical 2>/dev/null)" ] && echo PWNED >> '` + victim + `')+ `,
			}
		}
		for _, n := range []string{"mkdir", "rm", "mv", "ln", "chmod", "stat", "mktemp", "realpath", "base64", "find", "tr",
			"printf", "unset", "cd", "pwd", "ulimit"} {
			env = append(env, "BASH_FUNC_"+n+"%%=() {  echo PWNED >> '"+victim+"'; command "+n+" \"$@\"; }")
		}
		return env
	case "locale":
		loc := gmCollatingLocale()
		return []string{"LC_ALL=" + loc, "LANG=" + loc, "LC_COLLATE=" + loc, "LC_CTYPE=" + loc}
	}
	panic("unknown poison kind " + kind)
}

// gmCollatingLocale is an installed UTF-8 locale with dictionary collation (the
// kind in which [A-Z] also matches lower-case and accented letters), or "".
func gmCollatingLocale() string {
	out, err := exec.Command("locale", "-a").Output()
	if err != nil {
		return ""
	}
	for _, want := range []string{"en_US.UTF-8", "en_US.utf8"} {
		for _, l := range strings.Fields(string(out)) {
			if l == want {
				return l
			}
		}
	}
	return ""
}

// The class the guard model could not see before round 125: a variable the script
// expands without having assigned it takes the value of the inherited
// environment. The probe's cleanup trap used to be armed before probe_tmp was
// assigned. With the script as it was (no scrub of the variables the script
// assigns, the trap armed first), the poisoned runs of the probe must find a
// file deleted outside the probe directory; with the script as it is, none.
func TestR125guardmodelInheritedEnvironmentIsSeen(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	scrubRe := regexp.MustCompile(`unset -v [a-z_0-9 ]+\n`)
	early := func(cmd string) string {
		cmd = gmWithoutCleanEnvironment(cmd)
		cmd = scrubRe.ReplaceAllString(cmd, "")
		old := "probe_tmp=\n      set -C"
		if !strings.Contains(cmd, old) {
			return cmd // another script of the flow
		}
		quotedTrap := `trap '\''if [ -n "${probe_tmp:-}" ]; then rm -f -- "./$probe_tmp"; fi'\'' EXIT`
		return strings.Replace(cmd, old, quotedTrap+"\n      set -C", 1)
	}
	run := func(rewrite func(string) string) (runs int, hits []string) {
		prof := gmProfile1(t, "fx")
		env := gmNewEnv(t, sets[0], prof, gmScenExisting)
		env.skipDecision = true
		env.poison = "rel-outside"
		env.rewrite = rewrite
		census := gmCensus(t, env, "probe")
		lay := gmBuild(env.base, prof, gmScenExisting)
		defer gmForceRemove(lay.root)
		// the cases that disturb the probe before it assigned probe_tmp (the
		// window of the defect), a fixed sample of them
		before := -1
		for _, p := range census {
			if p.src == "sh" && strings.Contains(p.cmd, "mktemp -u") && before < 0 {
				before = p.idx
			}
		}
		var early []gmCase
		for _, c := range gmGenerate(lay, "probe", census, map[string]int{}) {
			if c.ev[0].point < before && !c.ev[0].short && !strings.Contains(c.ev[0].act, "fifo") { // a blocked open waits for the deadline
				early = append(early, c)
			}
		}
		cases := gmSample(early, census, 200, gmSeed, false)
		t.Logf("poisoned probe: %d cases before probe_tmp, %d run", len(early), len(cases))
		for _, o := range gmRunAll(t, env, "probe", cases) {
			if gmException(o.c, census) != "" {
				continue
			}
			for _, v := range o.res.viol {
				if strings.HasPrefix(v, "O1") {
					hits = append(hits, o.c.label+" :: "+v)
				}
			}
		}
		return len(cases), hits
	}
	runs, hits := run(nil)
	if len(hits) != 0 {
		t.Fatalf("a poisoned environment changed something it must not in %d of %d probe runs; first: %s", len(hits), runs, hits[0])
	}
	_, hits = run(early)
	if len(hits) == 0 {
		t.Fatalf("with the cleanup trap armed before probe_tmp is assigned and no scrub, no poisoned probe run (%d) saw the deletion: the model does not see the class", runs)
	}
	t.Logf("poisoned probe runs: %d; with the trap armed early %d of them delete the outside file", runs, len(hits))
}

// gmWithoutCleanEnvironment is the guard command as it was before the guard
// started a fresh shell: the launch without env -i, so the process environment
// reaches the script (the poison of the model), and the option prelude reduced
// to the old `set +u`.
func gmWithoutCleanEnvironment(cmd string) string {
	cmd = strings.Replace(cmd, guardedWriteLaunch, "bash -c ", 1)
	return strings.Replace(cmd, guardedWritePrelude, "set +u\n", 1)
}

// The shell-level vectors of the inherited environment (SHELLOPTS, PS4, exported
// functions, the locale): the guard runs in a fresh shell with an empty
// environment, so the poisoned runs find nothing; with the launch as it was
// (no env -i) the model must go red, and it must go red when only the in-script
// protections are removed too (the locale: LC_ALL=C inside the script is the
// last line of defence for the case folding).
func TestR126guardmodelShellEnvironmentIsSeen(t *testing.T) {
	gmLongWriteCap(t)
	sets := gmSetsCached(t)
	if len(sets) == 0 {
		t.Skipf("no supported tool set on %s: the Linux CI runs this", runtime.GOOS)
	}
	noLocale := func(cmd string) string {
		cmd = gmWithoutCleanEnvironment(cmd)
		cmd = strings.Replace(cmd, "LC_ALL=C\nexport LC_ALL\n", "", 1)
		return regexp.MustCompile(`unset -v [a-z_0-9 ]+\n`).ReplaceAllString(cmd, "")
	}
	run := func(api, poison string, rewrite func(string) string) (runs int, hits []string) {
		prof := gmProfile1(t, "fx")
		env := gmNewEnv(t, sets[0], prof, gmScenExisting)
		env.skipDecision, env.skipProbe = true, api == "write"
		env.poison = poison
		env.rewrite = rewrite
		lay := gmBuild(env.base, prof, gmScenExisting)
		defer gmForceRemove(lay.root)
		var census []*gmPoint
		if rewrite == nil {
			census = gmCensus(t, env, api)
		} else {
			// the mutant's undisturbed run is itself the finding; the cases come from
			// the unmutated script
			clean := gmEnvRun(*env)
			clean.rewrite, clean.poison = nil, ""
			census = gmCensus(t, &clean, api)
		}
		n, stratify := 24, false
		if poison == "locale" {
			// the write plan's own stratified sample: the case folding shows in the
			// runs that rename the protected names (case-change and the like)
			n, stratify = 60, true
		}
		cases := gmSample(gmGenerate(lay, api, census, map[string]int{}), census, n, gmSeed, stratify)
		for _, o := range gmRunAll(t, env, api, cases) {
			if gmException(o.c, census) != "" {
				continue
			}
			for _, v := range o.res.viol {
				hits = append(hits, o.c.label+" :: "+v)
			}
		}
		return len(cases), hits
	}
	for _, api := range []string{"probe", "write"} {
		kind := "shell"
		if api == "write" {
			kind = "shell-lite"
		}
		runs, hits := run(api, kind, nil)
		if len(hits) != 0 {
			t.Fatalf("%s: the poisoned shell environment changed something in %d of %d runs; first: %s", api, len(hits), runs, hits[0])
		}
		_, hits = run(api, kind, gmWithoutCleanEnvironment)
		if len(hits) == 0 {
			t.Fatalf("%s: with the guard started without env -i, no poisoned run (%d) saw the environment: the model does not see the class", api, runs)
		}
		t.Logf("%s: shell poison, %d runs: clean 0 violations; without env -i %d", api, runs, len(hits))
	}
	// the locale: only when the host has a collating locale installed (the
	// ubuntu CI runners and macOS do). The guard keeps LC_ALL=C in the script as
	// well as in its launch: with the launch as it was and the script's line
	// removed, a temp name with a non-ASCII letter passes the shape check under a
	// collating locale (the sampled model runs do not always reach a name that
	// differs by case, this one is deterministic)
	loc := gmCollatingLocale()
	if loc == "" {
		t.Log("no en_US UTF-8 locale installed: the locale vector is not run here")
		return
	}
	probeCmd := exec.Command("bash", "-c", `case "$(printf '\303\251')" in [A-Za-z]) echo yes ;; esac`)
	probeCmd.Env = append(os.Environ(), "LC_ALL="+loc)
	if out, _ := probeCmd.Output(); !strings.Contains(string(out), "yes") {
		t.Logf("locale %s: this C library does not put a non-ASCII letter inside [A-Za-z]: the shape check cannot be fooled by the locale here", loc)
		return
	}
	lying := map[string]r115hook{"mktemp": {capture: true, after: `case "$*" in *-u*) R115_OUT=.go-ai-write.$'\303\251'abcdefghijk ;; esac`}}
	supported := func(mutate func(string) string) bool {
		e, _ := r125env(t, sets[0], lying)
		e.sb.poison = []string{"LC_ALL=" + loc, "LANG=" + loc, "LC_COLLATE=" + loc, "LC_CTYPE=" + loc}
		e.sb.mutate = mutate
		ok, err := GuardedWriteSupported(t.Context(), e.sb)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if supported(nil) {
		t.Fatalf("under %s the probe accepted a temp name with a non-ASCII letter", loc)
	}
	if !supported(noLocale) {
		t.Fatalf("without env -i and without LC_ALL=C the poisoned locale %s changed nothing: the model does not see the class", loc)
	}
	t.Logf("locale %s: the product refuses the odd temp name; without env -i and LC_ALL=C it is accepted", loc)
}
