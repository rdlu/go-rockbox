package metadata

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// A port of mp4.c. Positions follow the C code's lseek calls: an atom
// handler may read part of an atom, then the walker seeks to its end.

func fourcc(s string) uint32 { return binary.BigEndian.Uint32([]byte(s)) }

func itunes(s string) uint32 { return 0xa9<<24 | fourcc("\x00"+s)&0xffffff }

var (
	mp4aART  = fourcc("aART")
	mp4alac  = fourcc("alac")
	mp4calb  = itunes("alb")
	mp4cART  = itunes("ART")
	mp4cgrp  = itunes("grp")
	mp4cgen  = itunes("gen")
	mp4cnam  = itunes("nam")
	mp4cwrt  = itunes("wrt")
	mp4ccmt  = itunes("cmt")
	mp4cday  = itunes("day")
	mp4disk  = fourcc("disk")
	mp4esds  = fourcc("esds")
	mp4ftyp  = fourcc("ftyp")
	mp4gnre  = fourcc("gnre")
	mp4hdlr  = fourcc("hdlr")
	mp4ilst  = fourcc("ilst")
	mp4mdat  = fourcc("mdat")
	mp4mdia  = fourcc("mdia")
	mp4mdir  = fourcc("mdir")
	mp4meta  = fourcc("meta")
	mp4minf  = fourcc("minf")
	mp4moov  = fourcc("moov")
	mp4mp4a  = fourcc("mp4a")
	mp4soun  = fourcc("soun")
	mp4stbl  = fourcc("stbl")
	mp4stsd  = fourcc("stsd")
	mp4stts  = fourcc("stts")
	mp4trak  = fourcc("trak")
	mp4tref  = fourcc("tref")
	mp4trkn  = fourcc("trkn")
	mp4udta  = fourcc("udta")
	mp4extra = fourcc("----")
)

const (
	codecAAC   = "aac"
	codecAACHE = "aac-he"
	codecALAC  = "alac"
)

type mp4Reader struct {
	r        *os.File
	err      error // the C code's errno
	m        *Metadata
	t        *tags
	samples  uint64
	filesize int64 // sum of the mdat contents
}

func (p *mp4Reader) pos() int64 {
	n, _ := p.r.Seek(0, io.SeekCurrent)
	return n
}

func (p *mp4Reader) seek(off int64, whence int) {
	if _, err := p.r.Seek(off, whence); err != nil && p.err == nil {
		p.err = err
	}
}

func (p *mp4Reader) read(b []byte) int {
	n, _ := io.ReadFull(p.r, b)
	return n
}

// u32 is read_uint32be (a short read gives 0; callers start from 0).
func (p *mp4Reader) u32() uint32 {
	var b [4]byte
	if p.read(b[:]) < 4 {
		return 0
	}
	return be32(b[:])
}

// atom is read_mp4_atom: the content size, the type and what is left of the
// parent after it.
func (p *mp4Reader) atom(sizeLeft uint32) (size, typ, left uint32) {
	header := uint32(8)
	size = p.u32()
	typ = p.u32()
	if size == 1 {
		high := p.u32()
		size = p.u32()
		header = 16
		if high != 0 {
			p.err = errors.New("atom over 4 GB")
			return 0, 0, 0
		}
	}
	if size == 0 || size > sizeLeft {
		size = sizeLeft
	}
	if size < header {
		return 0, 0, 0
	}
	return size - header, typ, sizeLeft - size
}

// tag is read_mp4_tag: skip the 16-byte data header, read up to bufLeft
// bytes of the value, skip the rest.
func (p *mp4Reader) tag(sizeLeft, bufLeft uint32) []byte {
	var out []byte
	rd := 0
	if sizeLeft >= 16 {
		p.seek(16, io.SeekCurrent)
		sizeLeft -= 16
		req := min(sizeLeft, bufLeft)
		b := make([]byte, req)
		rd = p.read(b)
		if uint32(rd) == req {
			out = b
		}
	}
	if sizeLeft > uint32(rd) {
		p.seek(int64(sizeLeft)-int64(rd), io.SeekCurrent)
	}
	return out
}

// tagString is read_mp4_tag_string into field f; it returns the buffer
// bytes used. An atom with no data clears the field.
func (p *mp4Reader) tagString(size uint32, f *string) int {
	var bl uint32
	if p.t.remaining > 0 {
		bl = uint32(p.t.remaining - 1)
	}
	b := p.tag(size, bl)
	if len(b) == 0 {
		*f = ""
		delete(p.t.set, f)
		return 0
	}
	if p.t.set[f] {
		return 0
	}
	s := string(b)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	length := min(len(s)+1, maxItemSize)
	*f = s[:length-1]
	p.t.set[f] = true
	p.t.remaining -= length
	return length
}

