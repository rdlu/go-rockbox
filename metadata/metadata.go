// Package metadata reads audio file metadata the way Rockbox does.
//
// It is a port of Rockbox's lib/rbcodec/metadata parsers, quirks included,
// so that a database built from its output matches the one the player builds
// itself: the first value of a repeated tag wins, values are truncated to the
// player's buffer sizes, strings are NFC-normalised, and length and bitrate
// are computed with the player's formulas (for example an Opus file's length
// includes its pre-skip, and an Ogg file's bitrate excludes its comments).
//
// Supported: Ogg Vorbis/Opus (.ogg .oga .opus), FLAC, MP4/AAC/ALAC (.m4a
// .m4b .mp4) and MP3. Other formats Rockbox can play return ErrUnsupported.
package metadata

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Buffer limits of targets with more than 8 MB of RAM (all current players).
const (
	maxPath     = 260  // MAX_PATH: the value buffer of Vorbis comments
	id3v2Buf    = 1800 // ID3V2_BUF_SIZE
	id3v1Buf    = 4 * 92
	maxItemSize = 500 // ID3V2_MAX_ITEM_SIZE
	tagNameLen  = 32  // TAG_NAME_LENGTH
)

var (
	// ErrUnsupported is returned for files Rockbox may play but this
	// package cannot parse.
	ErrUnsupported = errors.New("unsupported format")
	// ErrNotAudio is returned for extensions Rockbox does not index.
	ErrNotAudio = errors.New("not an audio file")
)

// Metadata is what Rockbox's database stores about a file.
type Metadata struct {
	Title       string
	Artist      string
	Album       string
	Genre       string
	Composer    string
	Comment     string
	AlbumArtist string
	Grouping    string
	MBTrackID   string

	Year        int
	DiscNumber  int
	TrackNumber int // -1 when missing

	Length    int // milliseconds
	Bitrate   int // kbit/s
	Frequency int // Hz
	Codec     string
}

// Format is a codec Rockbox recognises by file extension.
type Format string

// Extensions Rockbox indexes, mapped to the parser used here. Formats
// without a parser are recognised (so the caller can tell they are audio) but
// return ErrUnsupported.
var formats = map[string]Format{
	"mp3": "mp3", "mp2": "", "mpa": "", "mp1": "",
	"ogg": "ogg", "oga": "ogg", "opus": "ogg",
	"flac": "flac",
	"m4a":  "mp4", "m4b": "mp4", "mp4": "mp4",
	"wav": "", "at3": "", "aif": "", "aiff": "", "wv": "", "ape": "", "mac": "",
	"mpc": "", "wma": "", "wmv": "", "asf": "", "spx": "", "aac": "", "ac3": "",
	"a52": "", "tta": "", "shn": "", "sid": "", "mod": "", "spc": "", "nsf": "",
	"nsfe": "", "dsf": "", "dff": "", "au": "", "snd": "", "vox": "", "w64": "",
	"cmc": "", "cm3": "", "cmr": "", "cms": "", "dmc": "", "dlt": "", "mpt": "",
	"mpd": "", "rmt": "", "tmc": "", "tm8": "", "tm2": "", "sap": "", "ay": "",
	"gbs": "", "hes": "", "kss": "", "sgc": "", "vgm": "", "vgz": "", "vtx": "",
	"oma": "", "aa3": "", "smf": "", "mmf": "", "rm": "", "ra": "", "rmvb": "",
	"adx": "", "mp4a": "",
}

// Recognised reports whether Rockbox indexes files with this name.
func Recognised(path string) bool {
	_, ok := formats[ext(path)]
	return ok
}

func ext(path string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
}

