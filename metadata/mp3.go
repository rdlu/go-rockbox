package metadata

import (
	"errors"
	"io"
	"os"
)

// This file ports lib/rbcodec/metadata/mp3.c. The ID3 parsers are in
// id3.go and the MPEG stream analysis in mp3data.go.

var (
	errMP3NoAudio = errors.New("mp3: no audio frames")
	errMP3Length  = errors.New("mp3: no length")
)

// readMP3 is get_mp3_metadata.
func readMP3(r *os.File, size int64, m *Metadata, _ *tags) error {
	fd := newCfile(r, size)
	e := &mp3entry{tracknum: m.TrackNumber}
	e.clearRefs()

	e.filesize = uint32(size)
	e.id3v1len = uint32(getid3v1len(fd))
	e.id3v2len = uint32(getid3v2len(fd))

	if e.id3v2len != 0 {
		e.setid3v2title(fd)
	}
	l := e.songLength(fd)
	if l < 0 {
		return errMP3NoAudio
	}
	e.length = uint32(l)

	// Only seek to the end of the file if there is no ID3v2 tag.
	if e.id3v2len == 0 {
		e.setid3v1title(fd)
	}
	if e.length == 0 || e.filesize < 8 {
		return errMP3Length
	}
	e.fill(m)
	return nil
}

// songLength is getsonglength: the length in ms, 0 if unknown, -1 when no
// audio frame was found (or the length doesn't fit an int).
func (e *mp3entry) songLength(fd *cfile) int32 {
	if fd.lseek(int64(e.id3v2len), seekSet) == -1 {
		return 0
	}
	var info mp3info
	bytecount := mp3FileInfo(fd, &info)
	if bytecount < 0 {
		return -1
	}

	// The tags are subtracted here, and again (a Rockbox quirk) for the
	// expected byte count below.
	e.filesize -= e.id3v1len + e.id3v2len

	if info.byteCount != 0 {
		expected := e.filesize - e.id3v1len - e.id3v2len
		diff := max(10240, info.byteCount/20)
		if info.byteCount > expected+diff || info.byteCount < expected-diff {
			info.byteCount = 0
			info.frameCount = 0
			info.fileTime = 0
			info.encPadding = 0
		}
	}

	e.filesize -= uint32(int32(bytecount))

	e.bitrate = uint32(info.bitrate)
	e.frequency = info.frequency
	e.layer = info.layer

	filetime := info.fileTime
	if filetime == 0 {
		if info.bitrate < 8 {
			filetime = 0
		} else {
			filetime = e.filesize / uint32(info.bitrate>>3)
		}
	}
	return int32(filetime)
}

// cfile gives an os.File the read/lseek semantics of a C file descriptor,
// with a read cache because the frame search reads byte by byte.
type cfile struct {
	r     io.ReaderAt
	size  int64
	pos   int64
	cache []byte
	coff  int64 // file offset of cache[0]
}

const (
	seekSet = iota
	seekCur
	seekEnd
)

func newCfile(r io.ReaderAt, size int64) *cfile {
	return &cfile{r: r, size: size}
}

// read reads up to len(p) bytes, returning the count (0 at the end).
func (f *cfile) read(p []byte) int {
	n := 0
	for n < len(p) && f.pos < f.size {
		if f.pos < f.coff || f.pos >= f.coff+int64(len(f.cache)) {
			if len(p)-n >= 32<<10 {
				k, _ := f.r.ReadAt(p[n:], f.pos)
				if k <= 0 {
					break
				}
				n += k
				f.pos += int64(k)
				continue
			}
			if f.cache == nil {
				f.cache = make([]byte, 0, 32<<10)
			}
			k, _ := f.r.ReadAt(f.cache[:cap(f.cache)], f.pos)
			if k <= 0 {
				f.cache = f.cache[:0]
				break
			}
			f.cache = f.cache[:k]
			f.coff = f.pos
		}
		k := copy(p[n:], f.cache[f.pos-f.coff:])
		n += k
		f.pos += int64(k)
	}
	return n
}

// lseek returns the new position, or -1 (leaving it unchanged) when it would
// be negative.
func (f *cfile) lseek(off int64, whence int) int64 {
	switch whence {
	case seekCur:
		off += f.pos
	case seekEnd:
		off += f.size
	}
	if off < 0 {
		return -1
	}
	f.pos = off
	return off
}
