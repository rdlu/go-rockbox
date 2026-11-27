# go-rockbox

Go tools for [Rockbox](https://www.rockbox.org) players. This repo currently
contains one package:

- **`tagcache`** reads and writes the Rockbox database (`.rockbox/database_*.tcd`).

```go
db, err := tagcache.ReadDir("/run/media/me/PLAYER/.rockbox")
for _, e := range db.Live() {
    fmt.Println(e.Artist, "-", e.Title, e.PlayCount)
}
```

The format is described in the [`tagcache` package documentation](tagcache/doc.go).

- **Reading:** `ReadDir` / `ReadFS` decode the master index and every tag file,
  in either byte order. `ReadTagFile` returns the raw entries of a single tag
  file.
- **Writing:** `Encode` builds the full file set from a list of entries: sorted,
  case-insensitively de-duplicated and padded, as Rockbox does.
  - `Entry.Normalize` applies Rockbox's rules for new files: `<Untagged>`,
    grouping and canonical-artist fallbacks, and a missing track number becomes −1.
  - `WriteDir` installs the files safely: it can back up the old files first,
    writes each file to a temporary name and renames it, and renames the master
    index last.
- **Statistics:** play count, rating, play time and last-played order are part
  of each `Entry`. Rockbox only records them when
  *Settings → General Settings → Database → Gather Runtime Data* is on.
- **Forks:** `UniqueRef` covers both upstream Rockbox (unique tag entries have
  `idx_id = -1`) and builds that reference the first track carrying the value.
  `DetectUniqueRef` tells them apart.

Rockbox keeps the database open while it runs. Only write to a player's
database while its storage is mounted on a computer.

## rbdb

```
go install github.com/rdlu/go-rockbox/cmd/rbdb@latest

rbdb stats  /run/media/me/PLAYER   # counts, most played
rbdb dump   /run/media/me/PLAYER   # every entry (--json)
rbdb tags   /run/media/me/PLAYER artist
rbdb verify /run/media/me/PLAYER   # files not indexed, missing, or mangled
```

`verify` lists three kinds of problems:

- **Not indexed:** audio files the database doesn't know about. Run *Database →
  Update Now* on the player.
- **Missing:** entries whose file is gone from the card.
- **Mangled:** files whose names contain characters outside the Basic
  Multilingual Plane, such as emoji. Some players' filesystem layer reports
  these characters as `?`, so the database stores a name that doesn't exist
  on the card.

## Tests

The tests check this package against Rockbox itself:

- **Golden files:** `testdata/fixture.json` describes a small tagged library
  (case clashes, duplicate titles, untagged files, `<Untagged>` sorting,
  non-ASCII text, mp3/flac/opus). `internal/cmd/gengolden` renders it with
  ffmpeg and runs Rockbox's own database tool (`tools/database`) on it. The
  resulting databases are committed under `testdata/golden/`, in two variants:
  `upstream` and `firsttrack`.
- **What is checked:**
  - decoding matches the fixture;
  - re-encoding Rockbox's output reproduces it **byte for byte**;
  - encoding from the fixture alone reproduces it too;
  - tag-file invariants (sorting, padding, de-duplication, `idx_id` back-references);
  - both byte orders round-trip;
  - `WriteDir` behaves as described;
  - the decoder survives fuzzing.

```
go test ./...
ROCKBOX_DB=/run/media/me/PLAYER/.rockbox go test ./tagcache -run Real   # a real player
go test ./tagcache -fuzz FuzzReadFS
```

To regenerate the golden files (needs a Rockbox source tree, a C toolchain and ffmpeg):

```
scripts/build-oracle.sh ~/src/rockbox /tmp/rb-oracle
go run ./internal/cmd/gengolden -tool upstream=/tmp/rb-oracle/database.hibyr1 [-tool firsttrack=…]
```

## License

GPL-2.0-or-later, the same as Rockbox. The format was implemented by reading
Rockbox's `apps/tagcache.c`, and the tests run Rockbox's own tool.
