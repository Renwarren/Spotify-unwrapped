package gen

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"
	"time"
)

type Format string

const (
	FormatBinary Format = "bin"
	FormatJSONL  Format = "jsonl"
)

type artistRecord struct {
	ID         uint32 `json:"id"`
	Name       string `json:"name"`
	Group      string `json:"group"`
	FirstTrack uint32 `json:"firstTrack"`
	Tracks     int    `json:"tracks"`
}

// playRecord reuses the field names of the real streaming-history export, plus
// the user, so downstream code can treat real and synthetic plays alike.
type playRecord struct {
	User     uint32 `json:"user"`
	EndTime  string `json:"endTime"`
	Artist   string `json:"artistName"`
	Track    string `json:"trackName"`
	MsPlayed uint32 `json:"msPlayed"`
}

// Write creates users.jsonl, artists.jsonl and plays.<format> in dir and
// returns the number of plays written.
func (d *Dataset) Write(dir string, format Format) (int, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	if err := writeFile(filepath.Join(dir, "users.jsonl"), func(w io.Writer) error {
		return writeJSONL(w, slicesSeq(d.users))
	}); err != nil {
		return 0, err
	}
	if err := writeFile(filepath.Join(dir, "artists.jsonl"), func(w io.Writer) error {
		return writeJSONL(w, d.artistRecords())
	}); err != nil {
		return 0, err
	}

	count := 0
	counted := func(yield func(Event) bool) {
		for e := range d.Events() {
			count++
			if !yield(e) {
				return
			}
		}
	}
	var err error
	switch format {
	case FormatBinary:
		err = writeFile(filepath.Join(dir, "plays.bin"), func(w io.Writer) error {
			return writeEvents(w, counted)
		})
	case FormatJSONL:
		err = writeFile(filepath.Join(dir, "plays.jsonl"), func(w io.Writer) error {
			return writeJSONL(w, d.playRecords(counted))
		})
	default:
		err = fmt.Errorf("unknown format %q", format)
	}
	return count, err
}

func (d *Dataset) artistRecords() iter.Seq[artistRecord] {
	return func(yield func(artistRecord) bool) {
		w := d.world
		for a := range uint32(w.artists) {
			rec := artistRecord{
				ID:         a,
				Name:       w.ArtistName(a),
				Group:      groups[w.artistGroup[a]].name,
				FirstTrack: w.trackStart[a],
				Tracks:     w.trackCount(a),
			}
			if !yield(rec) {
				return
			}
		}
	}
}

func (d *Dataset) playRecords(events iter.Seq[Event]) iter.Seq[playRecord] {
	return func(yield func(playRecord) bool) {
		for e := range events {
			rec := playRecord{
				User:     e.User,
				EndTime:  time.Unix(int64(e.Time), 0).UTC().Format("2006-01-02 15:04"),
				Artist:   d.world.ArtistName(e.Artist),
				Track:    d.world.TrackName(e.Track),
				MsPlayed: e.MsPlayed,
			}
			if !yield(rec) {
				return
			}
		}
	}
}

func writeJSONL[T any](w io.Writer, records iter.Seq[T]) error {
	bw := bufio.NewWriter(w)
	for rec := range records {
		b, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		// bufio keeps the first write error and returns it from Flush.
		bw.Write(b)
		bw.WriteByte('\n')
	}
	return bw.Flush()
}

func writeFile(path string, fill func(io.Writer) error) (err error) {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	return fill(f)
}

func slicesSeq[T any](s []T) iter.Seq[T] {
	return func(yield func(T) bool) {
		for _, v := range s {
			if !yield(v) {
				return
			}
		}
	}
}
