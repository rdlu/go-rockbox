package tagcache

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// TestModuleFilePaths guards the module zip. The Go module proxy refuses a
// module that contains two paths differing only in case, or a file name with
// characters outside its allowed set (emoji, for instance), and the module
// then cannot be fetched at all. Folders with their own go.mod (testdata) are
// separate modules and are not checked.
func TestModuleFilePaths(t *testing.T) {
	const allowed = "!#$%&()+,-.=@[]^_{}~ " // golang.org/x/mod/module fileNameOK
	seen := map[string]string{}
	filepath.WalkDir("..", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == ".." {
			return nil
		}
		if d.IsDir() {
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
		}
		for _, r := range d.Name() {
			if r < 0x80 && !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(allowed, r)) ||
				r >= 0x80 && !unicode.IsLetter(r) {
				t.Errorf("%s: %q is not allowed in a module file path", p, r)
			}
		}
		k := strings.ToLower(p)
		if other, ok := seen[k]; ok {
			t.Errorf("paths differ only in case: %s and %s", other, p)
		}
		seen[k] = p
		return nil
	})
}
