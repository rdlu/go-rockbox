package tagcache

import (
	"strconv"
	"time"
)

// Entry is one track in the database.
type Entry struct {
	Filename        string `json:"filename"`
	Title           string `json:"title"`
	Artist          string `json:"artist"`
	Album           string `json:"album"`
	AlbumArtist     string `json:"albumartist"`
	Genre           string `json:"genre"`
	Composer        string `json:"composer"`
	Comment         string `json:"comment"`
	Grouping        string `json:"grouping"`
	CanonicalArtist string `json:"canonicalartist"`

	Year        int32 `json:"year"`
	DiscNumber  int32 `json:"discnumber"`
	TrackNumber int32 `json:"tracknumber"` // -1 when the file has none
	Bitrate     int32 `json:"bitrate"`     // kbit/s
	Length      int32 `json:"length"`      // milliseconds

	// Runtime statistics, collected when "Gather Runtime Data" is on.
	PlayCount   int32 `json:"playcount"`
	Rating      int32 `json:"rating"`
	PlayTime    int32 `json:"playtime"`   // total milliseconds played
	LastPlayed  int32 `json:"lastplayed"` // play-order serial, not a time
	CommitID    int32 `json:"commitid"`
	LastElapsed int32 `json:"lastelapsed"`
	LastOffset  int32 `json:"lastoffset"`

	MTime uint32 `json:"mtime"` // file modification time, Unix seconds
	Flags Flag   `json:"flags"`
}

// Deleted reports whether the entry is marked as removed.
func (e *Entry) Deleted() bool { return e.Flags&FlagDeleted != 0 }

// ModTime returns MTime as a time.Time.
func (e *Entry) ModTime() time.Time { return time.Unix(int64(e.MTime), 0) }

// String returns the value of a string tag. Numeric tags are formatted.
func (e *Entry) String(t Tag) string {
	if p := e.str(t); p != nil {
		return *p
	}
	if t == TagMTime {
		return strconv.FormatUint(uint64(e.MTime), 10)
	}
	if p := e.num(t); p != nil {
		return strconv.Itoa(int(*p))
	}
	return ""
}

// Numeric returns the raw 32-bit value of a numeric tag.
func (e *Entry) Numeric(t Tag) int32 {
	if t == TagMTime {
		return int32(e.MTime)
	}
	if p := e.num(t); p != nil {
		return *p
	}
	return 0
}

// SetString sets a string tag; it is a no-op for numeric tags.
func (e *Entry) SetString(t Tag, v string) {
	if p := e.str(t); p != nil {
		*p = v
	}
}

// SetNumeric sets a numeric tag; it is a no-op for string tags.
func (e *Entry) SetNumeric(t Tag, v int32) {
	if t == TagMTime {
		e.MTime = uint32(v)
		return
	}
	if p := e.num(t); p != nil {
		*p = v
	}
}

func (e *Entry) str(t Tag) *string {
	switch t {
	case TagArtist:
		return &e.Artist
	case TagAlbum:
		return &e.Album
	case TagGenre:
		return &e.Genre
	case TagTitle:
		return &e.Title
	case TagFilename:
		return &e.Filename
	case TagComposer:
		return &e.Composer
	case TagComment:
		return &e.Comment
	case TagAlbumArtist:
		return &e.AlbumArtist
	case TagGrouping:
		return &e.Grouping
	case TagCanonicalArtist:
		return &e.CanonicalArtist
	}
	return nil
}

func (e *Entry) num(t Tag) *int32 {
	switch t {
	case TagYear:
		return &e.Year
	case TagDiscNumber:
		return &e.DiscNumber
	case TagTrackNumber:
		return &e.TrackNumber
	case TagBitrate:
		return &e.Bitrate
	case TagLength:
		return &e.Length
	case TagPlayCount:
		return &e.PlayCount
	case TagRating:
		return &e.Rating
	case TagPlayTime:
		return &e.PlayTime
	case TagLastPlayed:
		return &e.LastPlayed
	case TagCommitID:
		return &e.CommitID
	case TagLastElapsed:
		return &e.LastElapsed
	case TagLastOffset:
		return &e.LastOffset
	}
	return nil
}

// Normalize applies the rules Rockbox uses when it adds a file
// (add_tagcache in apps/tagcache.c):
//   - empty string tags become [Untagged];
//   - an empty grouping falls back to the title;
//   - an empty canonical artist falls back to the artist, else the album artist;
//   - a zero or negative track number becomes -1;
//   - strings longer than [MaxTagLen] bytes are truncated.
//
// Call it on entries built from your own metadata before encoding.
func (e *Entry) Normalize() {
	if e.Grouping == "" {
		e.Grouping = e.Title
	}
	if e.CanonicalArtist == "" {
		if e.Artist != "" {
			e.CanonicalArtist = e.Artist
		} else {
			e.CanonicalArtist = e.AlbumArtist
		}
	}
	if e.TrackNumber <= 0 {
		e.TrackNumber = -1
	}
	for _, t := range StringTags {
		p := e.str(t)
		if len(*p) > MaxTagLen {
			*p = (*p)[:MaxTagLen]
		}
		if *p == "" && t != TagFilename {
			*p = Untagged
		}
	}
}
