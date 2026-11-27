package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/rdlu/go-rockbox/tagcache"
)

func TestMangle(t *testing.T) {
	if got := mangle("/Music/a – b 🎃.opus"); got != "/Music/a – b ??.opus" {
		t.Errorf("mangle = %q", got)
	}
}

func TestCheck(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"Music/A/ok.opus", "Music/A/new.opus", "Music/A/fun 🎃.opus", "Music/A/cover.jpg", ".rockbox/x.opus"} {
		os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(root, p), nil, 0o644)
	}
	db := &tagcache.Database{Entries: []tagcache.Entry{
		{Filename: "/Music/A/ok.opus"}, {Filename: "/Music/A/fun ??.opus"}, {Filename: "/Music/A/gone.opus"},
		{Filename: "/Music/A/new.opus", Flags: tagcache.FlagDeleted},
	}}
	r, err := check(root, db)
	if err != nil {
		t.Fatal(err)
	}
	want := &Report{
		Indexed:    1,
		NotIndexed: []string{"/Music/A/new.opus"},
		Missing:    []string{"/Music/A/gone.opus"},
		Mangled:    []string{"/Music/A/fun 🎃.opus"},
	}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("got %+v\nwant %+v", r, want)
	}
}
