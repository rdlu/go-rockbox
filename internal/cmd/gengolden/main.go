// Command gengolden builds the golden databases in testdata/golden with the
// real Rockbox database tool (tools/database in the Rockbox source tree).
//
//	go run ./internal/cmd/gengolden -tool upstream=/path/to/database.hibyr1 \
//	    -tool firsttrack=/path/to/patched/database.hibyr1
//
// It needs ffmpeg (with libopus and libmp3lame) to create the fixture audio
// described in testdata/fixture.json. The tests themselves only read the
// committed golden files.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type fixture struct {
	MTime  int64 `json:"mtime"`
	Tracks []struct {
		Path string            `json:"path"`
		Tags map[string]string `json:"tags"`
	} `json:"tracks"`
}

type tools map[string]string

func (t tools) String() string { return fmt.Sprint(map[string]string(t)) }
func (t tools) Set(v string) error {
	name, path, ok := strings.Cut(v, "=")
	if !ok {
		return fmt.Errorf("want variant=path, got %q", v)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	t[name] = abs
	return nil
}

// mp3 (ID3v2) names for the Vorbis comment keys used in the fixture.
var id3Keys = map[string]string{
	"TITLE": "title", "ARTIST": "artist", "ALBUM": "album", "ALBUMARTIST": "album_artist",
	"GENRE": "genre", "DATE": "date", "TRACKNUMBER": "track", "DISCNUMBER": "disc",
	"COMPOSER": "composer", "COMMENT": "comment", "GROUPING": "grouping",
}

func main() {
	ts := tools{}
	flag.Var(ts, "tool", "variant=path to a Rockbox database tool binary (repeatable)")
	manifest := flag.String("fixture", "testdata/fixture.json", "fixture manifest")
	out := flag.String("out", "testdata/golden", "output directory")
	keep := flag.String("tree", "testdata/tree", "where to keep the rendered audio (for scan tests); empty to discard")
	flag.Parse()
	if len(ts) == 0 {
		log.Fatal("at least one -tool variant=path is required")
	}
	raw, err := os.ReadFile(*manifest)
	if err != nil {
		log.Fatal(err)
	}
	var fx fixture
	if err := json.Unmarshal(raw, &fx); err != nil {
		log.Fatal(err)
	}

	work, err := os.MkdirTemp("", "gengolden-*")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(work)
	tree := filepath.Join(work, "tree")
	mtime := time.Unix(fx.MTime, 0)
	for i, tr := range fx.Tracks {
		p := filepath.Join(tree, filepath.FromSlash(tr.Path))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			log.Fatal(err)
		}
		args := []string{"-nostdin", "-loglevel", "error", "-y", "-f", "lavfi",
			"-i", fmt.Sprintf("sine=frequency=%d:duration=%d", 220+40*i, 1+i%3), "-map_metadata", "-1"}
		ext := filepath.Ext(p)
		switch ext {
		case ".opus":
			args = append(args, "-c:a", "libopus", "-b:a", "24k")
		case ".mp3":
			args = append(args, "-c:a", "libmp3lame", "-b:a", "64k", "-id3v2_version", "3")
		case ".flac":
			args = append(args, "-c:a", "flac")
		}
		keys := make([]string, 0, len(tr.Tags))
		for k := range tr.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			name := k
			if ext == ".mp3" {
				name = id3Keys[k]
			}
			args = append(args, "-metadata", name+"="+tr.Tags[k])
		}
		args = append(args, p)
		if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
			log.Fatalf("ffmpeg %s: %v\n%s", tr.Path, err, out)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			log.Fatal(err)
		}
	}

	if *keep != "" {
		os.RemoveAll(*keep)
		if out, err := exec.Command("cp", "-a", tree, *keep).CombinedOutput(); err != nil {
			log.Fatalf("keep tree: %v\n%s", err, out)
		}
	}

	names := make([]string, 0, len(ts))
	for n := range ts {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, variant := range names {
		rb := filepath.Join(tree, ".rockbox")
		os.RemoveAll(rb)
		if err := os.MkdirAll(rb, 0o755); err != nil {
			log.Fatal(err)
		}
		cmd := exec.Command(ts[variant])
		cmd.Dir = tree
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Fatalf("%s: %v\n%s", variant, err, out)
		}
		dst := filepath.Join(*out, variant)
		os.RemoveAll(dst)
		if err := os.MkdirAll(dst, 0o755); err != nil {
			log.Fatal(err)
		}
		files, _ := filepath.Glob(filepath.Join(rb, "database_*.tcd"))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				log.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, filepath.Base(f)), b, 0o644); err != nil {
				log.Fatal(err)
			}
		}
		fmt.Printf("%s: %d files → %s\n", variant, len(files), dst)
	}
}
