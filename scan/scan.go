// Package scan builds a Rockbox database from the files on a player, the way
// the player's own "Update Now" / "Initialize Now" does, but on a computer.
//
// [Build] walks the player's storage with the player's folder rules (hidden
// folders, __MACOSX and root trash folders are skipped; database.ignore and
// database.unignore are honoured), reads each new or changed file with the
// metadata package, and returns a [tagcache.Database]. Nothing is written:
// pass the result to [tagcache.Encode] and [tagcache.WriteDir].
//
// Runtime statistics (play counts, ratings, resume positions) only exist in
// the database, so Build carries them over from [Options.Previous], also to
// files that were renamed (see [Options.Rename] and [Options.MatchRenames]).
//
// [Compare] diffs a built database with the one the player made, which is the
// way to check that this package agrees with a given player.
package scan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/rdlu/go-rockbox/metadata"
	"github.com/rdlu/go-rockbox/tagcache"
)

// Entry converts metadata to a database entry, as tagcache.c add_tagcache.
// filename is the path as the player sees it ("/Music/...").
func Entry(m *metadata.Metadata, filename string, mtime uint32) tagcache.Entry {
	e := tagcache.Entry{
		Filename:    filename,
		Title:       m.Title,
		Artist:      m.Artist,
		Album:       m.Album,
		Genre:       m.Genre,
		Composer:    m.Composer,
		Comment:     m.Comment,
		AlbumArtist: m.AlbumArtist,
		Year:        int32(m.Year),
		DiscNumber:  int32(m.DiscNumber),
		TrackNumber: int32(m.TrackNumber),
		Length:      int32(m.Length),
		Bitrate:     int32(m.Bitrate),
		MTime:       mtime,
	}
	if e.TrackNumber < 0 {
		e.TrackNumber = -1
	}
	if m.Artist != "" {
		e.CanonicalArtist = m.Artist
	} else {
		e.CanonicalArtist = m.AlbumArtist
	}
	if m.Grouping != "" {
		e.Grouping = m.Grouping
	} else {
		e.Grouping = m.Title
	}
	for _, t := range tagcache.StringTags {
		v := e.String(t)
		if len(v) > tagcache.MaxTagLen {
			v = v[:tagcache.MaxTagLen]
		}
		if v == "" && t != tagcache.TagFilename {
			v = tagcache.Untagged
		}
		e.SetString(t, v)
	}
	return e
}

// Options control Build.
type Options struct {
	// Roots are the folders to index, as player paths ("/" or "/Music").
	// Default: "/" (Rockbox's default scan path).
	Roots []string
	// Previous is the existing database. Entries of unchanged files
	// (same path and mtime) are reused without reading the file, and
	// runtime statistics are carried over.
	Previous *tagcache.Database
	// Reread parses every file even when its mtime is unchanged.
	Reread bool
	// Workers reading files in parallel; default NumCPU.
	Workers int
	// Rename maps old player paths to new ones, so statistics follow
	// files that were moved (e.g. by a new naming scheme).
	Rename map[string]string
	// MatchRenames carries statistics from a vanished file to a new file
	// with the same title, artist, album and length (to the millisecond):
	// the same audio under a new name.
	MatchRenames bool
	// Mangle stores file names the way players whose file system cannot
	// represent characters outside the Basic Multilingual Plane see them
	// (each such character becomes "??"; the HiBy R1 does this). See
	// tagcache.Mangle.
	Mangle bool
	// Progress is called after each file.
	Progress func(done, total int, file string)
	// FS is the player's storage, rooted at the folder that holds .rockbox.
	// Default: os.DirFS(root). Set it to index a player that isn't mounted
	// as a local folder; folders are listed and files stat'ed through it.
	FS fs.FS
	// Local returns the local file to parse for a player path ("/Music/..."),
	// which may be an identical copy (e.g. in the library the player was
	// synced from) when reading through FS would be slow. Default: the path
	// under root.
	Local func(name string) (string, error)
}

