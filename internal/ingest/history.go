package ingest

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"time"

	"github.com/Renwarren/spotify-unwrapped/internal/model"
)

const historyGlob = "StreamingHistory_music_*.json"

// historyRecord mirrors the export so model.Play stays free of file-format tags.
type historyRecord struct {
	EndTime  exportTime `json:"endTime"`
	Artist   string     `json:"artistName"`
	Track    string     `json:"trackName"`
	MsPlayed int64      `json:"msPlayed"`
}

// exportTime parses the export's minute-precision UTC timestamps. A struct tag
// can't carry the layout because go vet rejects the space in it.
type exportTime time.Time

func (t *exportTime) UnmarshalText(b []byte) error {
	parsed, err := time.Parse("2006-01-02 15:04", string(b))
	if err != nil {
		return err
	}
	*t = exportTime(parsed)
	return nil
}

// Plays decodes a streaming-history file one record at a time, so memory stays
// flat however large the export is.
func Plays(r io.Reader) iter.Seq2[model.Play, error] {
	return func(yield func(model.Play, error) bool) {
		dec := jsontext.NewDecoder(r)
		if _, err := dec.ReadToken(); err != nil {
			yield(model.Play{}, fmt.Errorf("read array start: %w", err))
			return
		}
		for dec.PeekKind() != ']' {
			var rec historyRecord
			if err := json.UnmarshalDecode(dec, &rec); err != nil {
				yield(model.Play{}, fmt.Errorf("decode play: %w", err))
				return
			}
			play := model.Play{EndTime: time.Time(rec.EndTime), Artist: rec.Artist, Track: rec.Track, MsPlayed: rec.MsPlayed}
			if !yield(play, nil) {
				return
			}
		}
	}
}

// PlaysFromFS streams every music history file in fsys, in file-name order.
func PlaysFromFS(fsys fs.FS) iter.Seq2[model.Play, error] {
	return func(yield func(model.Play, error) bool) {
		names, err := fs.Glob(fsys, historyGlob)
		if err != nil {
			yield(model.Play{}, err)
			return
		}
		for _, name := range names {
			if !playsFromFile(fsys, name, yield) {
				return
			}
		}
	}
}

// playsFromFile reports false once the consumer stops or an error was yielded.
func playsFromFile(fsys fs.FS, name string, yield func(model.Play, error) bool) bool {
	f, err := fsys.Open(name)
	if err != nil {
		yield(model.Play{}, err)
		return false
	}
	defer f.Close()
	for play, err := range Plays(f) {
		if err != nil {
			yield(model.Play{}, fmt.Errorf("%s: %w", name, err))
			return false
		}
		if !yield(play, nil) {
			return false
		}
	}
	return true
}
