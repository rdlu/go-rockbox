// Package tagcache reads and writes the Rockbox database (the "tagcache"):
// the database_idx.tcd master index and the database_<N>.tcd tag files
// that Rockbox keeps in its .rockbox directory.
//
// # On-disk format
//
// Every file starts with a 12-byte header: magic (0x54434810), data size and
// entry count. Files are written in the device's native byte order; Rockbox
// accepts either order on read, and so does this package.
//
// database_idx.tcd adds serial, commit id and dirty flag to the header (24
// bytes in total), then holds one fixed-size record per track: 23 int32
// fields, one per [Tag], followed by an int32 flag word. Numeric tags hold
// their value directly. String tags hold the byte offset of an entry in the
// tag's own file, database_<tag>.tcd.
//
// A tag file entry is: int32 length (including the NUL terminator and any
// padding), int32 idx_id, then the string. Sorted tag files (everything but
// filenames) are ordered case-insensitively with "<Untagged>" first, and
// their entries are padded with 'X' to a multiple of 8 bytes. Unique tag
// files (artist, album, genre, composer, comment, album artist, grouping,
// canonical artist) store each value once, merged case-insensitively.
//
// The idx_id of a unique tag entry is -1 in upstream Rockbox. Some forks
// store the index of the first track that carries the value instead; see
// [UniqueRef].
//
// The format is defined by apps/tagcache.c in the Rockbox source tree. This
// package is a clean reimplementation, tested against the database tool that
// Rockbox builds from that same file (tools/database).
package tagcache