// Problem is a file that could not be indexed.
type Problem struct {
	File string `json:"file"`
	Err  string `json:"error"`
}

// Report describes a build.
type Report struct {
	Files     int       `json:"files"`
	Read      int       `json:"read"`       // parsed this time
	Reused    int       `json:"reused"`     // unchanged since Previous
	Added     int       `json:"added"`      // not in Previous
	Removed   int       `json:"removed"`    // in Previous, gone now
	StatsKept int       `json:"stats_kept"` // entries that carried statistics over
	Problems  []Problem `json:"problems,omitempty"`
}

type file struct {
	path  string // player path as found, before Mangle
	name  string // player path as stored
	mtime uint32
}

// Build indexes the audio files under root (the player's mount point).
func Build(ctx context.Context, root string, o Options) (*tagcache.Database, *Report, error) {
	if len(o.Roots) == 0 {
		o.Roots = []string{"/"}
	}
	fsys := o.FS
	if fsys == nil {
		fsys = os.DirFS(root)
	}
	local := o.Local
	if local == nil {
		local = func(name string) (string, error) {
			return filepath.Join(root, filepath.FromSlash(name)), nil
		}
	}
	files, err := walk(fsys, o.Roots)
	if err != nil {
		return nil, nil, err
	}
	if o.Mangle {
		for i := range files {
			files[i].name = tagcache.Mangle(files[i].name)
		}
	}
	rep := &Report{Files: len(files)}

	prev := map[string]*tagcache.Entry{}
	db := &tagcache.Database{}
	if o.Previous != nil {
		db.Header.Serial = o.Previous.Header.Serial
		db.Header.CommitID = o.Previous.Header.CommitID
		for i := range o.Previous.Entries {
			e := &o.Previous.Entries[i]
			if !e.Deleted() {
				prev[e.Filename] = e
			}
		}
	}

	entries := make([]tagcache.Entry, len(files))
	ok := make([]bool, len(files))
	errs := make([]error, len(files))
	var todo []int
	for i, f := range files {
		if p := prev[f.name]; p != nil && !o.Reread && p.MTime == f.mtime {
			entries[i], ok[i] = *p, true
			rep.Reused++
			continue
		}
		todo = append(todo, i)
	}

	workers := o.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				f := files[i]
				var m *metadata.Metadata
				p, err := local(f.path)
				if err == nil {
					m, err = metadata.Read(p)
				}
				if err != nil {
					errs[i] = err
				} else {
					entries[i], ok[i] = Entry(m, f.name, f.mtime), true
				}
				if o.Progress != nil {
					mu.Lock()
					done++
					o.Progress(done, len(todo), f.name)
					mu.Unlock()
				}
			}
		}()
	}
	for _, i := range todo {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	rep.Read = len(todo)

	// Statistics follow the file, including through renames.
	oldName := map[string]string{}
	for from, to := range o.Rename {
		oldName[to] = from
	}
	type key struct {
		title, artist, album string
		length               int32
	}
	keyOf := func(e *tagcache.Entry) key {
		return key{strings.ToLower(e.Title), strings.ToLower(e.Artist), strings.ToLower(e.Album), e.Length}
	}
	byKey := map[key][]*tagcache.Entry{}
	if o.MatchRenames {
		present := map[string]bool{}
		for _, f := range files {
			present[f.name] = true
		}
		for _, e := range prev {
			if !present[e.Filename] {
				k := keyOf(e)
				byKey[k] = append(byKey[k], e)
			}
		}
	}
	seen := map[string]bool{}
	for i, f := range files {
		if !ok[i] {
			if errs[i] == nil || errors.Is(errs[i], metadata.ErrNotAudio) {
				continue
			}
			msg := errs[i].Error()
			// Keep what the player had rather than dropping the track.
			if p := prev[f.name]; p != nil {
				entries[i], ok[i] = *p, true
				msg += " (kept the previous entry)"
			}
			rep.Problems = append(rep.Problems, Problem{f.name, msg})
			if !ok[i] {
				continue
			}
		}
		e := &entries[i]
		src := prev[f.name]
		if src == nil && oldName[f.name] != "" {
			src = prev[oldName[f.name]]
		}
		if src == nil && o.MatchRenames {
			// Only an unambiguous match counts.
			if c := byKey[keyOf(e)]; len(c) == 1 && !seen[c[0].Filename] {
				src = c[0]
			}
		}
		if src != nil {
			seen[src.Filename] = true
			if copyStats(e, src) {
				rep.StatsKept++
			}
		} else {
			rep.Added++
		}
		db.Entries = append(db.Entries, *e)
	}
	for name := range prev {
		if !seen[name] {
			rep.Removed++
		}
	}
	return db, rep, nil
}

