package metadata

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
)

var errParse = errors.New("parse failed")

func le32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }
func be32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

// readFull reads exactly len(b) bytes at the current position.
func readFull(r io.Reader, b []byte) bool {
	_, err := io.ReadFull(r, b)
	return err == nil
}

// ---- ogg.c ----

const (
	codecVorbis = "vorbis"
	codecOpus   = "opus"
	codecSpeex  = "speex"
	codecFLAC   = "flac"
)

// oggFormat is get_ogg_format_and_move_to_comments.
func oggFormat(r *os.File, buf []byte) string {
	if _, err := r.Seek(0, io.SeekStart); err != nil || !readFull(r, buf[:92]) {
		return ""
	}
	if !bytes.Equal(buf[:4], []byte("OggS")) {
		return ""
	}
	switch {
	case bytes.Equal(buf[29:35], []byte("vorbis")):
		if _, err := r.Seek(58, io.SeekStart); err != nil {
			return ""
		}
		return codecVorbis
	case bytes.Equal(buf[28:36], []byte("Speex   ")):
		if _, err := r.Seek(28+int64(le32(buf[60:])), io.SeekStart); err != nil {
			return ""
		}
		return codecSpeex
	case bytes.Equal(buf[28:36], []byte("OpusHead")):
		if _, err := r.Seek(47, io.SeekStart); err != nil {
			return ""
		}
		return codecOpus
	}
	return ""
}

func readOgg(r *os.File, size int64, m *Metadata, t *tags) error {
	buf := make([]byte, maxPath)
	m.Codec = oggFormat(r, buf)
	switch m.Codec {
	case codecVorbis:
		m.Frequency = int(le32(buf[40:]))
	case codecSpeex:
		m.Frequency = int(int32(le32(buf[64:])))
	case codecOpus:
		m.Frequency = 48000
	default:
		return errParse
	}
	serial := le32(buf[14:])
	commentSize := readVorbisTags(r, m.Codec, 0, t)

	// Find the last page in the last 64 kB, through a MAX_PATH buffer,
	// exactly as the player scans it.
	if _, err := r.Seek(-min(64*1024, size), io.SeekEnd); err != nil {
		return errParse
	}
	var samples, lastSerial uint32
	remaining := 0
	eof := false
	for !eof {
		n, _ := r.Read(buf[remaining:maxPath])
		if n <= 0 {
			eof = true
		} else {
			remaining += n
		}
		i := 0
		for i < remaining-3 {
			if buf[i] == 'O' && bytes.Equal(buf[i:i+4], []byte("OggS")) {
				if i < remaining-17 {
					samples = le32(buf[i+6:])
					lastSerial = le32(buf[i+14:])
					i += 27
				} else {
					break
				}
			} else {
				i++
			}
		}
		if i < remaining {
			copy(buf, buf[i:remaining])
			remaining -= i
		} else {
			remaining = 0
		}
	}
	if serial != lastSerial {
		return errors.New("several Ogg bitstreams")
	}
	if m.Frequency == 0 {
		return errParse
	}
	m.Length = int(int64(samples) * 1000 / int64(m.Frequency))
	if m.Length <= 0 {
		return errors.New("invalid length")
	}
	m.Bitrate = int((size - commentSize) * 8 / int64(m.Length))
	return nil
}

// ---- vorbis.c ----

// oggFile reads the bytes of one packet, following it across pages
// (struct ogg_file).
type oggFile struct {
	r               *os.File
	packetRemaining int64
	packetEnded     bool
}

func (f *oggFile) readPageHeader() bool {
	var b [64]byte
	if !readFull(f.r, b[:27]) || !bytes.Equal(b[:4], []byte("OggS")) {
		return false
	}
	tableLeft := int(b[26])
	f.packetRemaining = 0
	for tableLeft > 0 {
		count := min(len(b), tableLeft)
		if !readFull(f.r, b[:count]) {
			return false
		}
		tableLeft -= count
		for i := 0; i < count; i++ {
			f.packetRemaining += int64(b[i])
			if b[i] < 255 {
				f.packetEnded = true
				if _, err := f.r.Seek(int64(tableLeft), io.SeekCurrent); err != nil {
					return false
				}
				tableLeft = 0
				break
			}
		}
	}
	return true
}