// Read parses path.
func Read(path string) (*Metadata, error) {
	f, ok := formats[ext(path)]
	if !ok {
		return nil, ErrNotAudio
	}
	r, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	st, err := r.Stat()
	if err != nil {
		return nil, err
	}
	m := &Metadata{TrackNumber: -1}
	t := newTags(m)
	switch f {
	case "ogg":
		err = readOgg(r, st.Size(), m, t)
	case "flac":
		err = readFLAC(r, st.Size(), m, t)
	case "mp4":
		err = readMP4(r, st.Size(), m, t)
	case "mp3":
		err = readMP3(r, st.Size(), m, t)
	default:
		return nil, ErrUnsupported
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	m.normalise()
	return m, nil
}

// normalise applies utf8_normalize (NFC), which keeps the original when the
// composed form would be longer.
func (m *Metadata) normalise() {
	for _, p := range []*string{&m.Title, &m.Artist, &m.Album, &m.Genre, &m.Composer, &m.Comment, &m.AlbumArtist, &m.Grouping} {
		if n := norm.NFC.String(*p); len(n) <= len(*p) {
			*p = n
		}
	}
}

// tags collects tag values with Rockbox's buffer accounting: each kept value
// takes len+1 bytes of a shared buffer, no value exceeds maxItemSize, and the
// first value of a field wins.
type tags struct {
	m                          *Metadata
	remaining                  int
	set                        map[*string]bool
	trackStr, discStr, yearStr string // track_string etc., kept for accounting
}

func newTags(m *Metadata) *tags {
	return &tags{m: m, remaining: id3v2Buf + id3v1Buf, set: map[*string]bool{}}
}

// store keeps v in *p unless *p is already set (parse_tag's tail).
func (t *tags) store(p *string, v string) {
	if t.set[p] {
		return
	}
	if i := strings.IndexByte(v, 0); i >= 0 {
		v = v[:i] // C strings end at NUL
	}
	n := min(len(v), t.remaining-1, maxItemSize)
	if n <= 0 {
		return
	}
	*p = v[:n]
	t.set[p] = true
	t.remaining -= n + 1
}

type tagType int

const (
	tagVorbis tagType = iota
	tagAPE
)

// parseTag is metadata_common.c parse_tag.
func (t *tags) parseTag(name, value string, typ tagType) {
	m := t.m
	var p *string
	switch strings.ToLower(name) {
	case "track", "tracknumber":
		if (name == "track" || strings.EqualFold(name, "track")) != (typ == tagAPE) {
			return
		}
		t.trackNumber(value)
		p = &t.trackStr
	case "discnumber", "disc":
		m.DiscNumber = atoi(value)
		p = &t.discStr
	case "year", "date":
		if strings.EqualFold(name, "year") != (typ == tagAPE) {
			return
		}
		m.Year = atoi(value)
		if m.Year < 1900 {
			m.Year = 0
		}
		p = &t.yearStr
	case "title":
		p = &m.Title
	case "artist":
		p = &m.Artist
	case "album":
		p = &m.Album
	case "genre":
		p = &m.Genre
	case "composer":
		p = &m.Composer
	case "comment":
		p = &m.Comment
	case "description":
		if typ != tagVorbis {
			return
		}
		p = &m.Comment
	case "albumartist", "album artist", "ensemble":
		p = &m.AlbumArtist
	case "grouping", "contentgroup", "content group":
		p = &m.Grouping
	case "musicbrainz_trackid", "http://musicbrainz.org":
		p = &m.MBTrackID
	default:
		return
	}
	t.store(p, value)
}

func (t *tags) trackNumber(v string) {
	if v == "" {
		return
	}
	n, rest := strtol(v)
	if !(n == 0 && rest != "") {
		t.m.TrackNumber = n
	}
}

// strtol parses a leading base-10 integer like C's strtol, returning the
// value and the unparsed rest.
func strtol(s string) (int, string) {
	i := 0
	for i < len(s) && (s[i] == ' ' || (s[i] >= '\t' && s[i] <= '\r')) {
		i++
	}
	start := i
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	digits := i
	n := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		if n < 1<<31 {
			n = n*10 + int(s[i]-'0')
		}
		i++
	}
	if i == digits {
		return 0, s[start:]
	}
	if n > 1<<31-1 {
		n = 1<<31 - 1
	}
	if neg {
		n = -n
	}
	return n, s[i:]
}

func atoi(s string) int {
	n, _ := strtol(s)
	return n
}
