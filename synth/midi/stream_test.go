package midi_test

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/BeatGlow/audio/synth/midi"
)

// chunkReader returns one chunk per Read, then an error.
type chunkReader struct {
	chunks [][]byte
	end    error
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if len(c.chunks) == 0 {
		return 0, c.end
	}
	n := copy(p, c.chunks[0])
	c.chunks = c.chunks[1:]
	return n, nil
}

// stepClock returns a time one second later on every call.
type stepClock struct{ calls int }

func (c *stepClock) Now() time.Time {
	c.calls++
	return time.Unix(int64(c.calls), 0)
}

func nextAll(t *testing.T, r *midi.ArrivalReader) ([]midi.Arrival, error) {
	t.Helper()
	var out []midi.Arrival
	for {
		e, err := r.Next()
		if err != nil {
			return out, err
		}
		out = append(out, e)
	}
}

func TestReaderStampsItemsByRead(t *testing.T) {
	clock := &stepClock{}
	r := midi.NewArrivalReader(&chunkReader{
		chunks: [][]byte{
			{0x90, 60, 100, 62, 100}, // Two notes with running status.
			{0x80, 60}, {0, 0xF8},    // A note off split over two reads, then a clock.
		},
		end: io.EOF,
	})
	r.Now = clock.Now
	got, err := nextAll(t, r)
	if err != io.EOF {
		t.Fatalf("error = %v, want io.EOF", err)
	}
	want := []struct {
		m  midi.Message
		at int64
	}{
		{midi.Message{Status: 0x90, Data1: 60, Data2: 100}, 1},
		{midi.Message{Status: 0x90, Data1: 62, Data2: 100}, 1},
		{midi.Message{Status: 0x80, Data1: 60, Data2: 0}, 3},
		{midi.Message{Status: midi.RealtimeClock}, 3},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d items, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Message != w.m || got[i].Time.Unix() != w.at {
			t.Errorf("item %d = %+v at %d, want %+v at %d", i, got[i].Message, got[i].Time.Unix(), w.m, w.at)
		}
	}
}

func TestReaderDeliversSysExAndParserErrors(t *testing.T) {
	r := midi.NewArrivalReader(&chunkReader{
		chunks: [][]byte{{0xF0, 0x7E, 0x09, 0xF7}, {0xF0, 1, 2, 3, 4, 5, 6, 0xF7}, {0xC0, 5}},
		end:    io.EOF,
	})
	r.MaxSysEx = 6
	got, _ := nextAll(t, r)
	if len(got) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(got), got)
	}
	if string(got[0].SysEx) != "\xF0\x7E\x09\xF7" {
		t.Errorf("system exclusive = % x", got[0].SysEx)
	}
	if !errors.Is(got[1].Err, midi.ErrSysExTooLong) {
		t.Errorf("oversized message gave %+v", got[1])
	}
	if got[2].Message != (midi.Message{Status: 0xC0, Data1: 5}) {
		t.Errorf("message after the drop = %+v", got[2].Message)
	}
}

// Items parsed before a read error come back before the error does, and the
// error repeats.
func TestReaderReturnsPendingItemsBeforeError(t *testing.T) {
	boom := errors.New("port unplugged")
	r := midi.NewArrivalReader(&byteThenError{data: []byte{0x90, 60, 100}, err: boom})
	e, err := r.Next()
	if err != nil || e.Message.Data1 != 60 {
		t.Fatalf("first Next = %+v, %v", e, err)
	}
	for range 2 {
		if _, err := r.Next(); !errors.Is(err, boom) {
			t.Fatalf("Next error = %v, want %v", err, boom)
		}
	}
}

type byteThenError struct {
	data []byte
	err  error
}

func (b *byteThenError) Read(p []byte) (int, error) {
	n := copy(p, b.data)
	b.data = nil
	return n, b.err
}

func TestReaderDefaultClockIsWallTime(t *testing.T) {
	r := midi.NewArrivalReader(&chunkReader{chunks: [][]byte{{0xFE}}, end: io.EOF})
	before := time.Now()
	e, err := r.Next()
	if err != nil {
		t.Fatal(err)
	}
	if e.Time.Before(before) || time.Since(e.Time) < 0 {
		t.Fatalf("arrival %v is outside the call", e.Time)
	}
}
