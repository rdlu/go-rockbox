// Command rbdb inspects a Rockbox database (.rockbox/database_*.tcd).
//
//	rbdb stats  <player>           header, counts, most played tracks
//	rbdb dump   [--json] <player>  every entry
//	rbdb tags   <player> <tag>     the raw entries of one tag file
//	rbdb verify [--json] <player>  database vs. audio files on the player
//
// <player> is the player's root (the folder holding .rockbox) or the
// .rockbox folder itself.
package main

import (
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

	"github.com/rdlu/go-rockbox/tagcache"
)

const usage = `rbdb — inspect a Rockbox database

Usage:
  rbdb stats  <player>              header, counts and most played tracks
  rbdb dump   [--json] <player>     every entry
  rbdb tags   [--json] <player> <tag>  raw entries of one tag file (artist, album, …)
  rbdb verify [--json] <player>     compare the database with the audio files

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

// Extensions of audio formats Rockbox indexes.
var audioExt = map[string]bool{
	".mp3": true, ".mp2": true, ".mpa": true, ".ogg": true, ".oga": true, ".opus": true,
	".flac": true, ".m4a": true, ".m4b": true, ".mp4": true, ".aac": true, ".wav": true,
	".wv": true, ".ape": true, ".mpc": true, ".wma": true, ".aiff": true, ".aif": true,
	".tta": true, ".spx": true, ".alac": true,
}

// Report is the result of verify.
type Report struct {
	Indexed    int      `json:"indexed"`
	NotIndexed []string `json:"not_indexed"` // audio files the database does not know
	Missing    []string `json:"missing"`     // database entries whose file is gone
	Mangled    []string `json:"mangled"`     // indexed under a name with characters replaced by '?'
}

// check classifies the audio files under root against the database.
func check(root string, db *tagcache.Database) (*Report, error) {
	disk := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && strings.HasPrefix(d.Name(), ".") && p != root {
			return filepath.SkipDir
		}
		if !d.IsDir() && audioExt[strings.ToLower(filepath.Ext(p))] {
			rel, _ := filepath.Rel(root, p)
			disk["/"+filepath.ToSlash(rel)] = true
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
		case indexed[mangle(p)]:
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

func verify(root string, db *tagcache.Database, asJSON bool) error {
	r, err := check(root, db)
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

// mangle reproduces how the player's filesystem layer reports names with
// characters outside the BMP (emoji): each UTF-16 surrogate becomes '?'.
func mangle(p string) string {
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

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
