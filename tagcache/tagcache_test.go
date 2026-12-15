package tagcache

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func sample() *Database {
	db := &Database{Header: Header{Serial: 7, CommitID: 3}}
	for _, e := range []Entry{
		{Filename: "/Music/B/b.opus", Title: "b", Artist: "Zed", Album: "Alpha", Year: 2001, TrackNumber: 2, PlayCount: 4, LastPlayed: 6},
		{Filename: "/Music/A/a.opus", Title: "a", Artist: "zed", Album: "Beta", Genre: "Jazz", Rating: 5},
		{Filename: "/Music/C/c.flac", Title: "Ç", Artist: "Ångström", Composer: "Bach", MTime: 1700000000},
	} {
		e.Normalize()
		db.Entries = append(db.Entries, e)
	}
	return db
}

func decodeFiles(t *testing.T, files map[string][]byte) *Database {
	t.Helper()
	m := fstest.MapFS{}
	for n, b := range files {
		m[n] = &fstest.MapFile{Data: b}
	}
	db, err := ReadFS(m)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRoundTripBothByteOrders(t *testing.T) {
	src := sample()
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, ref := range []UniqueRef{RefNone, RefFirstTrack} {
			files, err := Encode(src, EncodeOptions{ByteOrder: order, UniqueRef: ref})
			if err != nil {
				t.Fatal(err)
			}
			db := decodeFiles(t, files)
			if db.ByteOrder != order {
				t.Errorf("decoded byte order %v, want %v", db.ByteOrder, order)
			}
			if db.Header.Serial != 7 || db.Header.CommitID != 3 || db.Header.Dirty {
				t.Errorf("header %+v", db.Header)
			}
			want := sample().Entries
			// "Zed" and "zed" are one unique artist: the first spelling wins.
			want[1].Artist, want[1].CanonicalArtist = "Zed", "Zed"
			if !reflect.DeepEqual(db.Entries, want) {
				t.Errorf("%v/%v round trip:\n got %+v\nwant %+v", order, ref, db.Entries, want)
			}
			// Re-encoding the decoded database is stable.
			again, _ := Encode(db, EncodeOptions{ByteOrder: order, UniqueRef: ref})
			for n := range files {
				if !bytes.Equal(files[n], again[n]) {
					t.Errorf("%s changes on re-encode", n)
				}
			}
		}
	}
}

