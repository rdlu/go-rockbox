package metadata

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// MPEG-1 layer III, 128 kbit/s, 44.1 kHz, stereo: 417-byte frames.
const (
	testFrameHeader = 0xFFFB9000
	testFrameSize   = 417
)

func mpegFrames(n int) []byte {
	var b bytes.Buffer
	for range n {
		f := make([]byte, testFrameSize)
		binary.BigEndian.PutUint32(f, testFrameHeader)
		b.Write(f)
	}
	return b.Bytes()
}

// vbrFrame is a first frame carrying a Xing/Info/VBRI header.
func vbrFrame(kind string, frames, nbytes uint32) []byte {
	f := make([]byte, testFrameSize)
	binary.BigEndian.PutUint32(f, testFrameHeader)
	h := f[4+32:] // MPEG-1 stereo
	copy(h, kind)
	if kind == "VBRI" {
		binary.BigEndian.PutUint32(h[10:], nbytes)
		binary.BigEndian.PutUint32(h[14:], frames)
	} else {
		binary.BigEndian.PutUint32(h[4:], vbrFramesFlag|vbrBytesFlag)
		binary.BigEndian.PutUint32(h[8:], frames)
		binary.BigEndian.PutUint32(h[12:], nbytes)
	}
	return f
}

func synchsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

type frame struct {
	id   string
	data []byte
}

func id3v2(version byte, frames ...frame) []byte {
	var body bytes.Buffer
	for _, f := range frames {
		body.WriteString(f.id)
		switch version {
		case 2:
			n := len(f.data)
			body.Write([]byte{byte(n >> 16), byte(n >> 8), byte(n)})
		case 3:
			body.Write(binary.BigEndian.AppendUint32(nil, uint32(len(f.data))))
			body.Write([]byte{0, 0})
		case 4:
			body.Write(synchsafe(len(f.data)))
			body.Write([]byte{0, 0})
		}
		body.Write(f.data)
	}
	body.Write(make([]byte, 16)) // padding
	h := append([]byte{'I', 'D', '3', version, 0, 0}, synchsafe(body.Len())...)
	return append(h, body.Bytes()...)
}

func latin1(s string) []byte { return append([]byte{0}, s...) }
func utf8z(s string) []byte  { return append([]byte{3}, s...) }

