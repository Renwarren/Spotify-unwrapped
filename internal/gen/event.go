package gen

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"iter"
)

// Event is one play in compact form. Names and user attributes are resolved
// through the Dataset, which keeps a 100M-play file at 2 GB.
type Event struct {
	User     uint32
	Time     uint32 // unix seconds, UTC
	Artist   uint32
	Track    uint32
	MsPlayed uint32
}

// eventSize is the fixed little-endian record length of plays.bin.
const eventSize = 20

func (e Event) appendTo(b []byte) []byte {
	b = binary.LittleEndian.AppendUint32(b, e.User)
	b = binary.LittleEndian.AppendUint32(b, e.Time)
	b = binary.LittleEndian.AppendUint32(b, e.Artist)
	b = binary.LittleEndian.AppendUint32(b, e.Track)
	return binary.LittleEndian.AppendUint32(b, e.MsPlayed)
}

func decodeEvent(b []byte) Event {
	return Event{
		User:     binary.LittleEndian.Uint32(b[0:]),
		Time:     binary.LittleEndian.Uint32(b[4:]),
		Artist:   binary.LittleEndian.Uint32(b[8:]),
		Track:    binary.LittleEndian.Uint32(b[12:]),
		MsPlayed: binary.LittleEndian.Uint32(b[16:]),
	}
}

func writeEvents(w io.Writer, events iter.Seq[Event]) error {
	bw := bufio.NewWriter(w)
	var buf [eventSize]byte
	for e := range events {
		if _, err := bw.Write(e.appendTo(buf[:0])); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// ReadEvents streams plays.bin back; a partial trailing record is an error.
func ReadEvents(r io.Reader) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		br := bufio.NewReader(r)
		var buf [eventSize]byte
		for {
			_, err := io.ReadFull(br, buf[:])
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				yield(Event{}, fmt.Errorf("read event: %w", err))
				return
			}
			if !yield(decodeEvent(buf[:]), nil) {
				return
			}
		}
	}
}
