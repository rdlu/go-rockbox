package metadata

import (
	"bytes"
	"errors"
	"io"
	"os"
)

// skipID3v2 is metadata_common.c skip_id3v2.
func skipID3v2(r *os.File) bool {
	var b [10]byte
	if !readFull(r, b[:4]) {
		return false
	}
	if !bytes.Equal(b[:3], []byte("ID3")) {
		_, err := r.Seek(0, io.SeekStart)
		return err == nil
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil || !readFull(r, b[:10]) {
		return false
	}
	off := int64(unsync(b[6], b[7], b[8], b[9])) + 10
	_, err := r.Seek(off, io.SeekStart)
	return err == nil
}

func unsync(a, b, c, d byte) int {
	return int(a&0x7f)<<21 | int(b&0x7f)<<14 | int(c&0x7f)<<7 | int(d&0x7f)
}

func readFLAC(r *os.File, size int64, m *Metadata, t *tags) error {
	m.Codec = codecFLAC
	buf := make([]byte, maxPath)
	if !skipID3v2(r) || !readFull(r, buf[:4]) || !bytes.Equal(buf[:4], []byte("fLaC")) {
		return errParse
	}
	gotInfo := false
	fail := func() error {
		if gotInfo {
			return nil
		}
		return errParse
	}
	for last := false; !last; {
		if !readFull(r, buf[:4]) {
			return fail()
		}
		last = buf[0]&0x80 != 0
		typ := buf[0] & 0x7f
		n := int64(buf[1])<<16 | int64(buf[2])<<8 | int64(buf[3])
		switch {
		case typ == 0:
			if gotInfo || n < 18 || n >= maxPath || !readFull(r, buf[:n]) {
				return errParse
			}
			m.Frequency = int(buf[10])<<12 | int(buf[11])<<4 | int(buf[12]&0xf0)>>4
			if m.Frequency == 0 {
				return errParse
			}
			gotInfo = true
			total := int64(be32(buf[14:]))
			if total > 0 {
				m.Length = int(total * 1000 / int64(m.Frequency))
				if m.Length == 0 {
					return errors.New("zero length")
				}
				// unsigned long (32-bit on the player) arithmetic
				m.Bitrate = int(uint32(size*8) / uint32(m.Length))
			} else {
				m.Length, m.Bitrate = 0, 0
			}
		case typ == 4:
			if readVorbisTags(r, codecFLAC, n, t) == 0 {
				return fail()
			}
		case typ == 6 || !last:
			if _, err := r.Seek(n, io.SeekCurrent); err != nil {
				return fail()
			}
		}
	}
	return nil
}