func copyStats(dst, src *tagcache.Entry) bool {
	dst.PlayCount, dst.Rating, dst.PlayTime = src.PlayCount, src.Rating, src.PlayTime
	dst.LastPlayed, dst.CommitID = src.LastPlayed, src.CommitID
	dst.LastElapsed, dst.LastOffset = src.LastElapsed, src.LastOffset
	return src.PlayCount|src.Rating|src.PlayTime|src.LastPlayed|src.LastElapsed|src.LastOffset != 0
}

// walk lists audio files like tagcache.c check_dir: hidden entries and
// __MACOSX are skipped everywhere, Recycled and $RECYCLE.BIN at the root, and
// database.ignore / database.unignore files switch indexing off and on for a
// folder and its children.
func walk(fsys fs.FS, roots []string) ([]file, error) {
	var out []file
	seen := map[string]bool{}
	var visit func(name string, add bool) error
	visit = func(name string, add bool) error {
		ents, err := fs.ReadDir(fsys, fsName(name))
		if err != nil {
			return nil // unreadable folders are skipped, as on the player
		}
		has := func(n string) bool { _, err := fs.Stat(fsys, fsName(path.Join(name, n))); return err == nil }
		ign, unign := has("database.ignore"), has("database.unignore")
		if ign != unign {
			add = unign
		}
		for _, d := range ents {
			n := d.Name()
			if strings.HasPrefix(n, ".") || n == "__MACOSX" ||
				(name == "/" && (n == "Recycled" || n == "$RECYCLE.BIN")) {
				continue
			}
			cn := path.Join(name, n)
			info, err := fs.Stat(fsys, fsName(cn)) // follows links like the player
			if err != nil {
				continue
			}
			if info.IsDir() {
				if err := visit(cn, add); err != nil {
					return err
				}
				continue
			}
			if add && metadata.Recognised(n) && !seen[cn] {
				seen[cn] = true
				out = append(out, file{cn, cn, uint32(info.ModTime().Unix())})
			}
		}
		return nil
	}
	for _, r := range roots {
		r = path.Clean("/" + r)
		if st, err := fs.Stat(fsys, fsName(r)); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("scan root %s: not a folder", r)
		}
		if err := visit(r, true); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// fsName turns a player path ("/Music/a") into an fs.FS name ("Music/a").
func fsName(p string) string {
	if p == "/" {
		return "."
	}
	return strings.TrimPrefix(p, "/")
}

// DetectMangle reports whether the player that built prev stores names with
// characters outside the Basic Multilingual Plane as "??" (see Options.Mangle).
func DetectMangle(root string, prev *tagcache.Database) bool {
	return DetectMangleFS(os.DirFS(root), prev)
}

// DetectMangleFS is [DetectMangle] for a player reached through fsys.
func DetectMangleFS(fsys fs.FS, prev *tagcache.Database) bool {
	if prev == nil {
		return false
	}
	r, err := tagcache.CheckFS(fsys, prev)
	return err == nil && len(r.Mangled) > 0
}
