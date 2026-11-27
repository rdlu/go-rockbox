package tagcache_test

import (
	"fmt"
	"log"
	"os"

	"github.com/rdlu/go-rockbox/tagcache"
)

// Read a database and list its tracks. On a real player, use
// tagcache.ReadDir("/run/media/me/PLAYER/.rockbox").
//
// Unique tags are stored once per case-insensitive value, so tracks tagged
// "Artist A" and "ARTIST A" (or "Pop" and "pop") share one spelling. Entries
// come in master index order, which is not sorted.
func ExampleReadFS() {
	db, err := tagcache.ReadFS(os.DirFS("../testdata/golden/upstream"))
	if err != nil {
		log.Fatal(err)
	}
	for _, e := range db.Live() {
		if e.Album == "First" {
			fmt.Printf("%d. %s - %s (%s, %d)\n", e.TrackNumber, e.Artist, e.Title, e.Genre, e.Year)
		}
	}
	// Output:
	// 5. ARTIST A - id (<Untagged>, 2020)
	// 4. ARTIST A - ID (Pop, 2020)
	// 3. ARTIST A - ID (Pop, 2020)
	// 2. Artist A / Guest - Two (Pop, 2020)
	// 1. ARTIST A - One (Pop, 2020)
}

// Look at one tag file as it is stored: each value once, sorted
// case-insensitively, with the offset the master index points at.
func ExampleReadTagFile() {
	tf, err := tagcache.ReadTagFile(os.DirFS("../testdata/golden/upstream"), tagcache.TagArtist)
	if err != nil {
		log.Fatal(err)
	}
	for _, e := range tf.Entries {
		fmt.Printf("%4d %q\n", e.Offset, e.Value)
	}
	fmt.Println(tagcache.DetectUniqueRef(tf) == tagcache.RefNone)
	// Output:
	//   12 "<Untagged>"
	//   36 "!!!"
	//   52 "10cc"
	//   68 "ARTIST A"
	//   92 "Artist A / Guest"
	//  124 "Björk"
	//  140 "Long Artist"
	//  164 "Mp3 Artist"
	// true
}

// Build a database from scratch. Normalize applies the rules Rockbox uses
// when it adds a file; Encode sorts, de-duplicates and pads the tag files.
func ExampleEncode() {
	e := tagcache.Entry{
		Filename: "/Music/Artist/Album/01. Song.flac",
		Title:    "Song",
		Artist:   "Artist",
		Album:    "Album",
		Year:     2024,
		Length:   215000,
	}
	e.Normalize()
	fmt.Printf("genre=%q grouping=%q track=%d\n", e.Genre, e.Grouping, e.TrackNumber)

	files, err := tagcache.Encode(&tagcache.Database{Entries: []tagcache.Entry{e}}, tagcache.EncodeOptions{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(files), "files,", len(files[tagcache.MasterFile]), "bytes of master index")

	// To install them on a mounted player:
	//   tagcache.WriteDir(dir, files, tagcache.WriteOptions{BackupDir: backups})

	// Output:
	// genre="<Untagged>" grouping="Song" track=-1
	// 11 files, 120 bytes of master index
}

// Change runtime statistics and write the database back. Encode keeps the
// header's serial and commit id, so the player carries on where it left off.
func ExampleWriteDir() {
	dir, _ := os.MkdirTemp("", "player")
	defer os.RemoveAll(dir)

	db, err := tagcache.ReadFS(os.DirFS("../testdata/golden/upstream"))
	if err != nil {
		log.Fatal(err)
	}
	for i := range db.Entries {
		if db.Entries[i].Title == "Lonely" {
			db.Entries[i].Rating = 10
		}
	}
	files, err := tagcache.Encode(db, tagcache.EncodeOptions{ByteOrder: db.ByteOrder})
	if err != nil {
		log.Fatal(err)
	}
	if err := tagcache.WriteDir(dir, files, tagcache.WriteOptions{}); err != nil {
		log.Fatal(err)
	}

	again, _ := tagcache.ReadDir(dir)
	for _, e := range again.Live() {
		if e.Rating > 0 {
			fmt.Println(e.Title, e.Rating)
		}
	}
	// Output:
	// Lonely 10
}

func ExampleMangle() {
	fmt.Println(tagcache.Mangle("/Music/Émoji 🎃.opus"))
	// Output:
	// /Music/Émoji ??.opus
}
