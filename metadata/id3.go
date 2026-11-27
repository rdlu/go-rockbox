package metadata

import (
	"bytes"
	"strings"
)

// This file ports the ID3v1 and ID3v2 parsers of
// lib/rbcodec/metadata/id3tags.c. Rockbox keeps tag values as pointers into
// a byte buffer (id3v2buf followed by id3v1buf in struct mp3entry) and its
// accounting has quirks: values point at buffer offsets that later frames
// may overwrite, a retry pass reuses pointers from the first pass, and some
// frames give their space back. To match it, the buffer is simulated byte
// for byte and values are only read out of it at the end.

const (
	id3BufSize = id3v2Buf + id3v1Buf // sizeof(id3v2buf) + sizeof(id3v1buf)

	id3Ver10 = 0x01
	id3Ver11 = 0x02
	id3Ver22 = 0x03
	id3Ver23 = 0x04
	id3Ver24 = 0x05
)

// codepageUTF8 is the "default codepage" setting being UTF-8 (its default).
// ISO-8859-1 is the only other codepage supported here.
var codepageUTF8 = true

// strRef is a char* of struct mp3entry: NULL, an offset into the buffer, or
// a static string (a genre name).
type strRef struct {
	off    int // -1 for NULL or static
	static string
	isStat bool
}

var nullRef = strRef{off: -1}

func (r strRef) isNull() bool { return r.off < 0 && !r.isStat }

// mp3entry holds what get_mp3_metadata fills in struct mp3entry.
type mp3entry struct {
	buf [id3BufSize]byte

	title, artist, album, genre, discStr, trackStr, yearStr strRef
	composer, comment, albumartist, grouping, mbTrackID     strRef

	discnum, tracknum, year int
	id3version              int

	filesize, id3v1len, id3v2len uint32
	length, bitrate              uint32
	frequency, layer             int

	globalFF bool // global_ff_found
}

func (e *mp3entry) clearRefs() {
	for _, p := range e.refs() {
		*p = nullRef
	}
}

func (e *mp3entry) refs() []*strRef {
	return []*strRef{&e.title, &e.artist, &e.album, &e.genre, &e.discStr, &e.trackStr,
		&e.yearStr, &e.composer, &e.comment, &e.albumartist, &e.grouping, &e.mbTrackID}
}

// at reads the buffer like C would, with 0 past its end.
func (e *mp3entry) at(i int) byte {
	if i < 0 || i >= len(e.buf) {
		return 0
	}
	return e.buf[i]
}

// cstrlen is strlen on the buffer.
func (e *mp3entry) cstrlen(off int) int {
	n := 0
	for e.at(off+n) != 0 {
		n++
	}
	return n
}

func (e *mp3entry) cstr(off int) string {
	return string(e.buf[off : off+e.cstrlen(off)])
}

func (e *mp3entry) str(r strRef) string {
	switch {
	case r.isStat:
		return r.static
	case r.off >= 0:
		return e.cstr(r.off)
	}
	return ""
}

func bufRef(off int) strRef { return strRef{off: off} }

func genreRef(n int) strRef {
	if g, ok := numGenre(n); ok {
		return strRef{off: -1, static: g, isStat: true}
	}
	return nullRef
}

func (e *mp3entry) fill(m *Metadata) {
	m.Title = e.str(e.title)
	m.Artist = e.str(e.artist)
	m.Album = e.str(e.album)
	m.Genre = e.str(e.genre)
	m.Composer = e.str(e.composer)
	m.Comment = e.str(e.comment)
	m.AlbumArtist = e.str(e.albumartist)
	m.Grouping = e.str(e.grouping)
	m.MBTrackID = e.str(e.mbTrackID)
	m.Year = e.year
	m.DiscNumber = e.discnum
	m.TrackNumber = e.tracknum
	m.Length = int(e.length)
	m.Bitrate = int(e.bitrate)
	m.Frequency = e.frequency
	switch e.layer {
	case 0:
		m.Codec = "mp1"
	case 1:
		m.Codec = "mp2"
	default:
		m.Codec = "mp3"
	}
}

func unsync32(b0, b1, b2, b3 byte) uint32 {
	return uint32(b0&0x7f)<<21 | uint32(b1&0x7f)<<14 | uint32(b2&0x7f)<<7 | uint32(b3&0x7f)
}