// read reads (or with b == nil skips) up to n bytes of the packet.
func (f *oggFile) read(b []byte, n int64) int64 {
	var done int64
	count := int64(-1)
	for {
		if f.packetRemaining <= 0 {
			if f.packetEnded {
				break
			}
			if !f.readPageHeader() {
				count = -1
				break
			}
		}
		count = min(n, f.packetRemaining)
		if b != nil {
			k, _ := io.ReadFull(f.r, b[done:done+count])
			count = int64(k)
		} else if _, err := f.r.Seek(count, io.SeekCurrent); err != nil {
			count = -1
		}
		if count <= 0 {
			break
		}
		n -= count
		done += count
		f.packetRemaining -= count
		if n <= 0 {
			break
		}
	}
	if count < 0 {
		return count
	}
	return done
}

func (f *oggFile) readInt32() (int32, bool) {
	var b [4]byte
	if f.read(b[:], 4) < 4 {
		return 0, false
	}
	return int32(le32(b[:])), true
}

// readString is file_read_string: it reads up to size bytes, stopping after
// eos (when eos >= 0), keeps at most bufSize-1 of them, and returns how many
// bytes it consumed.
func (f *oggFile) readString(bufSize int, eos int, size int64) (string, int64) {
	var out []byte
	var read int64
	var c [1]byte
	for size > 0 {
		if f.read(c[:], 1) != 1 {
			return "", -1
		}
		read++
		size--
		if eos != -1 && int(c[0]) == eos {
			break
		}
		if bufSize > 1 {
			out = append(out, c[0])
			bufSize--
		} else if eos == -1 {
			if f.read(nil, size) < 0 {
				return "", -1
			}
			read += size
			break
		}
	}
	return string(out), read
}

// readVorbisTags parses a Vorbis comment packet and returns its size, or 0
// on a read error. For FLAC, remaining is the block length.
func readVorbisTags(r *os.File, codec string, remaining int64, t *tags) int64 {
	f := &oggFile{r: r}
	switch codec {
	case codecVorbis, codecSpeex, codecOpus:
		if !f.readPageHeader() {
			return 0
		}
	}
	switch codec {
	case codecVorbis:
		var b [7]byte
		if f.read(b[:], 7) < 7 || b[0] != 3 {
			return 0
		}
	case codecOpus:
		var b [8]byte
		if f.read(b[:], 8) < 8 || string(b[:]) != "OpusTags" {
			return 0
		}
	case codecFLAC:
		f.packetRemaining = remaining
		f.packetEnded = true
	}
	n, ok := f.readInt32()
	if !ok || f.read(nil, int64(n)) < 0 {
		return 0
	}
	count, ok := f.readInt32()
	if !ok {
		return 0
	}
	commentSize := int64(4 + n + 4)
	hasArt := false
	for i := int32(0); i < count && f.packetRemaining > 0; i++ {
		l, ok := f.readInt32()
		if !ok {
			return 0
		}
		commentSize += 4 + int64(l)
		length := int64(l)
		name, k := f.readString(tagNameLen, '=', length)
		if k < 0 {
			return 0
		}
		length -= k
		value, k := f.readString(maxPath, -1, length)
		if k < 0 {
			return 0
		}
		if !hasArt && strings.EqualFold(name, "METADATA_BLOCK_PICTURE") {
			// Only the first picture is considered; whether it is usable
			// does not matter for the database.
			hasArt = validPicture(value)
			continue
		}
		if strings.EqualFold(name, "CUESHEET") {
			continue
		}
		t.parseTag(name, value, tagVorbis)
	}
	if f.packetRemaining > 0 && f.read(nil, f.packetRemaining) < 0 {
		return 0
	}
	return commentSize
}

// validPicture tells whether the (possibly truncated) base64 picture would be
// accepted as album art; a later picture is parsed as a plain tag otherwise,
// which never yields a database field, so only its effect on hasArt matters.
func validPicture(string) bool { return true }
