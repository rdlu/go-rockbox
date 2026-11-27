package tagcache

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
)

// UniqueRef selects what the idx_id of unique tag entries refers to.
type UniqueRef int

const (
	// RefNone writes -1, as upstream Rockbox does.
	RefNone UniqueRef = iota
	// RefFirstTrack writes the index of the first track carrying the value,
	// which lets tagnavi resolve per-track numeric tags (such as year) at
	// album or artist level. Some forks build databases this way.
	RefFirstTrack
)

// EncodeOptions control [Encode].
type EncodeOptions struct {
	ByteOrder binary.ByteOrder // default little-endian
	UniqueRef UniqueRef
}

// DetectUniqueRef guesses which [UniqueRef] convention a database was built
// with from one of its unique tag files (album is a good choice). It reports
// RefNone when unsure.
func DetectUniqueRef(tf *TagFile) UniqueRef {
	album := tf
	if album == nil {
		return RefNone
	}
	for _, e := range album.Entries {
		if e.IdxID >= 0 {
			return RefFirstTrack
		}
	}
	return RefNone
}

// Encode builds the database files for db: a map from file name
// (database_idx.tcd, database_<N>.tcd) to content.
//
// Deleted entries are dropped, the way a fresh "Initialize Now" would. String
// tags are written as given except that empty values become [Untagged]; call
// [Entry.Normalize] first to apply the rest of Rockbox's rules. The header's
// Serial and CommitID are kept and Dirty is cleared.
func Encode(db *Database, o EncodeOptions) (map[string][]byte, error) {
	order := o.ByteOrder
	if order == nil {
		order = binary.LittleEndian
	}
	entries := db.Live()
	for i := range entries {
		e := &entries[i]
		if e.Filename == "" {
			return nil, fmt.Errorf("tagcache: entry %d has no filename", i)
		}
		for _, t := range StringTags {
			s := e.String(t)
			if len(s) > MaxTagLen {
				return nil, fmt.Errorf("tagcache: entry %d %s is longer than %d bytes", i, t, MaxTagLen)
			}
			if s == "" {
				e.SetString(t, Untagged)
			}
		}
	}

	out := map[string][]byte{}
	seeks := make([][TagCount]int32, len(entries))
	var dataSize int32
	for _, t := range StringTags {
		var b []byte
		var count int
		if t.Sorted() {
			b, count = encodeSorted(entries, t, seeks, order, o.UniqueRef)
		} else {
			b, count = encodeUnsorted(entries, t, seeks, order)
		}
		putHeader(b, order, int32(len(b)-headerSize), int32(count))
		out[TagFileName(t)] = b
		if t != TagFilename {
			dataSize += int32(len(b) - headerSize)
		}
	}

	n := len(entries)
	master := make([]byte, masterHeaderSize+n*indexEntrySize)
	putHeader(master, order, int32(masterHeaderSize+n*indexEntrySize)+dataSize, int32(n))
	order.PutUint32(master[12:], uint32(db.Header.Serial))
	order.PutUint32(master[16:], uint32(db.Header.CommitID))
	order.PutUint32(master[20:], 0)
	for i := range entries {
		rec := master[masterHeaderSize+i*indexEntrySize:]
		for t := Tag(0); t < TagCount; t++ {
			v := seeks[i][t]
			if t.Numeric() {
				v = entries[i].Numeric(t)
			}
			order.PutUint32(rec[int(t)*4:], uint32(v))
		}
		order.PutUint32(rec[TagCount*4:], uint32(entries[i].Flags&^(FlagDeleted|FlagDirCache)))
	}
	out[MasterFile] = master
	return out, nil
}

func putHeader(b []byte, order binary.ByteOrder, dataSize, count int32) {
	order.PutUint32(b[0:], Magic)
	order.PutUint32(b[4:], uint32(dataSize))
	order.PutUint32(b[8:], uint32(count))
}

// encodeUnsorted writes entries in index order, unpadded (the filename file).
func encodeUnsorted(entries []Entry, t Tag, seeks [][TagCount]int32, order binary.ByteOrder) ([]byte, int) {
	b := make([]byte, headerSize)
	for i := range entries {
		s := entries[i].String(t)
		seeks[i][t] = int32(len(b))
		b = appendEntry(b, order, int32(len(s)+1), int32(i), s, false)
	}
	return b, len(entries)
}

type sortItem struct {
	value   string
	idxID   int32
	members []int // entry indexes that point here
}

// encodeSorted writes a sorted (and, for unique tags, de-duplicated) tag file.
func encodeSorted(entries []Entry, t Tag, seeks [][TagCount]int32, order binary.ByteOrder, ref UniqueRef) ([]byte, int) {
	var items []*sortItem
	if t.Unique() {
		byKey := map[string]*sortItem{}
		for i := range entries {
			s := entries[i].String(t)
			k := foldASCII(s)
			if it, ok := byKey[k]; ok {
				it.members = append(it.members, i)
				continue
			}
			id := int32(-1)
			if ref == RefFirstTrack {
				id = int32(i)
			}
			it := &sortItem{value: s, idxID: id, members: []int{i}}
			byKey[k] = it
			items = append(items, it)
		}
	} else {
		for i := range entries {
			items = append(items, &sortItem{value: entries[i].String(t), idxID: int32(i), members: []int{i}})
		}
	}
	sort.SliceStable(items, func(a, b int) bool { return compareTags(items[a].value, items[b].value) < 0 })

	b := make([]byte, headerSize)
	for _, it := range items {
		off := int32(len(b))
		for _, m := range it.members {
			seeks[m][t] = off
		}
		l := len(it.value) + 1
		if r := (l + tagEntryHeader) % 8; r != 0 {
			l += 8 - r
		}
		b = appendEntry(b, order, int32(l), it.idxID, it.value, true)
	}
	return b, len(items)
}

func appendEntry(b []byte, order binary.ByteOrder, length, idxID int32, s string, pad bool) []byte {
	var h [tagEntryHeader]byte
	order.PutUint32(h[0:], uint32(length))
	order.PutUint32(h[4:], uint32(idxID))
	b = append(b, h[:]...)
	b = append(b, s...)
	b = append(b, 0)
	if pad {
		b = append(b, bytes.Repeat([]byte{'X'}, int(length)-len(s)-1)...)
	}
	return b
}

// compareTags is Rockbox's sort order: <Untagged> first, then
// strncasecmp (ASCII case folding, unsigned bytes).
func compareTags(a, b string) int {
	ua, ub := a == Untagged, b == Untagged
	switch {
	case ua && ub:
		return 0
	case ua:
		return -1
	case ub:
		return 1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		ca, cb := lowerASCII(a[i]), lowerASCII(b[i])
		if ca != cb {
			return int(ca) - int(cb)
		}
	}
	return len(a) - len(b)
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

func foldASCII(s string) string {
	b := []byte(s)
	for i := range b {
		b[i] = lowerASCII(b[i])
	}
	return string(b)
}
