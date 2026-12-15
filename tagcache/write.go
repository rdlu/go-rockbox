package tagcache

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// WriteOptions control [WriteDir].
type WriteOptions struct {
	// BackupDir, when set, receives a copy of every existing database file
	// before anything is replaced.
	BackupDir string
	// KeepBackups, when > 0, removes the oldest tagcache-* backups in
	// BackupDir beyond this many.
	KeepBackups int
}

// WriteDir installs encoded database files into dir (normally
// <player>/.rockbox). Each file is written to a temporary name, synced and
// renamed into place; the master index goes last, so an interrupted write
// leaves either the old master or a complete new set. Stale tag files that
// the new set does not contain are removed.
//
// Rockbox caches the database (and may keep it in RAM), so write only while
// the player is not running from this storage, e.g. when the card is mounted
// on a computer.
func WriteDir(dir string, files map[string][]byte, o WriteOptions) error {
	if _, ok := files[MasterFile]; !ok {
		return fmt.Errorf("tagcache: %s missing from file set", MasterFile)
	}
	if o.BackupDir != "" {
		if err := Backup(dir, o.BackupDir); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		if o.KeepBackups > 0 {
			old, _ := filepath.Glob(filepath.Join(o.BackupDir, "tagcache-*"))
			sort.Strings(old) // timestamps sort chronologically
			for len(old) > o.KeepBackups {
				os.RemoveAll(old[0])
				old = old[1:]
			}
		}
	}
	names := make([]string, 0, len(files))
	for n := range files {
		if n != MasterFile {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	names = append(names, MasterFile)

	tmp := map[string]string{}
	defer func() {
		for _, p := range tmp {
			os.Remove(p)
		}
	}()
	for _, n := range names {
		p := filepath.Join(dir, ".tagcache-"+n+".new")
		if err := writeSync(p, files[n]); err != nil {
			return err
		}
		tmp[n] = p
	}
	for _, n := range names {
		if err := os.Rename(tmp[n], filepath.Join(dir, n)); err != nil {
			return err
		}
		delete(tmp, n)
	}
	// Remove tag files from an older layout that this set does not replace.
	existing, _ := filepath.Glob(filepath.Join(dir, "database_*.tcd"))
	for _, p := range existing {
		if _, ok := files[filepath.Base(p)]; !ok {
			os.Remove(p)
		}
	}
	return nil
}

func writeSync(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Backup copies the database files (database_*.tcd and the changelog) from
// dir into a new timestamped folder under dest and returns nil when there is
// nothing to back up.
func Backup(dir, dest string) error {
	matches, _ := filepath.Glob(filepath.Join(dir, "database_*"))
	if len(matches) == 0 {
		return nil
	}
	to, err := newBackupDir(dest)
	if err != nil {
		return err
	}
	for _, m := range matches {
		if strings.HasPrefix(filepath.Base(m), ".") {
			continue
		}
		if err := copyFile(m, filepath.Join(to, filepath.Base(m))); err != nil {
			return err
		}
	}
	return nil
}

// now is the clock used to name backups; tests replace it.
var now = time.Now

// newBackupDir creates and returns an empty folder under dest named
// tagcache-YYYYMMDD-HHMMSS, adding -02, -03, ... when a backup made in the
// same second already has that name, so backups never share a folder.
// The names sort chronologically, which pruning relies on.
func newBackupDir(dest string) (string, error) {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return "", err
	}
	base := filepath.Join(dest, "tagcache-"+now().Format("20060102-150405"))
	for i := 1; i < 100; i++ {
		to := base
		if i > 1 {
			to = fmt.Sprintf("%s-%02d", base, i)
		}
		err := os.Mkdir(to, 0o755)
		if err == nil {
			return to, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("too many backups named %s", filepath.Base(base))
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
