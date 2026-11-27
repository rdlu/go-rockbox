package tagcache

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The golden databases in testdata/golden were built by Rockbox's own
// database tool (tools/database) from the fixture in testdata/fixture.json;
// see internal/cmd/gengolden. "upstream" is stock Rockbox, "firsttrack" is a
// build whose unique tag entries reference their first track.
var variants = []struct {
	name string
	ref  UniqueRef
}{
	{"upstream", RefNone},
	{"firsttrack", RefFirstTrack},
}

type fixture struct {
	MTime  uint32 `json:"mtime"`
	Tracks []struct {
		Path string            `json:"path"`
		Tags map[string]string `json:"tags"`
	} `json:"tracks"`
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	b, err := os.ReadFile("../testdata/fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx fixture
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	return fx
}

func goldenFS(name string) fs.FS { return os.DirFS(filepath.Join("../testdata/golden", name)) }

// expected builds the entry Rockbox should store for a fixture track, from
// the fixture alone (independent of the decoder).
func expected(path string, tags map[string]string) Entry {
	num := func(k string) int32 {
		n, err := strconv.Atoi(tags[k])
		if err != nil {
			return 0
		}
		return int32(n)
	}
	e := Entry{
		Filename: "/" + path, Title: tags["TITLE"], Artist: tags["ARTIST"], Album: tags["ALBUM"],
		AlbumArtist: tags["ALBUMARTIST"], Genre: tags["GENRE"], Composer: tags["COMPOSER"],
		Comment: tags["COMMENT"], Grouping: tags["GROUPING"],
		Year: num("DATE"), DiscNumber: num("DISCNUMBER"), TrackNumber: num("TRACKNUMBER"),
	}
	e.Normalize()
	return e
}

func TestGoldenDecode(t *testing.T) {
	fx := loadFixture(t)
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			db, err := ReadFS(goldenFS(v.name))
			if err != nil {
				t.Fatal(err)
			}
			if db.ByteOrder != binary.LittleEndian {
				t.Errorf("byte order %v", db.ByteOrder)
			}
			if db.Header.CommitID != 1 || db.Header.Dirty || int(db.Header.EntryCount) != len(fx.Tracks) {
				t.Errorf("header %+v", db.Header)
			}
			byName := map[string]Entry{}
			for _, e := range db.Entries {
				byName[e.Filename] = e
			}
			for _, tr := range fx.Tracks {
				want := expected(tr.Path, tr.Tags)
				got, ok := byName[want.Filename]
				if !ok {
					t.Errorf("%s: not in database", want.Filename)
					continue
				}
				for _, tag := range StringTags {
					w, g := want.String(tag), got.String(tag)
					// Unique tags are merged case-insensitively; the first
					// spelling scanned wins, so only the folded value is fixed.
					if tag.Unique() {
						w, g = strings.ToLower(w), strings.ToLower(g)
					}
					if w != g {
						t.Errorf("%s %s: got %q, want %q", tr.Path, tag, got.String(tag), want.String(tag))
					}
				}
				for _, tag := range []Tag{TagYear, TagDiscNumber, TagTrackNumber} {
					if got.Numeric(tag) != want.Numeric(tag) {
						t.Errorf("%s %s: got %d, want %d", tr.Path, tag, got.Numeric(tag), want.Numeric(tag))
					}
				}
				if got.MTime != fx.MTime {
					t.Errorf("%s mtime: got %d, want %d", tr.Path, got.MTime, fx.MTime)
				}
				if got.Length <= 0 || got.Bitrate <= 0 {
					t.Errorf("%s: length %d bitrate %d", tr.Path, got.Length, got.Bitrate)
				}
				if got.PlayCount != 0 || got.Flags != 0 {
					t.Errorf("%s: fresh entry has playcount %d flags %#x", tr.Path, got.PlayCount, got.Flags)
				}
			}
		})
	}
}

// TestGoldenReencode decodes each golden database and encodes it again; the
// result must match Rockbox's files byte for byte.
func TestGoldenReencode(t *testing.T) {
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			fsys := goldenFS(v.name)
			db, err := ReadFS(fsys)
			if err != nil {
				t.Fatal(err)
			}
			album, err := ReadTagFile(fsys, TagAlbum)
			if err != nil {
				t.Fatal(err)
			}
			if got := DetectUniqueRef(album); got != v.ref {
				t.Errorf("DetectUniqueRef = %v, want %v", got, v.ref)
			}
			files, err := Encode(db, EncodeOptions{UniqueRef: v.ref})
			if err != nil {
				t.Fatal(err)
			}
			assertSameFiles(t, fsys, files)
		})
	}
}

