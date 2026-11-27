package scan_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/rdlu/go-rockbox/scan"
	"github.com/rdlu/go-rockbox/tagcache"
)

// The full round trip: read the player's database, rebuild it from the files
// on the card (keeping play statistics), and install it with a backup.
func Example() {
	root := "/run/media/me/PLAYER" // the player's mount point, holding .rockbox
	dir := filepath.Join(root, ".rockbox")
	if _, err := os.Stat(dir); err != nil {
		return // no player mounted
	}

	prev, err := tagcache.ReadDir(dir)
	if err != nil {
		log.Fatal(err)
	}
	db, report, err := scan.Build(context.Background(), root, scan.Options{
		Previous:     prev,
		MatchRenames: true,
		Mangle:       scan.DetectMangle(root, prev),
	})
	if err != nil {
		log.Fatal(err)
	}
	for _, p := range report.Problems {
		log.Println("not indexed:", p.File, p.Err)
	}

	artists, err := tagcache.ReadTagFile(os.DirFS(dir), tagcache.TagArtist)
	if err != nil {
		log.Fatal(err)
	}
	files, err := tagcache.Encode(db, tagcache.EncodeOptions{
		ByteOrder: prev.ByteOrder,
		UniqueRef: tagcache.DetectUniqueRef(artists),
	})
	if err != nil {
		log.Fatal(err)
	}
	err = tagcache.WriteDir(dir, files, tagcache.WriteOptions{
		BackupDir:   filepath.Join(dir, "database-backups"),
		KeepBackups: 10,
	})
	if err != nil {
		log.Fatal(err)
	}
}

// Build a database from a folder of music and check it against the one the
// player built: Compare lists every field that differs.
func ExampleCompare() {
	db, rep, err := scan.Build(context.Background(), "../testdata/tree", scan.Options{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(rep.Files, "files,", len(rep.Problems), "problems")

	player, err := tagcache.ReadFS(os.DirFS("../testdata/golden/upstream"))
	if err != nil {
		log.Fatal(err)
	}
	c := scan.Compare(player, db)
	// A fresh clone has new modification times: git does not keep them.
	delete(c.ByField, "mtime")
	fmt.Println("only on player:", len(c.OnlyRef), "only built:", len(c.OnlyBuilt))
	fmt.Println("fields that differ:", c.ByField)
	// Output:
	// 13 files, 0 problems
	// only on player: 0 only built: 0
	// fields that differ: map[]
}