// iFromN is read_mp4_tag_i_from_n (trkn, disk).
func (p *mp4Reader) iFromN(size uint32, i *int) {
	*i = 0
	b := p.tag(size, 6)
	if len(b) != 6 {
		return
	}
	*i = int(binary.BigEndian.Uint16(b[2:]))
	if n := int(binary.BigEndian.Uint16(b[4:])); n > 0 {
		if l := len(fmt.Sprintf("%d/%d", *i, n)) + 1; l <= p.t.remaining {
			p.t.remaining -= l
		}
	}
}

func (p *mp4Reader) tags(sizeLeft uint32) {
	m := p.m
	cwrt := false
	var scratch string
	for {
		var size, typ uint32
		size, typ, sizeLeft = p.atom(sizeLeft)
		end := p.pos() + int64(size)
		switch typ {
		case mp4cnam:
			p.tagString(size, &m.Title)
		case mp4cART:
			p.tagString(size, &m.Artist)
		case mp4aART:
			p.tagString(size, &m.AlbumArtist)
		case mp4cgrp:
			p.tagString(size, &m.Grouping)
		case mp4calb:
			p.tagString(size, &m.Album)
		case mp4cwrt:
			p.tagString(size, &m.Composer)
			cwrt = false // sic: upstream never sets it
		case mp4ccmt:
			p.tagString(size, &m.Comment)
		case mp4cday:
			p.tagString(size, &p.t.yearStr)
			m.Year = 0
			if p.t.set[&p.t.yearStr] {
				if m.Year = atoi(p.t.yearStr); m.Year < 1900 {
					m.Year = 0
				}
			}
		case mp4gnre:
			m.Genre = ""
			delete(p.t.set, &m.Genre)
			if b := p.tag(size, 2); len(b) == 2 {
				if g, ok := numGenre(int(binary.BigEndian.Uint16(b)) - 1); ok {
					m.Genre = g
					p.t.set[&m.Genre] = true
				}
			}
		case mp4cgen:
			p.tagString(size, &m.Genre)
		case mp4disk:
			p.iFromN(size, &m.DiscNumber)
		case mp4trkn:
			p.iFromN(size, &m.TrackNumber)
		case mp4extra:
			sub := p.u32() // "mean"
			size -= sub
			p.seek(int64(sub)-4, io.SeekCurrent)
			sub = p.u32() // "name"
			size -= sub
			p.seek(8, io.SeekCurrent)
			sub -= 12
			var name []byte
			if sub > tagNameLen-1 {
				name = make([]byte, tagNameLen-1)
				rd := p.read(name)
				p.seek(int64(sub)-(tagNameLen-1), io.SeekCurrent)
				if rd != tagNameLen-1 {
					name = nil
				}
			} else {
				name = make([]byte, sub)
				if p.read(name) != int(sub) {
					name = nil
				}
			}
			tn := string(name)
			if i := strings.IndexByte(tn, 0); i >= 0 {
				tn = tn[:i]
			}
			switch strings.ToLower(tn) {
			case "composer":
				if !cwrt {
					p.tagString(size, &m.Composer)
				}
			case "itunsmpb":
				p.tag(size, 0) // gapless info, separate buffer
			case "musicbrainz track id":
				p.tagString(size, &m.MBTrackID)
			case "album artist":
				p.tagString(size, &m.AlbumArtist)
			default:
				// Read into the buffer for replaygain, then given back.
				scratch = ""
				delete(p.t.set, &scratch)
				p.t.remaining += p.tagString(size, &scratch)
			}
		}
		p.seek(end, io.SeekStart)
		if sizeLeft == 0 || p.err != nil {
			break
		}
	}
}

// length is read_mp4_length.
func (p *mp4Reader) length(size *uint32) uint32 {
	var l uint32
	var c [1]byte
	for bytes := 1; ; bytes++ {
		c[0] = 0
		p.read(c[:])
		*size--
		l = l<<7 | uint32(c[0]&0x7f)
		if !(c[0]&0x80 != 0 && bytes < 4 && *size > 0) {
			break
		}
	}
	return l
}