func TestEncodeDropsDeleted(t *testing.T) {
	db := sample()
	db.Entries[0].Flags |= FlagDeleted
	files, err := Encode(db, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := decodeFiles(t, files)
	if len(got.Entries) != 2 || got.Entries[0].Filename != "/Music/A/a.opus" {
		t.Errorf("deleted entry kept: %+v", got.Entries)
	}
}

func TestEncodeErrors(t *testing.T) {
	if _, err := Encode(&Database{Entries: []Entry{{Title: "x"}}}, EncodeOptions{}); err == nil {
		t.Error("entry without filename accepted")
	}
	long := Entry{Filename: "/a", Title: strings.Repeat("x", MaxTagLen+1)}
	if _, err := Encode(&Database{Entries: []Entry{long}}, EncodeOptions{}); err == nil {
		t.Error("over-long tag accepted")
	}
}

func TestNormalize(t *testing.T) {
	e := Entry{Filename: "/f", Title: "T", AlbumArtist: "AA", Comment: strings.Repeat("c", MaxTagLen+5)}
	e.Normalize()
	switch {
	case e.Artist != Untagged, e.Genre != Untagged:
		t.Errorf("empty tags not replaced: %+v", e)
	case e.Grouping != "T":
		t.Errorf("grouping = %q, want title", e.Grouping)
	case e.CanonicalArtist != "AA":
		t.Errorf("canonical artist = %q, want album artist", e.CanonicalArtist)
	case e.TrackNumber != -1:
		t.Errorf("track = %d, want -1", e.TrackNumber)
	case len(e.Comment) != MaxTagLen:
		t.Errorf("comment not truncated: %d", len(e.Comment))
	}
	e = Entry{Artist: "A", AlbumArtist: "AA"}
	e.Normalize()
	if e.CanonicalArtist != "A" {
		t.Errorf("canonical artist = %q, want artist", e.CanonicalArtist)
	}
}

func TestCompareTags(t *testing.T) {
	ordered := []string{Untagged, "!!!", "10cc", "abc", "ABD", "b", "Zed", "Ångström"}
	for i := 1; i < len(ordered); i++ {
		if compareTags(ordered[i-1], ordered[i]) >= 0 {
			t.Errorf("%q should sort before %q", ordered[i-1], ordered[i])
		}
	}
	if compareTags("Abc", "aBC") != 0 {
		t.Error("comparison must ignore ASCII case")
	}
	if compareTags("Ä", "ä") == 0 {
		t.Error("Rockbox folds ASCII only; Ä and ä differ")
	}
}

func TestTagNames(t *testing.T) {
	for tg := Tag(0); tg < TagCount; tg++ {
		p, err := ParseTag(tg.String())
		if err != nil || p != tg {
			t.Errorf("ParseTag(%q) = %v, %v", tg.String(), p, err)
		}
	}
	if !TagYear.Numeric() || TagTitle.Numeric() || !TagTitle.Sorted() || TagTitle.Unique() || TagFilename.Sorted() || !TagCanonicalArtist.Unique() {
		t.Error("tag classification wrong")
	}
}

func TestBadMagic(t *testing.T) {
	m := fstest.MapFS{MasterFile: {Data: make([]byte, 64)}}
	if _, err := ReadFS(m); err == nil || !strings.Contains(err.Error(), "magic") {
		t.Errorf("want magic error, got %v", err)
	}
}

func TestWriteDir(t *testing.T) {
	dir, backups := t.TempDir(), t.TempDir()
	stale := filepath.Join(dir, "database_99.tcd")
	os.WriteFile(stale, []byte("old"), 0o644)
	files, _ := Encode(sample(), EncodeOptions{})
	if err := WriteDir(dir, files, WriteOptions{BackupDir: backups}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("stale tag file not removed")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".tagcache-*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
	if b, _ := filepath.Glob(filepath.Join(backups, "tagcache-*", "database_99.tcd")); len(b) != 1 {
		t.Error("backup missing")
	}
	db, err := ReadDir(dir)
	if err != nil || len(db.Entries) != 3 {
		t.Fatalf("read back: %v %v", db, err)
	}
	for _, n := range []string{"tagcache-20000101-000000", "tagcache-20000102-000000"} {
		os.MkdirAll(filepath.Join(backups, n), 0o755)
	}
	if err := WriteDir(dir, files, WriteOptions{BackupDir: backups, KeepBackups: 2}); err != nil {
		t.Fatal(err)
	}
	// Each write makes its own backup, so the two real ones are the newest
	// and the older pair goes.
	b, _ := filepath.Glob(filepath.Join(backups, "tagcache-*"))
	if len(b) != 2 || strings.HasPrefix(filepath.Base(b[0]), "tagcache-2000") {
		t.Errorf("backups not pruned to the newest 2: %v", b)
	}
}

func TestBackupSameSecond(t *testing.T) {
	defer func(f func() time.Time) { now = f }(now)
	at := time.Date(2026, 12, 15, 11, 36, 10, 0, time.Local)
	now = func() time.Time { return at }

	dir, backups := t.TempDir(), t.TempDir()
	for _, v := range []string{"one", "two", "three"} {
		os.WriteFile(filepath.Join(dir, MasterFile), []byte(v), 0o644)
		if err := Backup(dir, backups); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{
		"tagcache-20261215-113610":    "one",
		"tagcache-20261215-113610-02": "two",
		"tagcache-20261215-113610-03": "three",
	}
	got, _ := filepath.Glob(filepath.Join(backups, "tagcache-*"))
	if len(got) != len(want) {
		t.Fatalf("backups: %v", got)
	}
	for _, g := range got {
		n := filepath.Base(g)
		data, _ := os.ReadFile(filepath.Join(g, MasterFile))
		if want[n] != string(data) {
			t.Errorf("%s holds %q, want %q", n, data, want[n])
		}
	}
}

func FuzzReadFS(f *testing.F) {
	files, _ := Encode(sample(), EncodeOptions{})
	f.Add(files[MasterFile], files[TagFileName(TagTitle)])
	f.Fuzz(func(t *testing.T, master, title []byte) {
		m := fstest.MapFS{}
		for n, b := range files {
			m[n] = &fstest.MapFile{Data: b}
		}
		m[MasterFile] = &fstest.MapFile{Data: master}
		m[TagFileName(TagTitle)] = &fstest.MapFile{Data: title}
		_, _ = ReadFS(m) // must not panic
		_, _ = ReadTagFile(m, TagTitle)
	})
}
