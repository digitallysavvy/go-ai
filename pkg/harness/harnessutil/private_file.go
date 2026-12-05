package harnessutil

import (
	"os"
	"path/filepath"
)

// privateFileOps is the seam the unit test uses to inject a failure at each
// step of WritePrivateFile; production code never replaces it.
var privateFileOps = struct {
	write  func(f *os.File, data []byte) error
	sync   func(f *os.File) error
	rename func(from, to string) error
	close  func(f *os.File) error
}{
	write:  func(f *os.File, data []byte) error { _, err := f.Write(data); return err },
	sync:   func(f *os.File) error { return f.Sync() },
	rename: os.Rename,
	close:  func(f *os.File) error { return f.Close() },
}

// WritePrivateFile atomically replaces path with data for host-side
// credential files (OAuth tokens, auth stores).
//
//   - A missing parent directory is created at 0700 (an existing directory is
//     left as it is: it belongs to the user, its mode is not ours to change).
//   - The data goes to a temporary file in the same directory with a random
//     name, created with O_CREATE|O_EXCL at mode 0600 (os.CreateTemp). A
//     symlink planted at a guessed name is never followed, and the content is
//     never on disk with a wider mode.
//   - The file is synced, closed and renamed over path. On any error the
//     temporary file is removed.
//   - If path itself is a symlink, rename replaces the link; it never writes
//     through it, so the link's old target is untouched.
//
// Rename replaces an existing file on Windows too (Go uses MoveFileEx with
// MOVEFILE_REPLACE_EXISTING).
func WritePrivateFile(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	closed := false
	defer func() {
		if err != nil {
			if !closed {
				_ = f.Close()
			}
			_ = os.Remove(tmp)
		}
	}()
	if err = privateFileOps.write(f, data); err != nil {
		return err
	}
	if err = privateFileOps.sync(f); err != nil {
		return err
	}
	closed = true
	if err = privateFileOps.close(f); err != nil {
		return err
	}
	return privateFileOps.rename(tmp, path)
}
