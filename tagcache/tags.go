package tagcache

import "fmt"

// Magic identifies tagcache files of the supported format version.
const Magic uint32 = 0x54434810

// Untagged is the value Rockbox stores for empty string tags.
const Untagged = "<Untagged>"

// MaxTagLen is the longest string Rockbox stores (2 × MAX_PATH); longer
// values are truncated.
const MaxTagLen = 520

// Tag identifies a field of a database entry. The numbering matches
// enum tag_type in apps/tagcache.h and the N in database_<N>.tcd.
type Tag int

// Tags, in on-disk order.
const (
	TagArtist Tag = iota
	TagAlbum
	TagGenre
	TagTitle
	TagFilename
	TagComposer
	TagComment
	TagAlbumArtist
	TagGrouping
	TagYear
	TagDiscNumber
	TagTrackNumber
	TagCanonicalArtist
	TagBitrate
	TagLength
	TagPlayCount
	TagRating
	TagPlayTime
	TagLastPlayed
	TagCommitID
	TagMTime
	TagLastElapsed
	TagLastOffset
)

// TagCount is the number of on-disk tags.
const TagCount = 23

var tagNames = [TagCount]string{
	"artist", "album", "genre", "title", "filename", "composer", "comment",
	"albumartist", "grouping", "year", "discnumber", "tracknumber",
	"canonicalartist", "bitrate", "length", "playcount", "rating",
	"playtime", "lastplayed", "commitid", "mtime", "lastelapsed", "lastoffset",
}

// String returns Rockbox's name for the tag (as used in tagnavi.config).
func (t Tag) String() string {
	if t >= 0 && t < TagCount {
		return tagNames[t]
	}
	return fmt.Sprintf("tag(%d)", int(t))
}

// ParseTag looks a tag up by its Rockbox name.
func ParseTag(name string) (Tag, error) {
	for i, n := range tagNames {
		if n == name {
			return Tag(i), nil
		}
	}
	return 0, fmt.Errorf("tagcache: unknown tag %q", name)
}

const (
	numericMask = 1<<TagYear | 1<<TagDiscNumber | 1<<TagTrackNumber |
		1<<TagLength | 1<<TagBitrate | 1<<TagPlayCount | 1<<TagRating |
		1<<TagPlayTime | 1<<TagLastPlayed | 1<<TagCommitID | 1<<TagMTime |
		1<<TagLastElapsed | 1<<TagLastOffset
	sortedMask = 1<<TagArtist | 1<<TagAlbum | 1<<TagGenre | 1<<TagComposer |
		1<<TagComment | 1<<TagAlbumArtist | 1<<TagGrouping | 1<<TagTitle |
		1<<TagCanonicalArtist
	uniqueMask = sortedMask &^ (1 << TagTitle)
)

// Numeric reports whether the tag's value is stored in the master index.
func (t Tag) Numeric() bool { return t >= 0 && t < TagCount && numericMask&(1<<t) != 0 }

// Sorted reports whether the tag's file is sorted (and padded).
func (t Tag) Sorted() bool { return t >= 0 && t < TagCount && sortedMask&(1<<t) != 0 }

// Unique reports whether each value is stored once in the tag's file.
func (t Tag) Unique() bool { return t >= 0 && t < TagCount && uniqueMask&(1<<t) != 0 }

// StringTags lists the tags that have their own database_<N>.tcd file, in the
// order Rockbox builds them.
var StringTags = []Tag{
	TagArtist, TagAlbum, TagGenre, TagTitle, TagFilename, TagComposer,
	TagComment, TagAlbumArtist, TagGrouping, TagCanonicalArtist,
}

// Flag holds the per-entry status bits.
type Flag uint32

// Entry flags (FLAG_* in apps/tagcache.c).
const (
	FlagDeleted     Flag = 0x0001 // entry removed from the database
	FlagDirCache    Flag = 0x0002 // filename is a dircache pointer (RAM only)
	FlagDirtyNum    Flag = 0x0004 // numeric data has been modified
	FlagTrkNumGen   Flag = 0x0008 // track number was generated
	FlagResurrected Flag = 0x0010 // statistics were restored from a deleted entry
)
