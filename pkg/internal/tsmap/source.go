package tsmap

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"path"
	"sort"
	"strings"
)

// PinnedCommit is the upstream commit the committed snapshot and map describe
// (ai@7.0.187).
const PinnedCommit = "cb13b44329"

// Source gives read-only access to a TS tree at one commit.
type Source interface {
	// Files lists the repo-relative paths of all files.
	Files() ([]string, error)
	// Read returns the content of one file.
	Read(path string) (string, error)
}

// GitSource reads a TS checkout at a commit through git (read-only plumbing:
// ls-tree, cat-file).
type GitSource struct {
	Repo   string
	Commit string
	files  []string
	blobs  map[string]string
}

// NewGitSource lists the tree of commit in repo.
func NewGitSource(repo, commit string) (*GitSource, error) {
	out, err := exec.Command("git", "-C", repo, "ls-tree", "-r", "-z", commit).Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", commit, err)
	}
	g := &GitSource{Repo: repo, Commit: commit, blobs: map[string]string{}}
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		// "<mode> blob <sha>\t<path>"
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			continue
		}
		f := strings.Fields(string(rec[:tab]))
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		p := string(rec[tab+1:])
		g.files = append(g.files, p)
		g.blobs[p] = f[2]
	}
	sort.Strings(g.files)
	return g, nil
}

func (g *GitSource) Files() ([]string, error) { return g.files, nil }

func (g *GitSource) Read(p string) (string, error) {
	sha, ok := g.blobs[p]
	if !ok {
		return "", fmt.Errorf("no such file %s at %s", p, g.Commit)
	}
	out, err := exec.Command("git", "-C", g.Repo, "cat-file", "blob", sha).Output()
	return string(out), err
}

// ReadMany reads many files with one git process (cat-file --batch): the
// object names are the process's whole input, its output is read afterwards.
func (g *GitSource) ReadMany(paths []string) (map[string]string, error) {
	var in strings.Builder
	for _, p := range paths {
		in.WriteString(g.blobs[p])
		in.WriteByte('\n')
	}
	cmd := exec.Command("git", "-C", g.Repo, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(in.String())
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git cat-file --batch: %w", err)
	}
	br := bufio.NewReader(bytes.NewReader(out))
	res := map[string]string{}
	for _, p := range paths {
		hdr, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		var sha, typ string
		var size int
		if _, err := fmt.Sscanf(hdr, "%s %s %d", &sha, &typ, &size); err != nil {
			return nil, fmt.Errorf("cat-file header %q for %s", hdr, p)
		}
		buf := make([]byte, size+1)
		if _, err := io.ReadFull(br, buf); err != nil {
			return nil, err
		}
		res[p] = string(buf[:size])
	}
	return res, nil
}

// IsTestFile reports whether a path is a TS test file in a package.
func IsTestFile(p string) bool {
	if !strings.HasPrefix(p, "packages/") || strings.Contains(p, "/node_modules/") {
		return false
	}
	b := path.Base(p)
	for _, suf := range []string{".test.ts", ".test.tsx", ".test.mjs", ".test.js", ".spec.ts", ".spec.tsx"} {
		if strings.HasSuffix(b, suf) {
			return true
		}
	}
	return false
}

// TSPackage returns the package directory name of a path (packages/<name>/...).
func TSPackage(p string) string {
	rest := strings.TrimPrefix(p, "packages/")
	if i := strings.IndexByte(rest, '/'); i > 0 {
		return rest[:i]
	}
	return rest
}

// ExtractAll extracts the cases of every test file of the source, in path
// then source order. files is the number of test files read.
func ExtractAll(s Source) (cases []Case, files []string, err error) {
	all, err := s.Files()
	if err != nil {
		return nil, nil, err
	}
	for _, p := range all {
		if IsTestFile(p) {
			files = append(files, p)
		}
	}
	var texts map[string]string
	if g, ok := s.(*GitSource); ok {
		texts, err = g.ReadMany(files)
		if err != nil {
			return nil, nil, err
		}
	}
	for _, p := range files {
		src, ok := texts[p]
		if !ok {
			if src, err = s.Read(p); err != nil {
				return nil, nil, err
			}
		}
		cases = append(cases, ExtractFile(p, src)...)
	}
	return cases, files, nil
}
