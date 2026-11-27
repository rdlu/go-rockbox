// Command rbdb inspects a Rockbox database (.rockbox/database_*.tcd) and can
// rebuild it on a computer.
//
//	rbdb stats  <player>                 header, counts, most played tracks
//	rbdb dump   [--json] <player>        every entry
//	rbdb tags   [--json] <player> <tag>  the raw entries of one tag file
//	rbdb verify [--json] <player>        database vs. audio files on the player
//	rbdb build  [--write] [--compare] [--json] <player>
//
// <player> is the player's root (the folder holding .rockbox) or the
// .rockbox folder itself. Flags go before it.
//
// build is a dry run unless --write is given. With --write it backs up the
// existing database to .rockbox/database-backups (keeping the last 10) and
// installs the new one, keeping play statistics, the byte order and the
// unique-tag convention of the old one. --compare re-reads every file and
// lists how the result differs from the player's own database.
//
// Write only while the player's storage is mounted on a computer, never while
// Rockbox is running from it.
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/rdlu/go-rockbox/scan"
	"github.com/rdlu/go-rockbox/tagcache"
)

const usage = `rbdb — inspect a Rockbox database

Usage:
  rbdb stats  <player>              header, counts and most played tracks
  rbdb dump   [--json] <player>     every entry
  rbdb tags   [--json] <player> <tag>  raw entries of one tag file (artist, album, …)
  rbdb verify [--json] <player>     compare the database with the audio files
  rbdb build  [--write] [--compare] [--json] <player>
                                    build the database on this computer from the
                                    player's files (keeps play statistics);
                                    --compare re-reads every file and diffs the
                                    result with the player's own database

<player> is the player's root (holding .rockbox) or the .rockbox folder.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	fl := flag.NewFlagSet(cmd, flag.ExitOnError)
	asJSON := fl.Bool("json", false, "JSON output")
	write := fl.Bool("write", false, "build: write the new database (backing up the old one)")
	compare := fl.Bool("compare", false, "build: re-read all files and compare with the existing database")
	fl.Parse(args)
	args = fl.Args()

	var err error
	switch cmd {
	case "stats":
		err = withDB(args, 1, func(root, dir string, db *tagcache.Database) error { return stats(db) })
	case "dump":
		err = withDB(args, 1, func(root, dir string, db *tagcache.Database) error { return dump(db, *asJSON) })
	case "tags":
		err = withDB(args, 2, func(root, dir string, db *tagcache.Database) error { return tags(dir, args[1], *asJSON) })
	case "verify":
		err = withDB(args, 1, func(root, dir string, db *tagcache.Database) error { return verify(root, db, *asJSON) })
	case "build":
		err = build(args, *write, *compare, *asJSON)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", cmd, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "rbdb:", err)
		os.Exit(1)
	}
}

// locate returns the player root and its .rockbox directory.
func locate(p string) (root, dir string) {
	if filepath.Base(filepath.Clean(p)) == ".rockbox" {
		return filepath.Dir(filepath.Clean(p)), p
	}
	return p, filepath.Join(p, ".rockbox")
}

func withDB(args []string, n int, f func(root, dir string, db *tagcache.Database) error) error {
	if len(args) != n {
		return errors.New("wrong number of arguments (see rbdb help)")
	}
	root, dir := locate(args[0])
	db, err := tagcache.ReadDir(dir)
	if err != nil {
		return err
	}
	return f(root, dir, db)
}

func stats(db *tagcache.Database) error {
	live := db.Live()
	var played int
	var playTime int64
	for _, e := range live {
		if e.PlayCount > 0 {
			played++
		}
		playTime += int64(e.PlayTime)
	}
	fmt.Printf("entries     %d (%d deleted)\n", len(live), len(db.Entries)-len(live))
	fmt.Printf("commits     %d, serial %d, dirty %v, byte order %v\n", db.Header.CommitID, db.Header.Serial, db.Header.Dirty, db.ByteOrder)
	fmt.Printf("artists     %d\nalbums      %d\n", distinct(live, tagcache.TagCanonicalArtist), distinct(live, tagcache.TagAlbum))
	fmt.Printf("played      %d tracks, %s total\n", played, time.Duration(playTime)*time.Millisecond)
	if played == 0 {
		fmt.Println("\nNo play statistics. Enable Settings → General Settings → Database → Gather Runtime Data.")
		return nil
	}
	sort.SliceStable(live, func(i, j int) bool { return live[i].PlayCount > live[j].PlayCount })
	fmt.Println("\nmost played:")
	for i := 0; i < len(live) && i < 20 && live[i].PlayCount > 0; i++ {
		e := live[i]
		fmt.Printf("  %4d×  %s - %s\n", e.PlayCount, e.Artist, e.Title)
	}
	return nil
}

func distinct(es []tagcache.Entry, t tagcache.Tag) int {
	m := map[string]bool{}
	for _, e := range es {
		m[strings.ToLower(e.String(t))] = true
	}
	return len(m)
}

func dump(db *tagcache.Database, asJSON bool) error {
	if asJSON {
		return writeJSON(db)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "#\tARTIST\tALBUM\tYEAR\tTRK\tTITLE\tPLAYS\tFILE")
	for i, e := range db.Entries {
		mark := ""
		if e.Deleted() {
			mark = " (deleted)"
		}
		fmt.Fprintf(w, "%d\t%s\t%s\t%d\t%d\t%s\t%d\t%s%s\n", i, e.Artist, e.Album, e.Year, e.TrackNumber, e.Title, e.PlayCount, e.Filename, mark)
	}
	return w.Flush()
}

func tags(dir, name string, asJSON bool) error {
	t, err := tagcache.ParseTag(name)
	if err != nil {
		return err
	}
	tf, err := tagcache.ReadTagFile(os.DirFS(dir), t)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(tf)
	}
	for _, e := range tf.Entries {
		fmt.Printf("%6d  %4d  %s\n", e.Offset, e.IdxID, e.Value)
	}
	return nil
}

func verify(root string, db *tagcache.Database, asJSON bool) error {
	r, err := tagcache.Check(root, db)
	if err != nil {
		return err
	}
	if asJSON {
		return writeJSON(r)
	}
	fmt.Printf("%d audio files indexed correctly\n", r.Indexed)
	section := func(title, hint string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Printf("\n%s (%d) — %s\n", title, len(items), hint)
		for _, p := range items {
			fmt.Println("  " + p)
		}
	}
	section("not indexed", "run Database → Update Now on the player", r.NotIndexed)
	section("missing", "indexed but deleted from the player; Update Now removes them", r.Missing)
	section("mangled names", "the player stored characters outside the Basic Multilingual Plane (emoji) as '?'; playing them from the database may fail, renaming avoids it", r.Mangled)
	return nil
}

func build(args []string, write, compare, asJSON bool) error {
	if len(args) != 1 {
		return errors.New("usage: rbdb build [--write] [--compare] <player>")
	}
	root, dir := locate(args[0])
	prev, err := tagcache.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	start := time.Now()
	db, rep, err := scan.Build(context.Background(), root, scan.Options{
		Previous: prev, Reread: compare, MatchRenames: true, Mangle: scan.DetectMangle(root, prev),
	})
	if err != nil {
		return err
	}
	took := time.Since(start).Round(time.Millisecond)
	if compare && prev != nil {
		c := scan.Compare(prev, db)
		if asJSON {
			return writeJSON(c)
		}
		fmt.Printf("built %d entries from %d files in %s\n", len(db.Entries), rep.Files, took)
		fmt.Println(c)
		fields := make([]string, 0, len(c.ByField))
		for f := range c.ByField {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		for _, f := range fields {
			fmt.Printf("  %-16s %d\n", f, c.ByField[f])
		}
		shown := map[string]int{}
		for _, d := range c.Differences {
			if shown[d.Field]++; shown[d.Field] <= 5 {
				fmt.Printf("  %s %s\n      player: %q\n      built:  %q\n", d.Field, d.File, d.Want, d.Got)
			}
		}
		for i, f := range c.OnlyRef {
			if i < 10 {
				fmt.Println("  only in player db:", f)
			}
		}
		for i, f := range c.OnlyBuilt {
			if i < 10 {
				fmt.Println("  only built:", f)
			}
		}
		for _, p := range rep.Problems {
			fmt.Println("  problem:", p.File, p.Err)
		}
		return nil
	}
	if asJSON && !write {
		return writeJSON(rep)
	}
	fmt.Printf("%d entries: %d read, %d unchanged, %d added, %d removed, statistics kept for %d (%s)\n",
		len(db.Entries), rep.Read, rep.Reused, rep.Added, rep.Removed, rep.StatsKept, took)
	for _, p := range rep.Problems {
		fmt.Println("  not indexed:", p.File, "-", p.Err)
	}
	if !write {
		fmt.Println("dry run; pass --write to replace the player's database")
		return nil
	}
	ref := tagcache.RefNone
	if prev != nil {
		if tf, err := tagcache.ReadTagFile(os.DirFS(dir), tagcache.TagArtist); err == nil {
			ref = tagcache.DetectUniqueRef(tf)
		}
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if prev != nil {
		order = prev.ByteOrder
	}
	files, err := tagcache.Encode(db, tagcache.EncodeOptions{ByteOrder: order, UniqueRef: ref})
	if err != nil {
		return err
	}
	backups := filepath.Join(dir, "database-backups")
	if err := tagcache.WriteDir(dir, files, tagcache.WriteOptions{BackupDir: backups, KeepBackups: 10}); err != nil {
		return err
	}
	fmt.Printf("written to %s (previous database backed up in %s)\n", dir, backups)
	return nil
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
