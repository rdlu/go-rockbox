package tagcache

import (
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
)

// AudioExtensions are the file extensions of formats Rockbox indexes.
var AudioExtensions = map[string]bool{
	".mp3": true, ".mp2": true, ".mpa": true, ".ogg": true, ".oga": true, ".opus": true,
	".flac": true, ".m4a": true, ".m4b": true, ".mp4": true, ".aac": true, ".wav": true,
	".wv": true, ".ape": true, ".mpc": true, ".wma": true, ".aiff": true, ".aif": true,
	".tta": true, ".spx": true, ".alac": true,
}

// Report is the result of [Check].
type Report struct {
	Indexed    int      `json:"indexed"`
	NotIndexed []string `json:"not_indexed"` // audio files the database does not know
	Missing    []string `json:"missing"`     // database entries whose file is gone
	Mangled    []string `json:"mangled"`     // indexed under a name with characters replaced by '?'
}

// Check compares the audio files under a player's root (the folder that
// holds .rockbox) with the database entries. Hidden folders are skipped.
func Check(root string, db *Database) (*Report, error) {
	return CheckFS(os.DirFS(root), db)
}

// CheckFS is [Check] for a player reached through fsys, rooted at the
// folder that holds .rockbox.
func CheckFS(fsys fs.FS, db *Database) (*Report, error) {
	disk := map[string]bool{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && p != "." {
			return fs.SkipDir
		}
		if !d.IsDir() && AudioExtensions[strings.ToLower(path.Ext(p))] {
			disk["/"+p] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	indexed := map[string]bool{}
	for _, e := range db.Live() {
		indexed[e.Filename] = true
	}
	var r Report
	for p := range disk {
		switch {
		case indexed[p]:
			r.Indexed++
		case indexed[Mangle(p)]:
			r.Mangled = append(r.Mangled, p)
		default:
			r.NotIndexed = append(r.NotIndexed, p)
		}
	}
	for p := range indexed {
		if !disk[p] && !strings.Contains(p, "?") {
			r.Missing = append(r.Missing, p)
		}
	}
	sort.Strings(r.NotIndexed)
	sort.Strings(r.Missing)
	sort.Strings(r.Mangled)
	return &r, nil
}

// Mangle returns p with every character outside the Basic Multilingual
// Plane replaced by "??", which is how some players' filesystem layers
// report such names (one '?' per UTF-16 surrogate).
func Mangle(p string) string {
	var b strings.Builder
	for _, r := range p {
		if r > 0xFFFF {
			b.WriteString("??")
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
