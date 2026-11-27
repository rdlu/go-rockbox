# Contributing to go-rockbox

## Setup

The toolchain is pinned in [`mise.toml`](mise.toml). With
[mise](https://mise.jdx.dev) installed:

```sh
git clone https://github.com/rdlu/go-rockbox
cd go-rockbox
mise trust && mise install   # installs the pinned Go
mise run check               # gofmt, go vet and the full test suite
```

Without mise, any Go at or above the version in `go.mod` works; run the
commands from `mise.toml` by hand.

| Task | What it runs |
|---|---|
| `mise run test` | `go test ./...`: unit, golden and example tests. Needs no audio tools. |
| `mise run vet` | Fails if any file needs `gofmt`, then runs `go vet`. |
| `mise run vuln` | `govulncheck ./...`: known vulnerabilities in code this module calls. |
| `mise run check` | `vet`, `test` and `vuln`; what CI runs and a pull request must pass. |
| `mise run deps:outdated` | Lists direct Go modules and mise tools with newer versions. |
| `mise run deps:update` | Updates Go modules, pins the newest mise tools, then runs `check`. |
| `mise run fuzz` | Fuzzes the database decoder until stopped. |
| `mise run test:player` | Round-trips a real player's database. Set `ROCKBOX_DB=<player>/.rockbox`. |
| `mise run test:card` | Rebuilds a real card and compares every entry with the player's own database. Set `ROCKBOX_CARD=<player>`. |
| `mise run install` | Installs `rbdb` into `$GOBIN`. |
| `mise run oracle` | Builds Rockbox's database tool (see below). |
| `mise run golden` | Regenerates `testdata/golden` and `testdata/tree` (see below). |

### Keeping dependencies current

Dependabot opens weekly pull requests for Go modules and GitHub Actions, and
CI tests them. It does not read `mise.toml`, so update the toolchain by hand
from time to time with `mise run deps:update`. CI also runs weekly, so a newly
published vulnerability fails the build even when nothing changed.

The `go` line in `go.mod` is the oldest Go the library supports, not the
toolchain version. Raise it only when the code needs something newer.

## Layout

```
tagcache/          database format: decode, encode, write, check
metadata/          audio parsers ported from Rockbox's lib/rbcodec/metadata
scan/              walking a player's storage, statistics carry-over, Compare
cmd/rbdb/          the CLI
internal/cmd/gengolden/   regenerates the golden files with Rockbox's tool
scripts/build-oracle.sh   builds that tool from a Rockbox source tree
testdata/fixture.json     the fixture library: paths and tags
testdata/tree/            the fixture rendered as audio files
testdata/golden/          databases Rockbox's tool built from testdata/tree
```

`testdata` has its own `go.mod`. That keeps it out of the published module:
some fixture file names, such as the emoji one, are not valid in a Go module
zip, and the proxy would refuse the whole module. `TestModuleFilePaths` fails
if a file anywhere else breaks those rules. Put case clashes and odd
characters in `testdata`, never in paths outside it.

## How the code is tested

The goal is to write exactly what Rockbox writes, so the tests compare against
Rockbox itself, not against expectations written by hand:

- `testdata/golden/<variant>` are databases built from `testdata/tree` by
  Rockbox's own `tools/database`. `upstream` is the stock tool; `firsttrack`
  is a build patched to store first-track back-references (see
  `tagcache.RefFirstTrack`).
- The `tagcache` tests decode the golden files, re-encode them, and require the
  same bytes. They also encode from `fixture.json` alone and require the same
  bytes again.
- The `scan` tests run `scan.Build` on `testdata/tree` and require the golden
  bytes.
- The `test:player` and `test:card` tasks do the same against your own
  player. They skip unless their environment variable is set. Run them
  before and after changing a parser or the encoder.

When you fix a difference from Rockbox, add the case to `fixture.json` and
regenerate the golden files, so the fix is checked against the real tool.

## Regenerating the golden files

You need this only after changing `testdata/fixture.json`. It needs, besides
Go:

- **ffmpeg** with libopus and libmp3lame. `MISE_ENV=golden mise install`
  installs one ([`mise.golden.toml`](mise.golden.toml)); a system ffmpeg
  works too.
- **A C toolchain and Perl** (`gcc`, `make`, `perl`) for Rockbox's build
  system. mise doesn't manage these; use your system's packages.
- **A Rockbox source tree:**
  `git clone https://git.rockbox.org/cgit/rockbox.git ~/src/rockbox`

```sh
mise run oracle ~/src/rockbox /tmp/rb-oracle          # prints the tool's path
MISE_ENV=golden mise run golden -tool upstream=/tmp/rb-oracle/database.hibyr1
#   add -tool firsttrack=<path> for the patched variant
mise run test
```

`build-oracle.sh` configures Rockbox for a target (`hibyr1` by default; pass
another as the third argument) and builds the PC database tool.
`gengolden` renders `fixture.json` to audio with ffmpeg, runs each tool on it,
and replaces `testdata/golden/<variant>` and `testdata/tree`. Different ffmpeg
versions produce slightly different audio. That is fine as long as the tree
and the golden files are committed together.

## Code conventions

- Code is `gofmt`-formatted and passes `go vet`.
- Ported behaviour cites its source: name the Rockbox function or file
  (`add_tagcache in apps/tagcache.c`) in a comment so the next reader can
  check it.
- Keep Rockbox's quirks, and document them where they surprise.
- Exported identifiers have doc comments. Add a runnable `Example` in
  `example_test.go` for new entry points; examples with an `// Output:` block
  are checked by `go test`.
- The module has one dependency (`golang.org/x/text`). Please discuss new ones
  in an issue first.

## Releases

Versions follow [semantic versioning](https://semver.org) with `vX.Y.Z` tags.
Before `v1.0.0` minor versions may change the API. pkg.go.dev picks up a new
tag on its own.

## License

By contributing you agree that your contribution is licensed under
GPL-2.0-or-later, the license of this project.
