package metadata_test

import (
	"errors"
	"fmt"
	"log"

	"github.com/rdlu/go-rockbox/metadata"
)

func ExampleRead() {
	m, err := metadata.Read("../testdata/tree/Music/Artist A/2020 - First/02. Two.opus")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%s - %s, track %d, %d ms, %d kbit/s, %s\n",
		m.Artist, m.Title, m.TrackNumber, m.Length, m.Bitrate, m.Codec)
	// Output:
	// Artist A / Guest - Two, track 2, 2006 ms, 29 kbit/s, opus
}

// Files Rockbox would index but this package cannot parse return
// ErrUnsupported; anything else returns ErrNotAudio.
func ExampleRead_errors() {
	_, err := metadata.Read("cover.jpg")
	fmt.Println(errors.Is(err, metadata.ErrNotAudio))
	fmt.Println(metadata.Recognised("song.wv"), metadata.Recognised("cover.jpg"))
	// Output:
	// true
	// true false
}