func utf16le(s string) []byte {
	b := []byte{1, 0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

func readBytes(t *testing.T, data []byte) *Metadata {
	t.Helper()
	p := filepath.Join(t.TempDir(), "t.mp3")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Read(p)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func check[T comparable](t *testing.T, name string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestMP3CBRLength(t *testing.T) {
	m := readBytes(t, mpegFrames(100))
	// 41700 bytes at 128 kbit/s (16 bytes per ms)
	check(t, "Length", m.Length, 41700/16)
	check(t, "Bitrate", m.Bitrate, 128)
	check(t, "Frequency", m.Frequency, 44100)
	check(t, "Codec", m.Codec, "mp3")
	check(t, "TrackNumber", m.TrackNumber, -1)
}

func TestMP3XingAndVBRI(t *testing.T) {
	for _, kind := range []string{"Xing", "VBRI"} {
		t.Run(kind, func(t *testing.T) {
			data := append(vbrFrame(kind, 100, 101*testFrameSize), mpegFrames(100)...)
			m := readBytes(t, data)
			// 100 frames of 1152/44100 s: 100*1280/49 ms
			check(t, "Length", m.Length, 100*1280/49)
			check(t, "Bitrate", m.Bitrate, 101*testFrameSize*8/(100*1280/49))
		})
	}
	// A byte count far from the file size is ignored, but the bitrate it
	// gave is kept.
	data := append(vbrFrame("Xing", 100, 5_000_000), mpegFrames(100)...)
	m := readBytes(t, data)
	check(t, "Bitrate", m.Bitrate, 5_000_000*8/(100*1280/49))
	check(t, "Length", m.Length, 100*testFrameSize/(m.Bitrate>>3))
}

func TestMP3NoFrames(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.mp3")
	os.WriteFile(p, make([]byte, 4096), 0o644)
	if _, err := Read(p); err == nil {
		t.Fatal("no error for a file without frames")
	}
}

func TestID3v23(t *testing.T) {
	mbid := "0123456789abcdef0123456789abcdef0123"
	tag := id3v2(3,
		frame{"TIT2", latin1("Title  ")},
		frame{"TPE1", utf16le("Ärtist")},
		frame{"TALB", latin1("Album")},
		frame{"TRCK", latin1("3/12")},
		frame{"TPOS", latin1("2/2")},
		frame{"TYER", latin1("1999")},
		frame{"TCON", latin1("(17)")},
		frame{"COMM", append(latin1("eng"), "iTunNORM\x00 0000"...)},
		frame{"COMM", append(latin1("eng"), "\x00hello"...)},
		frame{"TPE2", latin1("Band")},
		frame{"TXXX", latin1("ALBUM ARTIST\x00Album Artist")},
		frame{"TIT1", latin1("Group")},
		frame{"TCOM", utf16le("Composer")},
		frame{"UFID", []byte("http://musicbrainz.org\x00" + mbid)},
		frame{"TIT2", latin1("Second title")},
	)
	m := readBytes(t, append(tag, mpegFrames(20)...))
	check(t, "Title", m.Title, "Title") // trailing spaces cut, first wins
	check(t, "Artist", m.Artist, "Ärtist")
	check(t, "Album", m.Album, "Album")
	check(t, "TrackNumber", m.TrackNumber, 3)
	check(t, "DiscNumber", m.DiscNumber, 2)
	check(t, "Year", m.Year, 1999)
	check(t, "Genre", m.Genre, "Rock")
	check(t, "Comment", m.Comment, "hello")                // iTunes comments skipped
	check(t, "AlbumArtist", m.AlbumArtist, "Album Artist") // TXXX beats TPE2
	check(t, "Grouping", m.Grouping, "Group")
	check(t, "Composer", m.Composer, "Composer")
	check(t, "MBTrackID", m.MBTrackID, mbid)
	check(t, "Length", m.Length, 20*testFrameSize/16)
}

func TestID3v24(t *testing.T) {
	tag := id3v2(4,
		frame{"TIT2", utf8z("Tïtle\x00Other")},
		frame{"TCON", utf8z("17")},
		frame{"TDRC", utf8z("2005-01-01")},
		frame{"TRCK", utf8z("x")},
		frame{"TCON", utf8z("Ambient")}, // the last TCON wins
	)
	m := readBytes(t, append(tag, mpegFrames(20)...))
	check(t, "Title", m.Title, "Tïtle")
	check(t, "Genre", m.Genre, "Ambient")
	check(t, "Year", m.Year, 2005)
	check(t, "TrackNumber", m.TrackNumber, -1)
}

func TestID3v22(t *testing.T) {
	tag := id3v2(2,
		frame{"TT2", latin1("Old")},
		frame{"TP1", latin1("Artist")},
		frame{"TCO", latin1("(RX)")}, // atoi("RX)") is 0: Blues
		frame{"TRK", latin1("07")},
	)
	m := readBytes(t, append(tag, mpegFrames(20)...))
	check(t, "Title", m.Title, "Old")
	check(t, "Artist", m.Artist, "Artist")
	check(t, "Genre", m.Genre, "Blues")
	check(t, "TrackNumber", m.TrackNumber, 7)
}

// A frame that doesn't fit the buffer makes Rockbox start over with items
// limited to 500 bytes, keeping the pointers it set in the first pass even
// though the values have moved.
func TestID3RetryWithLimit(t *testing.T) {
	apic := append([]byte("\x00image/jpeg\x00\x03\x00"), bytes.Repeat([]byte("Z"), 3000)...)
	tag := id3v2(3,
		frame{"TCOM", latin1(strings.Repeat("c", 800))},
		frame{"TIT2", latin1("Title")},
		frame{"APIC", apic},
		frame{"TALB", latin1("Album")},
	)
	m := readBytes(t, append(tag, mpegFrames(20)...))
	// 500 bytes of frame, including the encoding byte
	check(t, "Composer", m.Composer, strings.Repeat("c", 499))
	check(t, "Album", m.Album, "Album")
	// The title still points at offset 801, now inside the APIC frame
	// stored at 506..1005 (whose image data starts at 506+15).
	check(t, "Title", m.Title, strings.Repeat("Z", 1006-801))

	// Without the APIC frame there is no retry.
	tag = id3v2(3,
		frame{"TCOM", latin1(strings.Repeat("c", 800))},
		frame{"TIT2", latin1("Title")},
	)
	m = readBytes(t, append(tag, mpegFrames(20)...))
	check(t, "Composer", m.Composer, strings.Repeat("c", 800))
	check(t, "Title", m.Title, "Title")
}

func TestID3v1(t *testing.T) {
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	copy(v1[3:], "V1 Title     ")
	copy(v1[33:], "Artist")
	copy(v1[63:], "    ") // only spaces: the first byte is kept
	copy(v1[93:], "2001")
	copy(v1[97:], "A comment")
	v1[126] = 7 // v1.1 track number
	v1[127] = 8 // Jazz
	m := readBytes(t, append(mpegFrames(20), v1...))
	check(t, "Title", m.Title, "V1 Title")
	check(t, "Artist", m.Artist, "Artist")
	check(t, "Album", m.Album, " ")
	check(t, "Year", m.Year, 2001)
	check(t, "Comment", m.Comment, "A comment")
	check(t, "TrackNumber", m.TrackNumber, 7)
	check(t, "Genre", m.Genre, "Jazz")
	check(t, "Length", m.Length, 20*testFrameSize/16)

	// The ID3v1 tag is ignored when there is an ID3v2 tag.
	tag := id3v2(3, frame{"TALB", latin1("Album")})
	m = readBytes(t, append(append(tag, mpegFrames(20)...), v1...))
	check(t, "Title", m.Title, "")
	check(t, "Album", m.Album, "Album")
	check(t, "TrackNumber", m.TrackNumber, -1)
}

func TestUnsynchronize(t *testing.T) {
	b := []byte{1, 0xff, 0, 0xe0, 0xff, 0, 0, 2}
	ff := false
	n := unsynchronize(b, &ff)
	check(t, "result", string(b[:n]), string([]byte{1, 0xff, 0xe0, 0xff, 0, 2}))
}

func TestID3Latin1Codepage(t *testing.T) {
	codepageUTF8 = false
	defer func() { codepageUTF8 = true }()
	tag := id3v2(3, frame{"TIT2", latin1("caf\xe9")})
	m := readBytes(t, append(tag, mpegFrames(20)...))
	check(t, "Title", m.Title, "café")
}