// isspace is the C locale's, for a signed char (bytes >= 0x80 are not
// spaces).
func isspace(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') }

func isdigit(c byte) bool { return c >= '0' && c <= '9' }

// hasDigits reports whether strtol would convert any digits of s.
func hasDigits(s string) bool {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	if s != "" && (s[0] == '+' || s[0] == '-') {
		s = s[1:]
	}
	return s != "" && isdigit(s[0])
}

// getid3v1len returns 128 if the file ends with an ID3v1 tag.
func getid3v1len(fd *cfile) int {
	if fd.lseek(-128, seekEnd) == -1 {
		return 0
	}
	var b [3]byte
	if fd.read(b[:]) != 3 || string(b[:]) != "TAG" {
		return 0
	}
	return 128
}

// getid3v2len returns the size of the ID3v2 tag at the start of the file.
func getid3v2len(fd *cfile) int {
	var b [6]byte
	offset := 0
	if fd.lseek(0, seekSet) != -1 && fd.read(b[:6]) == 6 && string(b[:3]) == "ID3" {
		if fd.read(b[:4]) == 4 {
			offset = int(unsync32(b[0], b[1], b[2], b[3])) + 10
		}
	}
	fd.lseek(-10, seekCur)
	return offset
}

// setid3v1title reads the ID3v1 tag into id3v1buf.
func (e *mp3entry) setid3v1title(fd *cfile) bool {
	var buffer [128]byte
	if fd.lseek(-128, seekEnd) == -1 {
		return false
	}
	if fd.read(buffer[:]) != 128 || string(buffer[:3]) != "TAG" {
		return false
	}
	e.id3v1len = 128
	e.id3version = id3Ver10

	for i, o := range []int{3, 33, 63, 97, 93, 125, 127} {
		ptr := buffer[o:]
		switch i {
		case 0, 1, 2, 3:
			n := 30
			if i == 3 && buffer[125] == 0 {
				n = 28 // v1.1: a nil at 125 says the track number follows
			}
			for j := n - 1; j != 0 && (ptr[j] == 0 || ptr[j] == ' '); j-- {
				ptr[j] = 0
			}
			dst := id3v2Buf + 92*i
			end := e.isoDecode(ptr[:n], dst, 1<<31-1)
			e.buf[end] = 0
		case 4:
			ptr[4] = 0
			e.year = atoi(cstring(ptr))
		case 5:
			if ptr[0] == 0 && ptr[1] != 0 {
				e.tracknum = int(ptr[1])
				e.id3version = id3Ver11
			}
		case 6:
			e.genre = genreRef(int(ptr[0]))
		}
	}
	e.title = bufRef(id3v2Buf)
	e.artist = bufRef(id3v2Buf + 92)
	e.album = bufRef(id3v2Buf + 2*92)
	e.comment = bufRef(id3v2Buf + 3*92)
	return true
}

func cstring(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// isoDecode is iso_decode_ex with the default codepage, writing to the
// buffer at dst; it returns the end offset.
func (e *mp3entry) isoDecode(src []byte, dst, size int) int {
	return isoDecodeTo(src, e.buf[:], dst, size)
}

func isoDecodeTo(src, out []byte, u, size int) int {
	for _, c := range src {
		if size <= 0 {
			break
		}
		if c < 128 || codepageUTF8 {
			out[u] = c
			u++
			size--
		} else {
			u = utf8encodeEx(uint32(c), out, u, &size)
		}
	}
	return u
}

// utf8encodeEx is utf8encode_ex: it writes nothing once size runs out.
func utf8encodeEx(ucs uint32, out []byte, u int, size *int) int {
	tail := 0
	if ucs > 0x7f {
		for 5*tail+6 < 32 && ucs>>(5*tail+6) != 0 {
			tail++
		}
	}
	*size -= tail + 1
	if *size < 0 {
		return u
	}
	comp := [6]byte{0x00, 0xc0, 0xe0, 0xf0, 0xf8, 0xfc}
	out[u] = byte(ucs>>(6*tail)) | comp[tail]
	u++
	for tail > 0 {
		tail--
		out[u] = byte(ucs>>(6*tail))&0x3f | 0x80
		u++
	}
	return u
}

// unsynchronize is id3_unsynchronize, in place; it returns the new length.
func unsynchronize(b []byte, ffFound *bool) int {
	wp := 0
	for i := range b {
		c := b[i]
		b[wp] = c
		if *ffFound {
			if c != 0 {
				wp++
			}
			*ffFound = false
		} else {
			if c == 0xff {
				*ffFound = true
			}
			wp++
		}
	}
	return wp
}

// readUnsynched is read_unsynched: it reads until len(p) bytes remain after
// removing the unsynchronisation.
func (e *mp3entry) readUnsynched(fd *cfile, p []byte) int {
	wp := 0
	remaining := len(p)
	for remaining > 0 {
		rc := fd.read(p[wp : wp+remaining])
		if rc <= 0 {
			return rc
		}
		i := unsynchronize(p[wp:wp+remaining], &e.globalFF)
		remaining -= i
		wp += i
	}
	return len(p)
}

// skipUnsynched is skip_unsynched.
func (e *mp3entry) skipUnsynched(fd *cfile, n int) int {
	var buf [32]byte
	remaining := n
	for remaining > 0 {
		rlen := min(len(buf), remaining)
		rc := fd.read(buf[:rlen])
		if rc <= 0 {
			return rc
		}
		remaining -= unsynchronize(buf[:rlen], &e.globalFF)
	}
	return n
}

type id3Field int

const (
	fNone id3Field = iota
	fArtist
	fTitle
	fAlbum
	fTrack
	fDisc
	fYear
	fComposer
	fAlbumArtist
	fGrouping
	fComment
	fGenre
	fAlbumArt
	fUser
	fRVA2
	fUFID
)

// id3Taglist is taglist (with HAVE_ALBUMART).
var id3Taglist = []struct {
	tag    string
	field  id3Field
	binary bool
}{
	{"TPE1", fArtist, false}, {"TP1", fArtist, false},
	{"TIT2", fTitle, false}, {"TT2", fTitle, false},
	{"TALB", fAlbum, false}, {"TAL", fAlbum, false},
	{"TRK", fTrack, false},
	{"TPOS", fDisc, false}, {"TPA", fDisc, false},
	{"TRCK", fTrack, false},
	{"TDRC", fYear, false}, {"TYER", fYear, false}, {"TYE", fYear, false},
	{"TCOM", fComposer, false}, {"TCM", fComposer, false},
	{"TPE2", fAlbumArtist, false}, {"TP2", fAlbumArtist, false},
	{"TIT1", fGrouping, false}, {"TT1", fGrouping, false},
	{"COMM", fComment, false}, {"COM", fComment, false},
	{"TCON", fGenre, false}, {"TCO", fGenre, false},
	{"APIC", fAlbumArt, true}, {"PIC", fAlbumArt, true},
	{"TXXX", fUser, false},
	{"RVA2", fRVA2, true},
	{"UFID", fUFID, false},
}

// ptag is the char* a taglist entry stores into, or nil (offset 0).
func (e *mp3entry) ptag(f id3Field) *strRef {
	switch f {
	case fArtist:
		return &e.artist
	case fTitle:
		return &e.title
	case fAlbum:
		return &e.album
	case fTrack:
		return &e.trackStr
	case fDisc:
		return &e.discStr
	case fYear:
		return &e.yearStr
	case fComposer:
		return &e.composer
	case fAlbumArtist:
		return &e.albumartist
	case fGrouping:
		return &e.grouping
	case fComment:
		return &e.comment
	case fGenre:
		return &e.genre
	}
	return nil
}

// setid3v2title parses the ID3v2 tag at the file position.
func (e *mp3entry) setid3v2title(fd *cfile) {
	var header [10]byte
	var tmp [4]byte
	var minframesize int
	bufferpos := 0
	globalUnsynch := false
	itunesGapless := false

	e.globalFF = false
	if e.id3v2len < 10 {
		return
	}
	if fd.read(header[:10]) != 10 {
		return
	}
	size := int(e.id3v2len) - 10

	var version int
	switch header[3] {
	case 2:
		version, minframesize = id3Ver22, 8
	case 3:
		version, minframesize = id3Ver23, 12
	case 4:
		version, minframesize = id3Ver24, 12
	default:
		return
	}
	e.id3version = version
	e.year, e.discnum = 0, 0
	e.title, e.artist, e.album = nullRef, nullRef, nullRef

	globalFlags := header[5]
	if globalFlags&0x40 != 0 {
		if version == id3Ver23 {
			if fd.read(header[:10]) != 10 {
				return
			}
			// The size doesn't include the size field; the extended header
			// is not counted in "size" either (a Rockbox quirk).
			framelen := int(int32(bytes2int(header[0], header[1], header[2], header[3]) + 4))
			fd.lseek(int64(framelen-10), seekCur)
		}
		if version >= id3Ver24 {
			if fd.read(header[:4]) != 4 {
				return
			}
			framelen := int(unsync32(header[0], header[1], header[2], header[3]))
			fd.lseek(int64(framelen-4), seekCur)
		}
	}
	if globalFlags&0x80 != 0 {
		globalUnsynch = true
	}

	limitTagSize := false
	initialPos := fd.lseek(0, seekCur)
	initialSize := size
	buffersize := id3BufSize

retry:
	if limitTagSize {
		bufferpos = 0
		size = initialSize
		fd.lseek(initialPos, seekSet)
		e.buf = [id3BufSize]byte{}
	}

	for size >= minframesize {
		flags := 0
		var framelen int

		if version >= id3Ver23 {
			var rc int
			if globalUnsynch && version <= id3Ver23 {
				rc = e.readUnsynched(fd, header[:10])
			} else {
				rc = fd.read(header[:10])
			}
			if rc != 10 {
				return
			}
			size -= 10
			flags = int(header[8])<<8 | int(header[9])
			if version >= id3Ver24 {
				framelen = int(unsync32(header[4], header[5], header[6], header[7]))
			} else {
				framelen = int(int32(bytes2int(header[4], header[5], header[6], header[7])))
			}
			// CHAP frames only set up the embedded cuesheet.
		} else {
			if fd.read(header[:6]) != 6 {
				return
			}
			size -= 6
			framelen = int(header[3])<<16 | int(header[4])<<8 | int(header[5])
		}

		if framelen == 0 {
			if header[0] == 0 && header[1] == 0 && header[2] == 0 {
				return
			}
			continue
		}

		unsynch := false
		if flags != 0 {
			grouping := 0x0020
			if version >= id3Ver24 {
				grouping = 0x0040
			}
			if flags&grouping != 0 {
				fd.lseek(1, seekCur)
				framelen--
			}
			if flags&0x000c != 0 { // compression or encryption
				size -= framelen
				fd.lseek(int64(framelen), seekCur)
				continue
			}
			if flags&0x0002 != 0 {
				unsynch = true
			}
			if version >= id3Ver24 && flags&0x0001 != 0 { // data length indicator
				if fd.read(tmp[:]) != 4 {
					return
				}
				framelen -= 4
			}
		}

		if framelen == 0 {
			continue
		}
		if framelen < 0 {
			return
		}

		totframelen := framelen
		if framelen >= buffersize-bufferpos {
			framelen = buffersize - bufferpos - 1
		}
		if limitTagSize && maxItemSize < framelen {
			framelen = maxItemSize
		}

		matched := false
		for _, tr := range id3Taglist {
			if (version == id3Ver22) != (len(tr.tag) == 3) {
				continue
			}
			if string(header[:len(tr.tag)]) != tr.tag {
				continue
			}
			matched = true

			if bufferpos >= buffersize-1 {
				if limitTagSize {
					return
				}
				limitTagSize = true
				goto retry
			}

			tag := bufferpos
			var bytesread int
			if globalUnsynch && version <= id3Ver23 {
				bytesread = e.readUnsynched(fd, e.buf[tag:tag+framelen])
			} else {
				bytesread = fd.read(e.buf[tag : tag+framelen])
			}
			if bytesread != framelen {
				return
			}
			size -= bytesread

			if unsynch || (globalUnsynch && version >= id3Ver24) {
				ff := false
				bytesread = unsynchronize(e.buf[tag:tag+bytesread], &ff)
			}

			// COMM: drop the language and the short description.
			if tr.field == fComment {
				if buffersize-bufferpos <= 4 {
					return
				}
				if bytesread >= 8 && string(e.buf[tag+4:tag+8]) == "iTun" {
					if bytesread >= 12 && string(e.buf[tag+4:tag+12]) == "iTunSMPB" {
						itunesGapless = true
					} else {
						break // other iTunes comments are ignored
					}
				}
				offset := 3 + e.unicodeLen(e.buf[tag], tag+4)
				if bytesread > offset {
					bytesread -= offset
					copy(e.buf[tag+1:tag+bytesread], e.buf[tag+1+offset:tag+offset+bytesread])
				}
			}

			if !tr.binary {
				if tr.field == fUser && bytesread >= 14 && e.isCuesheet(tag) {
					break // an embedded cuesheet
				}
				if !e.parseAsUTF8(tag, &bytesread) {
					utf8Size := min(4*bytesread, id3v2Buf)
					utf8buf := make([]byte, 2*utf8Size+16)
					e.unicodeMunge(tag, utf8buf, &bytesread, utf8Size)
					if bytesread >= buffersize-bufferpos {
						bytesread = buffersize - bufferpos - 1
					}
					copy(e.buf[tag:tag+bytesread], utf8buf)
				}
				for bytesread > 0 && isspace(e.buf[tag+bytesread-1]) {
					bytesread--
				}
			}

			if bytesread == 0 {
				break // skip empty frames
			}
			e.buf[tag+bytesread] = 0

			if itunesGapless {
				itunesGapless = false
				break
			}

			bufferpos += bytesread + 1

			if p := e.ptag(tr.field); p != nil && p.isNull() {
				*p = bufRef(tag)
			}

			switch tr.field {
			case fTrack:
				if s := e.cstr(tag); s != "" {
					// strtol's end pointer is the string itself when it
					// finds no digits.
					n, rest := strtol(s)
					if !(n == 0 && (rest != "" || !hasDigits(s))) {
						e.tracknum = n
					}
				}
			case fDisc:
				e.discnum = atoi(e.cstr(tag))
			case fYear:
				e.year = atoi(e.cstr(tag))
			case fGenre:
				bufferpos = e.parseGenre(tag)
			case fUser:
				bufferpos = e.parseUser(tag, bufferpos)
			case fRVA2:
				bufferpos = tag
			case fUFID:
				bufferpos = e.parseMBTID(tag, bufferpos)
			}
			break
		}

		if !matched {
			if globalUnsynch && version <= id3Ver23 {
				size -= e.skipUnsynched(fd, totframelen)
			} else {
				size -= totframelen
				if fd.lseek(int64(totframelen), seekCur) == -1 {
					return
				}
			}
		} else if framelen < totframelen {
			if globalUnsynch && version <= id3Ver23 {
				size -= e.skipUnsynched(fd, totframelen-framelen)
			} else {
				fd.lseek(int64(totframelen-framelen), seekCur)
				size -= totframelen - framelen
			}
		}
	}
}

// parseGenre is parsegenre: a "(n)" or bare number names an ID3v1 genre.
func (e *mp3entry) parseGenre(tag int) int {
	if e.id3version >= id3Ver24 {
		if isdigit(e.at(tag)) {
			e.genre = genreRef(atoi(e.cstr(tag)))
			return tag
		}
	} else if e.at(tag) == '(' && e.at(tag+1) != '(' {
		e.genre = genreRef(atoi(e.cstr(tag + 1)))
		return tag
	}
	e.genre = bufRef(tag)
	return tag + e.cstrlen(tag) + 1
}

// parseUser is parseuser: TXXX "ALBUM ARTIST" sets the album artist (the
// last one wins); other TXXX frames give their space back.
func (e *mp3entry) parseUser(tag, bufferpos int) int {
	descLen := e.cstrlen(tag)
	length := 0
	if tag+descLen+2 < bufferpos {
		value := tag + descLen + 1
		if strings.EqualFold(e.cstr(tag), "ALBUM ARTIST") {
			length = e.cstrlen(value) + 1
			copy(e.buf[tag:tag+length-1], e.buf[value:value+length-1])
			e.buf[tag+length-1] = 0
			e.albumartist = bufRef(tag)
		}
	}
	return tag + length
}

// parseMBTID is parsembtid.
func (e *mp3entry) parseMBTID(tag, bufferpos int) int {
	descLen := e.cstrlen(tag)
	if tag+descLen+2 < bufferpos {
		value := tag + descLen + 1
		if strings.EqualFold(e.cstr(tag), "http://musicbrainz.org") && e.cstrlen(value) == 36 {
			e.mbTrackID = bufRef(value)
			return bufferpos + 36 + 1
		}
	}
	return bufferpos
}

// unicodeLen is unicode_len: the length in bytes of the string at off,
// including its terminator.
func (e *mp3entry) unicodeLen(enc byte, off int) int {
	if enc == 1 || enc == 2 {
		s := off
		for {
			first := e.at(s)
			s++
			second := e.at(s)
			s++
			if first|second == 0 {
				break
			}
		}
		return s - off
	}
	return e.cstrlen(off) + 1
}

// isCuesheet is is_cuesheet: a TXXX "CUESHEET" frame.
func (e *mp3entry) isCuesheet(tag int) bool {
	const key = "CUESHEET"
	p := tag + 1
	switch e.at(tag) {
	case 1:
		if ok, _ := e.utf16HasBOM(p); !ok {
			return false
		}
		p += 2
	case 2:
	case 0, 3:
		for i := 0; i < len(key); i++ {
			if e.at(p+i) != key[i] {
				return false
			}
		}
		return true
	default:
		return false
	}
	for i := 0; i < len(key); i++ {
		// char is signed on the players
		if int(int8(e.at(p+2*i)))+int(int8(e.at(p+2*i+1))) != int(key[i]) {
			return false
		}
	}
	return true
}

// parseAsUTF8 is parse_as_utf8.
func (e *mp3entry) parseAsUTF8(tag int, length *int) bool {
	switch e.buf[tag] {
	case 1, 2:
		return false
	case 0:
		if !codepageUTF8 {
			return false
		}
		fallthrough
	case 3:
		*length--
		copy(e.buf[tag:tag+*length], e.buf[tag+1:tag+1+*length])
		return true
	default:
		return codepageUTF8
	}
}

func (e *mp3entry) utf16HasBOM(p int) (bom, le bool) {
	switch uint32(e.at(p))<<8 | uint32(e.at(p+1)) {
	case 0xfeff:
		return true, false
	case 0xfffe:
		return true, true
	}
	return false, e.at(p+1) == 0
}

// unicodeMunge is unicode_munge: it decodes the frame at tag (UTF-16, or
// ISO-8859-1 with that codepage) into out.
func (e *mp3entry) unicodeMunge(tag int, out []byte, length *int, utf8Size int) {
	str := tag
	u := 0
	switch e.buf[str] {
	case 1, 2:
		*length--
		str++
		i := 0
		for {
			bom, le := e.utf16HasBOM(str)
			if bom {
				str += 2
				*length -= 2
			}
			start := str
			for i < *length && (e.at(str) != 0 || e.at(str+1) != 0) {
				str += 2
				i += 2
			}
			u = e.utf16decode(start, out, u, (str-start)>>1, utf8Size, le)
			out[u] = 0
			u++
			utf8Size -= u // sic: the total so far, not this string's
			str += 2
			i += 2
			if !(i < *length && utf8Size > 0) {
				break
			}
		}
		*length = u - 1
	case 0:
		str++
		*length--
		fallthrough
	default:
		n := max(*length, 0)
		src := make([]byte, n)
		for k := range src {
			src[k] = e.at(str + k)
		}
		u = isoDecodeTo(src, out, 0, utf8Size)
		out[u] = 0
		*length = u
	}
}

// utf16decode decodes count UTF-16 units at p into out at u.
func (e *mp3entry) utf16decode(p int, out []byte, u, count, size int, le bool) int {
	l := 0
	if le {
		l = 1
	}
	for count > 0 && size > 0 {
		var ucs uint32
		if hi := e.at(p + l); hi >= 0xd8 && hi < 0xe0 {
			ucs = uint32(0x10000 + (int(e.at(p+1-l))<<10 | (int(e.at(p+l))-0xd8)<<18 |
				int(e.at(p+2+1-l)) | (int(e.at(p+2+l))-0xdc)<<8))
			p += 4
			count -= 2
		} else {
			ucs = uint32(e.at(p+l))<<8 | uint32(e.at(p+1-l))
			p += 2
			count--
		}
		u = utf8encodeEx(ucs, out, u, &size)
	}
	return u
}
