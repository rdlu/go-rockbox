package tagcache

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// File names inside the .rockbox directory.
const (
	MasterFile    = "database_idx.tcd"
	ChangelogFile = "database_changelog.txt"
)

// TagFileName returns "database_<tag>.tcd".
func TagFileName(t Tag) string { return fmt.Sprintf("database_%d.tcd", int(t)) }

const (
	headerSize       = 12
	masterHeaderSize = 24
	indexEntrySize   = (TagCount + 1) * 4
	tagEntryHeader   = 8
)

// ErrBadMagic means a file is not a tagcache file of the supported version.
var ErrBadMagic = errors.New("tagcache: bad magic (not a database file, or an unsupported version)")

// Header is the master index header.
type Header struct {
	DataSize   int32 `json:"datasize"`
	EntryCount int32 `json:"entry_count"`
	Serial     int32 `json:"serial"`   // play-order counter used by LastPlayed
	CommitID   int32 `json:"commitid"` // number of commits so far
	Dirty      bool  `json:"dirty"`    // a commit did not finish
}

// Database is a decoded tagcache.
type Database struct {
	Header    Header           `json:"header"`
	ByteOrder binary.ByteOrder `json:"-"`
	// Entries in master index order, including deleted ones.
	Entries []Entry `json:"entries"`
}

// Live returns the entries that are not deleted.
func (db *Database) Live() []Entry {
	out := make([]Entry, 0, len(db.Entries))
	for _, e := range db.Entries {
		if !e.Deleted() {
			out = append(out, e)
		}
	}
	return out
}

// TagFileEntry is one record of a database_<N>.tcd file.
type TagFileEntry struct {
	Offset int32  `json:"offset"` // byte offset in the file (what the index stores)
	Length int32  `json:"length"` // stored length including NUL and padding
	IdxID  int32  `json:"idx_id"`
	Value  string `json:"value"`
}

// TagFile is a decoded database_<N>.tcd file.
type TagFile struct {
	Tag      Tag            `json:"tag"`
	DataSize int32          `json:"datasize"`
	Entries  []TagFileEntry `json:"entries"`
}

// ReadDir decodes the database in dir (normally <player>/.rockbox).
func ReadDir(dir string) (*Database, error) { return ReadFS(os.DirFS(dir)) }

// ReadFS decodes the database whose files are at the root of fsys.
func ReadFS(fsys fs.FS) (*Database, error) {
	raw, err := fs.ReadFile(fsys, MasterFile)
	if err != nil {
		return nil, err
	}
	order, err := detectOrder(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", MasterFile, err)
	}
	if len(raw) < masterHeaderSize {
		return nil, fmt.Errorf("%s: truncated header", MasterFile)
	}
	u := func(off int) int32 { return int32(order.Uint32(raw[off:])) }
	db := &Database{ByteOrder: order, Header: Header{
		DataSize: u(4), EntryCount: u(8), Serial: u(12), CommitID: u(16), Dirty: u(20) != 0,
	}}
	n := int(db.Header.EntryCount)
	if n < 0 || masterHeaderSize+n*indexEntrySize > len(raw) {
		return nil, fmt.Errorf("%s: %d entries do not fit in %d bytes", MasterFile, n, len(raw))
	}

	files := map[Tag][]byte{}
	tagFile := func(t Tag) ([]byte, error) {
		if b, ok := files[t]; ok {
			return b, nil
		}
		b, err := fs.ReadFile(fsys, TagFileName(t))
		if err != nil {
			return nil, err
		}
		if len(b) < headerSize || order.Uint32(b) != Magic {
			return nil, fmt.Errorf("%s: %w", TagFileName(t), ErrBadMagic)
		}
		files[t] = b
		return b, nil
	}

	db.Entries = make([]Entry, n)
	for i := range n {
		rec := raw[masterHeaderSize+i*indexEntrySize:]
		e := &db.Entries[i]
		e.Flags = Flag(order.Uint32(rec[TagCount*4:]))
		for t := Tag(0); t < TagCount; t++ {
			v := int32(order.Uint32(rec[int(t)*4:]))
			if t.Numeric() {
				e.SetNumeric(t, v)
				continue
			}
			b, err := tagFile(t)
			if err != nil {
				return nil, err
			}
			s, err := readString(b, v, order)
			if err != nil {
				if e.Deleted() {
					continue // stale pointers in deleted entries are harmless
				}
				return nil, fmt.Errorf("entry %d %s: %w", i, t, err)
			}
			e.SetString(t, s)
		}
	}
	return db, nil
}

func detectOrder(b []byte) (binary.ByteOrder, error) {
	if len(b) < 4 {
		return nil, ErrBadMagic
	}
	switch {
	case binary.LittleEndian.Uint32(b) == Magic:
		return binary.LittleEndian, nil
	case binary.BigEndian.Uint32(b) == Magic:
		return binary.BigEndian, nil
	}
	return nil, ErrBadMagic
}

func readString(b []byte, off int32, order binary.ByteOrder) (string, error) {
	if off < headerSize || int(off)+tagEntryHeader > len(b) {
		return "", fmt.Errorf("offset %d out of range", off)
	}
	l := int(int32(order.Uint32(b[off:])))
	start := int(off) + tagEntryHeader
	if l <= 0 || l > MaxTagLen+tagEntryHeader+1 || start+l > len(b) {
		return "", fmt.Errorf("bad length %d at offset %d", l, off)
	}
	data := b[start : start+l]
	if i := bytes.IndexByte(data, 0); i >= 0 {
		data = data[:i]
	}
	return string(data), nil
}

// ReadTagFile decodes one database_<N>.tcd file from fsys, entry by entry.
// It is mostly useful for inspecting and verifying databases.
func ReadTagFile(fsys fs.FS, t Tag) (*TagFile, error) {
	if t.Numeric() || t < 0 || t >= TagCount {
		return nil, fmt.Errorf("tagcache: %s has no tag file", t)
	}
	b, err := fs.ReadFile(fsys, TagFileName(t))
	if err != nil {
		return nil, err
	}
	order, err := detectOrder(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", TagFileName(t), err)
	}
	if len(b) < headerSize {
		return nil, fmt.Errorf("%s: truncated", TagFileName(t))
	}
	tf := &TagFile{Tag: t, DataSize: int32(order.Uint32(b[4:]))}
	count := int(int32(order.Uint32(b[8:])))
	off := headerSize
	for i := 0; i < count; i++ {
		if off+tagEntryHeader > len(b) {
			return nil, fmt.Errorf("%s: entry %d past end of file", TagFileName(t), i)
		}
		l := int(int32(order.Uint32(b[off:])))
		s, err := readString(b, int32(off), order)
		if err != nil {
			return nil, fmt.Errorf("%s: entry %d: %w", TagFileName(t), i, err)
		}
		tf.Entries = append(tf.Entries, TagFileEntry{
			Offset: int32(off), Length: int32(l),
			IdxID: int32(order.Uint32(b[off+4:])), Value: s,
		})
		off += tagEntryHeader + l
	}
	return tf, nil
}
