package tagcache

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoCaseCollisions guards the module zip: the Go module proxy rejects a
// module containing two paths that differ only in case, which would make the
// module impossible to fetch. Fixture case clashes belong in tags, not paths.
func TestNoCaseCollisions(t *testing.T) {
	seen := map[string]string{}
	filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || (strings.HasPrefix(d.Name(), ".") && p != "..")) {
			return filepath.SkipDir
		}
		k := strings.ToLower(p)
		if other, ok := seen[k]; ok {
			t.Errorf("paths differ only in case: %s and %s", other, p)
		}
		seen[k] = p
		return nil
	})
}
