# go-rockbox

[![Go Reference](https://pkg.go.dev/badge/github.com/rdlu/go-rockbox.svg)](https://pkg.go.dev/github.com/rdlu/go-rockbox)

Go packages and a command-line tool for the music database of
[Rockbox](https://www.rockbox.org) players.

Rockbox keeps its library database (the *tagcache*) in `.rockbox/database_*.tcd`
on the player's storage. go-rockbox reads and writes those files from a
computer. You can use it to:

- **inspect a library:** list tracks, see play counts and ratings, find files
  the database doesn't know about;
- **back up or edit statistics:** play counts, ratings and resume positions
  live only in the database;
- **rebuild the database on a computer:** a player re-reads every changed
  file when it runs *Database → Update Now*, which takes minutes on a small
  CPU. `scan.Build` does the same work on a computer in seconds and writes
  files the player accepts, with play statistics carried over.

The output matches Rockbox's own. The tests run Rockbox's database tool and
require byte-identical files.

## Contents

- [Install](#install)
- [Packages](#packages)
- [Quick start](#quick-start)
- [rbdb, the command-line tool](#rbdb-the-command-line-tool)
- [Compatibility](#compatibility)
- [Safety](#safety)
- [Further reading](#further-reading)
- [License](#license)

## Install

Requires Go 1.27.4 or newer (or run `mise install` in a clone; see
[CONTRIBUTING.md](CONTRIBUTING.md)).

```sh
go get github.com/rdlu/go-rockbox@latest                 # the library
go install github.com/rdlu/go-rockbox/cmd/rbdb@latest    # the CLI
```

The only dependency is `golang.org/x/text` (Unicode normalisation). There is
no cgo.

## Packages

| Package | What it does |
|---|---|
| [`tagcache`](https://pkg.go.dev/github.com/rdlu/go-rockbox/tagcache) | Reads, encodes and safely writes the database files. Has no knowledge of audio. |
| [`metadata`](https://pkg.go.dev/github.com/rdlu/go-rockbox/metadata) | Reads tags, length and bitrate from audio files with the same rules as Rockbox's own parsers. |
| [`scan`](https://pkg.go.dev/github.com/rdlu/go-rockbox/scan) | Walks a player's storage like *Update Now* does and turns `metadata` into `tagcache` entries. |
| [`cmd/rbdb`](cmd/rbdb) | A command-line front end for all three. |

If you only want to read or edit an existing database, `tagcache` alone is
enough.

## Quick start

All paths below are on a computer with the player's storage mounted. The
*player root* is the folder that contains `.rockbox`.

### Read the database

```go
dir := "/run/media/me/PLAYER/.rockbox"
db, err := tagcache.ReadDir(dir)
if err != nil {
    log.Fatal(err)
}
for _, e := range db.Live() { // Live skips deleted entries
    fmt.Println(e.Artist, "-", e.Title, e.PlayCount)
}
```

`Entry.Filename` is the path as the player sees it (`/Music/…`), not a path on
your computer.

### Change something and write it back

```go
for i := range db.Entries {
    if db.Entries[i].Title == "Lonely" {
        db.Entries[i].Rating = 10
    }
}
files, err := tagcache.Encode(db, tagcache.EncodeOptions{ByteOrder: db.ByteOrder})
if err != nil {
    log.Fatal(err)
}
err = tagcache.WriteDir(dir, files, tagcache.WriteOptions{
    BackupDir:   filepath.Join(dir, "database-backups"),
    KeepBackups: 10,
})
```

### Rebuild the database from the files on the player

```go
root := "/run/media/me/PLAYER"
prev, err := tagcache.ReadDir(root + "/.rockbox")
if err != nil {
    log.Fatal(err) // on a fresh card, pass Previous: nil instead
}
db, report, err := scan.Build(ctx, root, scan.Options{
    Previous:     prev,                          // reuse unchanged entries, keep statistics
    MatchRenames: true,                          // statistics follow renamed files
    Mangle:       scan.DetectMangle(root, prev), // see "Odd file names" in the guide
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(report.Added, "added,", report.Removed, "removed,", len(report.Problems), "problems")
files, err := tagcache.Encode(db, tagcache.EncodeOptions{ByteOrder: prev.ByteOrder})
// …then tagcache.WriteDir as above
```

[`scan.Example`](scan/example_test.go) is the full version with error
handling and fork detection. Every package has runnable examples, which
pkg.go.dev shows under each function.

## rbdb, the command-line tool

```
rbdb stats  <player>                 counts, play time, most played tracks
rbdb dump   [--json] <player>        every entry
rbdb tags   [--json] <player> <tag>  the raw entries of one tag file (artist, album, …)
rbdb verify [--json] <player>        compare the database with the files on the card
rbdb build  [--write] [--compare] [--json] <player>
```

`<player>` is the player root or its `.rockbox` folder. Flags go before the
path.

- **`verify`** lists three kinds of problem:
  - **not indexed:** audio files the database doesn't know about. Run
    *Database → Update Now* on the player, or `rbdb build`.
  - **missing:** entries whose file is gone from the card.
  - **mangled:** files whose names contain characters outside the Basic
    Multilingual Plane, such as emoji. Some players' file system layer reports
    them as `?`, so the database stores a name that doesn't exist on the card.
- **`build`** rebuilds the database on the computer. Without `--write` it is a
  dry run that only prints what would change. With `--write` it backs up the
  old database to `.rockbox/database-backups` (keeping the last 10) and
  installs the new one. It keeps the existing byte order and unique-tag
  convention.
- **`build --compare`** re-reads every file and diffs the result with the
  database the player built. Use it to check that go-rockbox agrees with your
  player before you trust `--write`.

## Compatibility

- **Database format:** the current tagcache format (magic `0x54434810`), in
  either byte order. Older format versions fail with `tagcache.ErrBadMagic`.
- **Rockbox forks:** upstream Rockbox writes `-1` as the back-reference of
  unique tag entries; some builds store the first track instead.
  `tagcache.DetectUniqueRef` tells them apart and `EncodeOptions.UniqueRef`
  writes either.
- **Audio formats parsed:** Ogg Vorbis and Opus (`.ogg .oga .opus`), FLAC,
  MP4/AAC/ALAC (`.m4a .m4b .mp4`) and MP3. Rockbox indexes more formats (WAV,
  WavPack, APE, WMA, …). `metadata.Read` returns `ErrUnsupported` for those,
  and `scan.Build` lists them in `Report.Problems` and keeps the player's
  previous entry for them, if there is one. On a fresh card they are left out.
- **Verified against:**
  - Rockbox's own `tools/database`: the fixture library builds byte for byte
    in both the upstream and first-track variants;
  - a 2,973-track HiBy R1 card: every field of every opus, m4a and flac entry
    matches the database the player built.

  Other players should work, because the format and parsers are the same
  across targets. Run `rbdb build --compare` on yours to check. Reports of
  differences are welcome.

## Safety

- **Write only while the storage is mounted on a computer.** Rockbox keeps
  the database open, and sometimes in RAM, while it runs. A database written
  underneath a running player will be overwritten or corrupted.
- **Keep backups.** `WriteOptions.BackupDir` copies the old files before
  anything is replaced. Restoring is just copying them back into `.rockbox`.
- **Writes are crash-safe.** `WriteDir` writes each file to a temporary name,
  syncs it and renames it into place, and replaces the master index last. An
  interrupted write leaves either the old database or a complete new one.
- **Statistics need *Gather Runtime Data*.** Rockbox only records play counts,
  ratings and play time when *Settings → General Settings → Database → Gather
  Runtime Data* is on.

## Further reading

- [docs/guide.md](docs/guide.md): concepts (player paths, statistics, unique
  tags, mangled names), common tasks and troubleshooting.
- The [`tagcache` package documentation](tagcache/doc.go) describes the
  on-disk format.
- [CONTRIBUTING.md](CONTRIBUTING.md): setting up with mise, running the tests
  against a real player, and regenerating the golden files.

## License

GPL-2.0-or-later, the same as Rockbox. The format was implemented by reading
Rockbox's `apps/tagcache.c` and the parsers in `lib/rbcodec/metadata`, and the
tests run Rockbox's own tool.