// TestGoldenEncodeFromFixture builds entries from the fixture alone (plus
// the values only an audio decoder knows: length, bitrate) and encodes them in
// the oracle's scan order. Unique-tag spellings, sorting, padding and offsets
// are all computed by the encoder.
func TestGoldenEncodeFromFixture(t *testing.T) {
	fx := loadFixture(t)
	tags := map[string]map[string]string{}
	for _, tr := range fx.Tracks {
		tags["/"+tr.Path] = tr.Tags
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			fsys := goldenFS(v.name)
			oracle, err := ReadFS(fsys)
			if err != nil {
				t.Fatal(err)
			}
			db := &Database{Header: oracle.Header}
			for _, o := range oracle.Entries {
				e := expected(strings.TrimPrefix(o.Filename, "/"), tags[o.Filename])
				e.Length, e.Bitrate, e.MTime = o.Length, o.Bitrate, o.MTime
				db.Entries = append(db.Entries, e)
			}
			files, err := Encode(db, EncodeOptions{UniqueRef: v.ref})
			if err != nil {
				t.Fatal(err)
			}
			assertSameFiles(t, fsys, files)
		})
	}
}

func assertSameFiles(t *testing.T, fsys fs.FS, files map[string][]byte) {
	t.Helper()
	names, _ := fs.Glob(fsys, "database_*.tcd")
	if len(names) != len(files) {
		t.Errorf("encoded %d files, oracle has %d", len(files), len(names))
	}
	for _, n := range names {
		want, _ := fs.ReadFile(fsys, n)
		got, ok := files[n]
		if !ok {
			t.Errorf("%s: not encoded", n)
			continue
		}
		if !bytes.Equal(got, want) {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			t.Errorf("%s: differs at byte %d (got %d bytes, want %d)", n, i, len(got), len(want))
		}
	}
}

func TestGoldenTagFiles(t *testing.T) {
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			fsys := goldenFS(v.name)
			db, err := ReadFS(fsys)
			if err != nil {
				t.Fatal(err)
			}
			for _, tag := range StringTags {
				tf, err := ReadTagFile(fsys, tag)
				if err != nil {
					t.Fatal(err)
				}
				seen := map[string]bool{}
				for i, e := range tf.Entries {
					if tag.Sorted() && i > 0 && compareTags(tf.Entries[i-1].Value, e.Value) > 0 {
						t.Errorf("%s not sorted: %q before %q", tag, tf.Entries[i-1].Value, e.Value)
					}
					if tag.Sorted() && (e.Length+tagEntryHeader)%8 != 0 {
						t.Errorf("%s %q: length %d not padded", tag, e.Value, e.Length)
					}
					if tag.Unique() {
						k := strings.ToLower(e.Value)
						if seen[k] {
							t.Errorf("%s: %q stored twice", tag, e.Value)
						}
						seen[k] = true
						if (v.ref == RefNone) != (e.IdxID == -1) {
							t.Errorf("%s %q: idx_id %d with %v", tag, e.Value, e.IdxID, v.ref)
						}
					} else if e.IdxID < 0 || int(e.IdxID) >= len(db.Entries) || db.Entries[e.IdxID].String(tag) != e.Value {
						t.Errorf("%s %q: idx_id %d does not point back to its entry", tag, e.Value, e.IdxID)
					}
				}
				if tag.Sorted() && len(tf.Entries) > 0 && tf.Entries[0].Value != Untagged {
					t.Errorf("%s: first entry %q, want %s", tag, tf.Entries[0].Value, Untagged)
				}
			}
		})
	}
}

// TestRealDatabase round-trips a database from a real player when
// ROCKBOX_DB points at its .rockbox directory.
func TestRealDatabase(t *testing.T) {
	dir := os.Getenv("ROCKBOX_DB")
	if dir == "" {
		t.Skip("set ROCKBOX_DB=/path/to/.rockbox to test a real database")
	}
	fsys := os.DirFS(dir)
	db, err := ReadFS(fsys)
	if err != nil {
		t.Fatal(err)
	}
	album, err := ReadTagFile(fsys, TagAlbum)
	if err != nil {
		t.Fatal(err)
	}
	files, err := Encode(db, EncodeOptions{ByteOrder: db.ByteOrder, UniqueRef: DetectUniqueRef(album)})
	if err != nil {
		t.Fatal(err)
	}
	if len(db.Live()) != len(db.Entries) {
		t.Skip("database has deleted entries; a re-encode drops them, so bytes differ")
	}
	assertSameFiles(t, fsys, files)
	t.Logf("%d entries round-tripped", len(db.Entries))
}
