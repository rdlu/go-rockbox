package scan

import (
	"fmt"
	"sort"

	"github.com/rdlu/go-rockbox/tagcache"
)

// Difference is one field that differs between two entries of the same file.
type Difference struct {
	File  string `json:"file"`
	Field string `json:"field"`
	Want  string `json:"want"` // in the reference database
	Got   string `json:"got"`
}

// Comparison lists how a built database differs from a reference one (for
// example the one the player built).
type Comparison struct {
	Same        int            `json:"same"`
	OnlyRef     []string       `json:"only_ref"`
	OnlyBuilt   []string       `json:"only_built"`
	Differences []Difference   `json:"differences"`
	ByField     map[string]int `json:"by_field"`
}

var compared = []tagcache.Tag{
	tagcache.TagTitle, tagcache.TagArtist, tagcache.TagAlbum, tagcache.TagAlbumArtist, tagcache.TagGenre,
	tagcache.TagComposer, tagcache.TagComment, tagcache.TagGrouping, tagcache.TagCanonicalArtist,
	tagcache.TagYear, tagcache.TagDiscNumber, tagcache.TagTrackNumber, tagcache.TagBitrate, tagcache.TagLength,
	tagcache.TagMTime,
}

// Compare matches entries by filename and compares their tags. Unique tags
// (artist, album, …) are merged case-insensitively by Rockbox, so they are
// compared ignoring ASCII case when ref was decoded from disk.
func Compare(ref, built *tagcache.Database) *Comparison {
	c := &Comparison{ByField: map[string]int{}}
	b := map[string]*tagcache.Entry{}
	for i := range built.Entries {
		b[built.Entries[i].Filename] = &built.Entries[i]
	}
	seen := map[string]bool{}
	for i := range ref.Entries {
		r := &ref.Entries[i]
		if r.Deleted() {
			continue
		}
		g := b[r.Filename]
		if g == nil {
			c.OnlyRef = append(c.OnlyRef, r.Filename)
			continue
		}
		seen[r.Filename] = true
		same := true
		for _, t := range compared {
			w, x := r.String(t), g.String(t)
			if w == x || (t.Unique() && equalFoldASCII(w, x)) {
				continue
			}
			same = false
			c.ByField[t.String()]++
			c.Differences = append(c.Differences, Difference{r.Filename, t.String(), w, x})
		}
		if same {
			c.Same++
		}
	}
	for n := range b {
		if !seen[n] {
			c.OnlyBuilt = append(c.OnlyBuilt, n)
		}
	}
	sort.Strings(c.OnlyBuilt)
	return c
}

func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 32
		}
		if 'A' <= y && y <= 'Z' {
			y += 32
		}
		if x != y {
			return false
		}
	}
	return true
}

func (c *Comparison) String() string {
	return fmt.Sprintf("%d identical, %d differ, %d only in reference, %d only built", c.Same, len(uniqueFiles(c.Differences)), len(c.OnlyRef), len(c.OnlyBuilt))
}

func uniqueFiles(d []Difference) map[string]bool {
	m := map[string]bool{}
	for _, x := range d {
		m[x.File] = true
	}
	return m
}
