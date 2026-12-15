# go-rockbox guide

This guide explains how the Rockbox database works and how go-rockbox handles
it. For a quick introduction, read the [README](../README.md). For the full
API, see [pkg.go.dev](https://pkg.go.dev/github.com/rdlu/go-rockbox).

- [Concepts](#concepts)
  - [Files on the player](#files-on-the-player)
  - [Player paths](#player-paths)
  - [Entries](#entries)
  - [String tags, unique tags and `<Untagged>`](#string-tags-unique-tags-and-untagged)
  - [Runtime statistics](#runtime-statistics)
  - [Byte order](#byte-order)
  - [Upstream and first-track databases](#upstream-and-first-track-databases)
  - [Odd file names](#odd-file-names)
- [How `scan.Build` works](#how-scanbuild-works)
- [Common tasks](#common-tasks)
- [Troubleshooting](#troubleshooting)

## Concepts

### Files on the player

Rockbox keeps the database in the `.rockbox` folder at the root of the
player's storage:

| File | Contents |
|---|---|
| `database_idx.tcd` | The *master index*: a header, then one fixed-size record per track holding every numeric tag and the offsets of its strings. |
| `database_0.tcd` … `database_8.tcd`, `database_12.tcd` | One *tag file* per string tag (artist, album, genre, title, filename, composer, comment, album artist, grouping, canonical artist). The number is the tag's index in Rockbox's `enum tag_type`. |
| `database_changelog.txt` | Written by the player; go-rockbox only backs it up. |

[`tagcache/doc.go`](../tagcache/doc.go) describes the byte layout.

### Player paths

`Entry.Filename` holds the path as the player sees it: it starts at the root
of the player's storage, uses `/`, and does not include the mount point.

```
on the computer:  /run/media/me/PLAYER/Music/Artist/Album/01. Song.flac
in the database:  /Music/Artist/Album/01. Song.flac
```

APIs that touch the file system ask for the *player root*, the folder that
contains `.rockbox`. `scan.Build` and `tagcache.Check` take the root;
`tagcache.ReadDir` and `WriteDir` take the `.rockbox` folder itself.
`scan.Options.Roots` and `scan.Options.Rename` use player paths.

### Entries

`Database.Entries` lists the tracks in master index order. The order is not
sorted and has no meaning of its own.

The list can include **deleted entries**: tracks the player has removed but
not yet compacted away. They have `FlagDeleted` set. Use `Database.Live()` to
skip them. `Encode` always drops them, as a fresh *Initialize Now* would.

Numeric tags are plain `int32` fields:

- `Length` is in milliseconds and `Bitrate` in kbit/s.
- `TrackNumber` is `-1` when the file has none.
- `MTime` is the file's modification time in Unix seconds. `scan.Build` uses
  it to decide whether a file changed.

The generic accessors `Entry.String(tag)`, `Entry.SetString`,
`Entry.Numeric` and `Entry.SetNumeric` work with any `Tag`. `ParseTag` looks
a tag up by the name used in Rockbox's `tagnavi.config` (`artist`,
`albumartist`, `playcount`, …).

### String tags, unique tags and `<Untagged>`

Each string tag has its own tag file:

- **Unique tags** store each value once: artist, album, genre, composer,
  comment, album artist, grouping and canonical artist. Values are merged
  **case-insensitively**, so tracks tagged `Artist A` and `ARTIST A` share one
  entry. After decoding, both tracks report the same spelling: the one that
  sorts first. `Tag.Unique()` tells you which tags behave like this.
- **Title** is sorted but stores one entry per track.
- **Filename** is neither sorted nor merged.

An empty string tag is stored as `<Untagged>` (the `tagcache.Untagged`
constant), which sorts before everything else.

When Rockbox adds a file it also fills in some tags from others.
`Entry.Normalize` applies the same rules. Call it on entries you build
yourself; `scan.Entry` already does.

- An empty grouping takes the title.
- An empty canonical artist takes the artist, or else the album artist.
- A zero or negative track number becomes `-1`.
- Strings are cut to `MaxTagLen` (520) bytes.

### Runtime statistics

Rockbox records these fields only when *Settings → General Settings →
Database → Gather Runtime Data* is on:

| Field | Meaning |
|---|---|
| `PlayCount` | Times played. |
| `Rating` | 0–10. |
| `PlayTime` | Total milliseconds played. |
| `LastPlayed` | Not a time: the value of the header's `Serial` counter when the track was last played. Higher means more recent. |
| `LastElapsed`, `LastOffset` | Resume position. |
| `CommitID` | The database commit that last added or updated the entry. |

The statistics exist only in the database. A fresh *Initialize Now* on the
player loses them. `scan.Build` carries them over from `Options.Previous`, and
`Encode` keeps the header's `Serial` and `CommitID`, so the player's counters
continue where they left off.

### Byte order

Rockbox writes the database in the player's native byte order: little-endian on ARM and
MIPS players, big-endian on ColdFire ones such as the iRiver H100 and H300. Rockbox reads either, and
so does `ReadDir`. `Database.ByteOrder` records which order a database used.
Pass it back as `EncodeOptions.ByteOrder` so the new files match. The default
is little-endian.

### Upstream and first-track databases

Each tag file entry has an `idx_id`. For unique tags, upstream Rockbox writes
`-1`. Some forks write the index of the first track that carries the value
instead, which lets `tagnavi.config` show per-track numbers such as the year at
album or artist level.

`DetectUniqueRef` reads one unique tag file and reports which convention was
used (`RefNone` or `RefFirstTrack`). `EncodeOptions.UniqueRef` writes either
one. When you rewrite an existing database, detect the convention first and
keep it:

```go
tf, err := tagcache.ReadTagFile(os.DirFS(dir), tagcache.TagArtist)
ref := tagcache.DetectUniqueRef(tf)
files, err := tagcache.Encode(db, tagcache.EncodeOptions{ByteOrder: db.ByteOrder, UniqueRef: ref})
```

### Odd file names

Some players' file system layers cannot represent characters outside the Basic
Multilingual Plane, such as most emoji. The player sees each one as two `?`
characters (one per UTF-16 surrogate), and the database stores that name:

```
on the card:      /Music/Émoji 🎃.opus
in the database:  /Music/Émoji ??.opus
```

The HiBy R1 does this. `tagcache.Mangle` performs the same replacement.
`scan.Options.Mangle` applies it to every file name so a database built on a
computer matches what the player expects. `scan.DetectMangle` looks at an
existing database to tell whether your player does this. `tagcache.Check`
(and `rbdb verify`) lists such files under *mangled*. Playing them from the
database may fail on the player, and renaming them avoids the problem.

## How `scan.Build` works

`Build(ctx, root, opts)` does what *Database → Update Now* does on the player:

1. **Walk the folders** in `Options.Roots` (default `/`), following the
   player's rules:
   - hidden entries (names starting with `.`) and `__MACOSX` are skipped
     everywhere, and `Recycled` and `$RECYCLE.BIN` at the root;
   - a `database.ignore` file stops indexing in its folder and below, and a
     `database.unignore` file turns it back on;
   - symbolic links are followed;
   - only extensions Rockbox indexes are considered (`metadata.Recognised`).
2. **Reuse unchanged files.** A file whose player path and `MTime` match an
   entry in `Options.Previous` keeps that entry without being read. Set
   `Options.Reread` to read everything.
3. **Read the rest in parallel** with `metadata.Read`, using
   `Options.Workers` goroutines (default: one per CPU). `Options.Progress`
   is called after each file.
4. **Carry statistics over** to each new entry, from the first of:
   - the previous entry with the same path;
   - the previous entry whose path `Options.Rename` maps to this one
     (`Rename` maps old player paths to new ones);
   - with `Options.MatchRenames`, a vanished file with the same title, artist
     and album (ignoring case) and the same length to the millisecond. Only
     an unambiguous match is used.
5. **Report** the counts in `Report`, and every file that could not be read in
   `Report.Problems`. A file that fails to parse keeps its previous entry, if
   there is one, so a parser gap never loses a track's statistics.

The result is a `*tagcache.Database`. Nothing is written until you call
`tagcache.Encode` and `tagcache.WriteDir`.

`ctx` cancels the walk and the reads. A cancelled build returns `ctx.Err()`
and no database.

## Common tasks

### Export the library or statistics

```sh
rbdb dump --json /run/media/me/PLAYER > library.json
```

The JSON has the header and every entry, deleted ones included. The field
names match the struct tags on `tagcache.Entry`.

### Keep statistics after renaming files

If you reorganise your library on the computer, rebuild with the old database
as `Previous`. Pass `MatchRenames: true` to match files by their tags, or an
explicit map when you know the old and new names:

```go
db, rep, err := scan.Build(ctx, root, scan.Options{
    Previous: prev,
    Rename: map[string]string{
        "/Music/Old Name/01.flac": "/Music/New Name/01. Song.flac",
    },
})
fmt.Println(rep.StatsKept, "entries kept their statistics")
```

`rbdb build` always uses `MatchRenames`.

### Index only part of the card

```go
scan.Build(ctx, root, scan.Options{Roots: []string{"/Music", "/Podcasts"}})
```

Or put a `database.ignore` file in folders the player should skip. The player
honours it too.

### Build entries yourself

You don't have to use `scan`. Any source of metadata works:

```go
e := tagcache.Entry{Filename: "/Music/a.flac", Title: "A", Artist: "B", MTime: uint32(mtime.Unix())}
e.Normalize()
files, err := tagcache.Encode(&tagcache.Database{Entries: entries}, tagcache.EncodeOptions{})
```

`scan.Entry(m, filename, mtime)` converts a `*metadata.Metadata` the same way
the player does.

### Restore a backup

`WriteOptions.BackupDir` creates folders named
`tagcache-YYYYMMDD-HHMMSS` that hold the old `database_*` files (a second
backup in the same second gets `-02`, then `-03`, and so on). To restore,
copy them back into `.rockbox`, replacing what is there. `rbdb build --write`
keeps its backups in `.rockbox/database-backups`.

## Troubleshooting

**`tagcache: bad magic`.** The folder doesn't hold a current tagcache, the
files are damaged, or they come from an old Rockbox version. Check that you
passed the `.rockbox` folder to `ReadDir` (the CLI accepts either the root or
`.rockbox`).

**`open database_idx.tcd: no such file or directory`.** The player has no
database yet. Run *Database → Initialize Now* on the player, or build one with
`rbdb build --write`, which accepts an empty `.rockbox`.

**`Header.Dirty` is true.** A commit on the player did not finish. The data is
usually fine. `Encode` always writes a clean header, so rebuilding with
`rbdb build --write` clears the flag.

**The built database differs from the player's.** Run
`rbdb build --compare <player>`. It lists each field that differs, with the
player's value and go-rockbox's. Differences in `mtime` mean the files changed
since the player last updated. Anything else is a bug: please open an issue
with the output and, if you can, a sample file.

**Some files are missing from the built database.** Check
`Report.Problems` (or the `not indexed:` lines from `rbdb build`) for files
that couldn't be parsed. Also check for `database.ignore` files and hidden
folders.

**Statistics are all zero.** Gather Runtime Data was off on the player, so
there was nothing to keep.
