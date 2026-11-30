package scan

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rdlu/go-rockbox/tagcache"
)

// tree copies testdata/tree (the audio the golden databases were built from
// by Rockbox's own database tool) and restores the fixture mtime, which git
// does not keep.
func tree(t *testing.T) string {
	t.Helper()
	var fx struct {
		MTime int64 `json:"mtime"`
	}
	b, err := os.ReadFile("../testdata/fixture.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "player")
	if out, err := exec.Command("cp", "-r", "../testdata/tree", dst).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	mt := time.Unix(fx.MTime, 0)
	filepath.Walk(dst, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			os.Chtimes(p, mt, mt)
		}
		return nil
	})
	return dst
}

func golden(t *testing.T, variant string) *tagcache.Database {
	t.Helper()
	db, err := tagcache.ReadFS(os.DirFS(filepath.Join("../testdata/golden", variant)))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

// TestBuildMatchesRockbox builds the database from the fixture audio and
// requires every entry to equal what Rockbox's own tool stored, and the
// encoded files to be byte-identical.
func TestBuildMatchesRockbox(t *testing.T) {
	root := tree(t)
	db, rep, err := Build(context.Background(), root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) > 0 {
		t.Fatalf("problems: %+v", rep.Problems)
	}
	for _, variant := range []string{"upstream", "firsttrack"} {
		ref := golden(t, variant)
		c := Compare(ref, db)
		if len(c.Differences) > 0 || len(c.OnlyRef) > 0 || len(c.OnlyBuilt) > 0 {
			t.Fatalf("%s: %s\n%+v\nonly ref %v\nonly built %v", variant, c, c.Differences, c.OnlyRef, c.OnlyBuilt)
		}
		uref := tagcache.RefNone
		if variant == "firsttrack" {
			uref = tagcache.RefFirstTrack
		}
		// Rockbox orders entries by directory order; use the reference
		// order to compare bytes.
		byName := map[string]tagcache.Entry{}
		for _, e := range db.Entries {
			byName[e.Filename] = e
		}
		ordered := &tagcache.Database{Header: ref.Header}
		for _, e := range ref.Entries {
			ordered.Entries = append(ordered.Entries, byName[e.Filename])
		}
		files, err := tagcache.Encode(ordered, tagcache.EncodeOptions{ByteOrder: ref.ByteOrder, UniqueRef: uref})
		if err != nil {
			t.Fatal(err)
		}
		for name, data := range files {
			want, err := os.ReadFile(filepath.Join("../testdata/golden", variant, name))
			if err != nil {
				t.Fatal(err)
			}
			if string(want) != string(data) {
				t.Errorf("%s/%s differs from Rockbox's", variant, name)
			}
		}
	}
}

func TestBuildIncrementalKeepsStats(t *testing.T) {
	root := tree(t)
	first, _, err := Build(context.Background(), root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	// The player recorded some plays.
	for i := range first.Entries {
		if filepath.Base(first.Entries[i].Filename) == "01. One.opus" {
			first.Entries[i].PlayCount, first.Entries[i].Rating, first.Entries[i].LastPlayed = 7, 4, 99
		}
	}
	// One file renamed, one deleted, one retagged (mtime changes).
	album := filepath.Join(root, "Music/Artist A/2020 - First")
	os.Rename(filepath.Join(album, "01. One.opus"), filepath.Join(album, "01 - One.opus"))
	os.Remove(filepath.Join(root, "Music/Misc/Long.opus"))
	later := time.Now()
	os.Chtimes(filepath.Join(album, "02. Two.opus"), later, later)

	db, rep, err := Build(context.Background(), root, Options{
		Previous: first,
		Rename:   map[string]string{"/Music/Artist A/2020 - First/01. One.opus": "/Music/Artist A/2020 - First/01 - One.opus"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Read != 2 || rep.Reused != len(first.Entries)-3 || rep.Removed != 1 || rep.StatsKept != 1 {
		t.Errorf("report %+v", rep)
	}
	for _, e := range db.Entries {
		if filepath.Base(e.Filename) == "01 - One.opus" && (e.PlayCount != 7 || e.Rating != 4 || e.LastPlayed != 99) {
			t.Errorf("statistics lost on rename: %+v", e)
		}
	}
}

func TestBuildMangleAndIgnore(t *testing.T) {
	root := tree(t)
	os.WriteFile(filepath.Join(root, "Music/Misc/database.ignore"), nil, 0o644)
	os.MkdirAll(filepath.Join(root, ".hidden"), 0o755)
	os.WriteFile(filepath.Join(root, ".hidden/x.opus"), []byte("junk"), 0o644)
	db, rep, err := Build(context.Background(), root, Options{Mangle: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) > 0 {
		t.Errorf("hidden folder scanned: %+v", rep.Problems)
	}
	var emoji bool
	for _, e := range db.Entries {
		if filepath.Dir(e.Filename) == "/Music/Misc" {
			t.Errorf("ignored folder indexed: %s", e.Filename)
		}
		if e.Filename == "/Music/Björk/1997 - Ägypten/01. Émoji ??.opus" {
			emoji = true
		}
	}
	if !emoji {
		t.Error("emoji name not mangled")
	}
}

func TestBuildMatchRenames(t *testing.T) {
	root := tree(t)
	first, _, err := Build(context.Background(), root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for i := range first.Entries {
		if filepath.Base(first.Entries[i].Filename) == "Lonely.opus" {
			first.Entries[i].PlayCount = 3
		}
	}
	os.MkdirAll(filepath.Join(root, "Music/Moved"), 0o755)
	os.Rename(filepath.Join(root, "Music/Solo/Lonely.opus"), filepath.Join(root, "Music/Moved/01. Lonely.opus"))
	db, rep, err := Build(context.Background(), root, Options{Previous: first, MatchRenames: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.StatsKept != 1 || rep.Removed != 0 {
		t.Errorf("report %+v", rep)
	}
	for _, e := range db.Entries {
		if e.Filename == "/Music/Moved/01. Lonely.opus" && e.PlayCount != 3 {
			t.Errorf("play count not carried: %+v", e)
		}
	}
}

// TestCardMatchesPlayer re-reads every file on a real player and compares
// the result with the database the player built itself. Files changed since
// the player's last update show up as differences in mtime only.
func TestCardMatchesPlayer(t *testing.T) {
	root := os.Getenv("ROCKBOX_CARD")
	if root == "" {
		t.Skip("set ROCKBOX_CARD to a mounted player")
	}
	prev, err := tagcache.ReadDir(filepath.Join(root, ".rockbox"))
	if err != nil {
		t.Fatal(err)
	}
	db, rep, err := Build(context.Background(), root, Options{Reread: true, Mangle: DetectMangle(root, prev)})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range rep.Problems {
		t.Errorf("unreadable: %s: %s", p.File, p.Err)
	}
	c := Compare(prev, db)
	changed := map[string]bool{}
	for _, d := range c.Differences {
		if d.Field == "mtime" {
			changed[d.File] = true
		}
	}
	bad := 0
	for _, d := range c.Differences {
		if !changed[d.File] {
			bad++
			if bad <= 30 {
				t.Errorf("%s %s: player %q, built %q", d.File, d.Field, d.Want, d.Got)
			}
		}
	}
	t.Logf("%s; %d files changed since the player's last update; %d not on the card any more, %d not yet indexed",
		c, len(changed), len(c.OnlyRef), len(c.OnlyBuilt))
}

// TestBuildThroughFS indexes a player known only by its listing (an
// fstest.MapFS with no file contents, as a remote player would be) and
// reads tags from a local copy through Options.Local: the result must
// match a build from the real folder.
func TestBuildThroughFS(t *testing.T) {
	root := tree(t)
	want, _, err := Build(context.Background(), root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	listing := fstest.MapFS{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == root {
			return err
		}
		info, _ := d.Info()
		rel, _ := filepath.Rel(root, p)
		listing[filepath.ToSlash(rel)] = &fstest.MapFile{Mode: info.Mode(), ModTime: info.ModTime()}
		return nil
	})
	var asked []string
	got, rep, err := Build(context.Background(), "/nonexistent", Options{
		FS: listing,
		Local: func(name string) (string, error) {
			asked = append(asked, name)
			return filepath.Join(root, filepath.FromSlash(name)), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) > 0 {
		t.Fatalf("problems: %+v", rep.Problems)
	}
	if len(asked) == 0 || asked[0][0] != '/' {
		t.Fatalf("Local should get player paths, got %q", asked)
	}
	if c := Compare(want, got); len(c.Differences) > 0 || len(c.OnlyRef) > 0 || len(c.OnlyBuilt) > 0 {
		t.Fatalf("%s\n%+v\nonly local %v\nonly FS %v", c, c.Differences, c.OnlyRef, c.OnlyBuilt)
	}
	a, err := tagcache.Check(root, want)
	if err != nil {
		t.Fatal(err)
	}
	b, err := tagcache.CheckFS(listing, want)
	if err != nil {
		t.Fatal(err)
	}
	if a.Indexed != b.Indexed || len(a.NotIndexed) != len(b.NotIndexed) || len(a.Missing) != len(b.Missing) || a.Indexed == 0 {
		t.Fatalf("Check %+v, CheckFS %+v", a, b)
	}
}