// esds is read_mp4_esds; it reports whether SBR (HE-AAC) is used.
func (p *mp4Reader) esds(size *uint32) bool {
	var buf [8]byte
	sbr, signalled := false, false
	p.seek(4, io.SeekCurrent)
	p.read(buf[:1])
	*size -= 5
	if buf[0] == 3 {
		if p.length(size) < 20 {
			return false
		}
		p.seek(3, io.SeekCurrent)
		*size -= 3
	} else {
		p.seek(2, io.SeekCurrent)
		*size -= 2
	}
	p.read(buf[:1])
	*size--
	if buf[0] != 4 || p.length(size) < 13 {
		return false
	}
	p.seek(13, io.SeekCurrent)
	p.read(buf[:1])
	*size -= 14
	if buf[0] != 5 {
		return false
	}
	rates := []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000}
	length := min(p.length(size), *size, uint32(len(buf)))
	buf = [8]byte{}
	p.read(buf[:length])
	*size -= length
	bits := be32(buf[:])
	typ := bits >> 27
	index := (bits >> 23) & 0xf
	if int(index) < len(rates) {
		p.m.Frequency = rates[index]
	}
	if typ == 5 {
		old := index
		sbr = true
		index = (bits >> 15) & 0xf
		if index == 15 {
			p.m.Frequency = int((be32(buf[2:]) >> 7) & 0xffffff)
		} else if int(index) < len(rates) {
			p.m.Frequency = rates[index]
		}
		if old == index {
			p.m.Frequency *= 2
		}
	} else if length >= 4 && (bits>>5)&0x7ff == 0x2b7 {
		typ = bits & 0x1f
		bits = be32(buf[4:])
		if typ == 5 {
			sbr = bits>>31 != 0
			signalled = true
			if sbr {
				old := index
				index = (bits >> 27) & 0xf
				if index == 15 {
					p.m.Frequency = int((bits >> 3) & 0xffffff)
				} else if int(index) < len(rates) {
					p.m.Frequency = rates[index]
				}
				if old == index {
					p.m.Frequency *= 2
				}
			}
		}
	}
	// CODEC_AAC_SBR_DEC is defined for this target: implicit signalling.
	if !sbr && !signalled && p.m.Frequency <= 24000 {
		p.m.Frequency *= 2
		sbr = true
	}
	return sbr
}

func (p *mp4Reader) container(sizeLeft uint32) bool {
	rc := true
	done := false
	var handler uint32
	for {
		var size, typ uint32
		size, typ, sizeLeft = p.atom(sizeLeft)
		end := p.pos() + int64(size)
		switch typ {
		case mp4ftyp:
			var b [4]byte
			p.read(b[:])
		case mp4meta:
			var firstType uint32
			if size >= 8 {
				p.u32()
				firstType = p.u32()
				p.seek(-8, io.SeekCurrent)
			}
			if firstType != mp4hdlr {
				p.seek(4, io.SeekCurrent)
				size -= 4
			}
			rc = p.container(size)
		case mp4moov, mp4udta, mp4mdia, mp4stbl, mp4tref, mp4trak:
			rc = p.container(size)
		case mp4ilst:
			if handler == mp4mdir && size > 8 {
				p.tags(size)
				rc = true
			}
		case mp4minf:
			if handler == mp4soun {
				rc = p.container(size)
			}
		case mp4stsd:
			p.seek(8, io.SeekCurrent)
			rc = p.container(size - 8)
		case mp4hdlr:
			p.seek(8, io.SeekCurrent)
			handler = p.u32()
		case mp4stts:
			p.seek(4, io.SeekCurrent)
			entries := p.u32()
			p.samples = 0
			if size < 8 {
				entries = 0
			} else if entries > (size-8)/8 {
				entries = (size - 8) / 8
			}
			for range entries {
				n, l := p.u32(), p.u32()
				if p.m.Codec == codecAACHE && l <= 1024 {
					l *= 2
				}
				p.samples += uint64(n) * uint64(l)
			}
		case mp4mp4a:
			p.seek(28, io.SeekCurrent)
			_, sub, _ := p.atom(size)
			size -= 36
			if sub == mp4esds {
				if p.esds(&size) {
					p.m.Codec = codecAACHE
				} else {
					p.m.Codec = codecAAC
				}
			}
		case mp4alac:
			p.seek(28, io.SeekCurrent)
			if _, sub, _ := p.atom(size); sub == mp4alac {
				p.seek(24, io.SeekCurrent)
				p.m.Frequency = int(p.u32())
				p.m.Codec = codecALAC
			}
		case mp4mdat:
			if size > 0 {
				p.filesize += int64(size)
				done = p.samples > 0
			}
		}
		// tkhd, chap, chpl and covr only matter for chapters and art.
		if !done {
			p.seek(end, io.SeekStart)
		}
		if !(rc && sizeLeft > 0 && p.err == nil && !done) {
			break
		}
	}
	return rc
}

func readMP4(r *os.File, size int64, m *Metadata, t *tags) error {
	if size > 1<<32-1 {
		return errors.New("file over 4 GB")
	}
	p := &mp4Reader{r: r, m: m, t: t}
	if !p.container(uint32(size)) || p.err != nil || p.samples == 0 || m.Frequency <= 0 || p.filesize <= 0 {
		return errors.New("MP4 metadata error")
	}
	if m.Codec == "" {
		return errors.New("not an AAC or ALAC file")
	}
	m.Length = int(int64(p.samples) * 1000 / int64(m.Frequency))
	if m.Length <= 0 {
		return errors.New("invalid length")
	}
	m.Bitrate = int(p.filesize * 8 / int64(m.Length))
	return nil
}
