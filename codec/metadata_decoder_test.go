package codec_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio/tag"
)

func TestHTTPICYMetadataFollowsDecodedAudio(t *testing.T) {
	const interval = 16 << 10
	input, want := metadataWave(70_000)
	stream := interleaveICY(input, interval, map[int]string{
		0: "StreamTitle='First';",
		2: "StreamTitle='Artist - Second';",
		4: "StreamTitle='';",
	})
	var wire bytes.Buffer
	if _, err := fmt.Fprintf(
		&wire,
		"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nIcy-MetaInt: %d\r\nIcy-Name: Test Radio\r\n\r\n",
		interval,
	); err != nil {
		t.Fatal(err)
	}
	chunks := httputil.NewChunkedWriter(&wire)
	for len(stream) != 0 {
		size := min(len(stream), 997)
		if _, err := chunks.Write(stream[:size]); err != nil {
			t.Fatal(err)
		}
		stream = stream[size:]
	}
	if err := chunks.Close(); err != nil {
		t.Fatal(err)
	}
	wire.WriteString("\r\n")
	res, err := http.ReadResponse(bufio.NewReader(&wire), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	step, err := strconv.Atoi(res.Header.Get("Icy-MetaInt"))
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := audio.NewDecoder[int32](
		t.Context(),
		res.Body,
		audio.WithICY(step, res.Header.Get("Icy-Name")),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	if name := decoder.Metadata().First(tag.Station); name != "Test Radio" {
		t.Fatalf("station name = %q", name)
	}
	if decoder.Metadata().First(tag.NowPlaying) != "" || len(decoder.TakeMetadataUpdates()) != 0 {
		t.Fatal("ICY read-ahead published a title during open")
	}
	var samples []int32
	var titles []string
	var lastFrame int64
	for {
		block, err := decoder.NextBlock()
		if len(samples) == 0 && decoder.Metadata().First(tag.NowPlaying) != "" {
			t.Fatal("a title from inside the first block was published before its boundary")
		}
		if block.Frames() > 0 {
			samples = append(samples, block[0]...)
		}
		for _, update := range decoder.TakeMetadataUpdates() {
			if update.Exact || update.Frame <= lastFrame || update.Frame > int64(len(samples)) {
				t.Fatalf("invalid ICY update position: %+v after %d frames", update, len(samples))
			}
			lastFrame = update.Frame
			titles = append(titles, update.Metadata.First(tag.NowPlaying))
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(samples, want) {
		t.Fatal("interleaved ICY records changed the PCM samples")
	}
	if !slices.Equal(titles, []string{"First", "Artist - Second", ""}) {
		t.Fatalf("ICY updates = %v", titles)
	}
}

func TestMetadataPlaybackPreservesSeekingAndRejectsTruncatedICY(t *testing.T) {
	const interval = 1024
	input, want := metadataWave(3000)
	t.Run("keeps the absolute presentation timeline after a seek", func(t *testing.T) {
		decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = decoder.Close() }()
		seeker, ok := decoder.(audio.FrameSeeker)
		if !ok {
			t.Fatal("metadata playback hid seeking")
		}
		counter, ok := decoder.(audio.FrameCounter)
		if !ok {
			t.Fatal("metadata playback hid duration")
		}
		if count, known := counter.FrameCount(); !known || count != int64(len(want)) {
			t.Fatalf("got frame count %d, known %t", count, known)
		}
		if err := seeker.SeekFrame(112); err != nil {
			t.Fatal(err)
		}
		block, err := decoder.NextBlock()
		if err != nil || !slices.Equal(block[0], want[112:]) {
			t.Fatalf("seek did not resume at frame 112: %v", err)
		}
		updates := decoder.TakeMetadataUpdates()
		if len(updates) != 1 || updates[0].Frame != 112 || !updates[0].Exact {
			t.Fatalf("updates after seek = %+v", updates)
		}
	})
	t.Run("reports broken transport framing", func(t *testing.T) {
		broken := append(bytes.Clone(input[:interval]), 1, '\'')
		decoder, err := audio.NewDecoder[int32](
			t.Context(),
			bytes.NewBuffer(broken),
			audio.WithICY(interval, ""),
		)
		if err == nil {
			defer func() { _ = decoder.Close() }()
			for err == nil {
				_, err = decoder.NextBlock()
			}
		}
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("truncated ICY metadata returned %v", err)
		}
	})
}

func TestDecoderRecognizesWAVEWhenICYInterruptsTheHeader(t *testing.T) {
	input, want := metadataWave(16)
	const interval = 5
	stream := interleaveICY(input, interval, nil)
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(stream), audio.WithICY(interval, "Test Radio"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	block, err := decoder.NextBlock()
	if err != nil || len(block) != 1 || !slices.Equal(block[0], want) {
		t.Fatalf("ICY-interleaved WAVE header returned %v, %v", block, err)
	}
	if station := decoder.Metadata().First(tag.Station); station != "Test Radio" {
		t.Fatalf("station name = %q", station)
	}
}

func TestMP3ICYTitleWaitsForPrimedBlock(t *testing.T) {
	input, err := os.ReadFile("../testdata/mp3-left-44100.mp3")
	if err != nil {
		t.Fatal(err)
	}
	// This fixture has 417 bytes in its first MP3 frame.
	const interval = 128
	stream := interleaveICY(input, interval, map[int]string{0: "StreamTitle='First frame';"})
	decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewBuffer(stream), audio.WithICY(interval, "MP3 radio"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if updates := decoder.TakeMetadataUpdates(); len(updates) != 0 {
		t.Fatalf("opening MP3 published updates: %v", updates)
	}
	first, err := decoder.NextBlock()
	if err != nil || first.Frames() == 0 {
		t.Fatalf("first block has %d frames, error %v", first.Frames(), err)
	}
	if updates := decoder.TakeMetadataUpdates(); len(updates) != 0 {
		t.Fatalf("updates arrived before the first block boundary: %v", updates)
	}
	boundary := int64(first.Frames())
	if _, err := decoder.NextBlock(); err != nil {
		t.Fatal(err)
	}
	updates := decoder.TakeMetadataUpdates()
	if len(updates) != 1 || updates[0].Frame != boundary || updates[0].Exact ||
		updates[0].Metadata.First(tag.NowPlaying) != "First frame" {
		t.Fatalf("updates = %v, want the title at frame %d", updates, boundary)
	}
}

func TestICYRedispatchPreservesFramingAcrossLeadingID3(t *testing.T) {
	const interval = 16 << 10
	input, want := metadataWave(70_000)
	leading := make([]byte, interval+11)
	copy(leading, "ID3\x04\x00\x00\x00\x01\x00\x01")
	copy(leading[10:], "TIT2\x00\x00\x00\x0d\x00\x00\x03Tagged audio")
	stream := interleaveICY(append(leading, input...), interval, map[int]string{
		0: "StreamTitle='During tag';",
		1: "StreamTitle='During audio';",
	})
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(stream), audio.WithICY(interval, "Tagged radio"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if name := decoder.Metadata().First(tag.Station); name != "Tagged radio" {
		t.Fatalf("station name = %q", name)
	}
	if title := decoder.Metadata().Title(); title != "Tagged audio" {
		t.Fatalf("initial title = %q", title)
	}
	if updates := decoder.TakeMetadataUpdates(); len(updates) != 0 {
		t.Fatalf("open prematurely published updates: %v", updates)
	}
	var decoded []int32
	var titles []string
	var frames []int64
	for {
		block, err := decoder.NextBlock()
		if block.Frames() != 0 {
			decoded = append(decoded, block[0]...)
		}
		for _, update := range decoder.TakeMetadataUpdates() {
			if title := update.Metadata.Title(); title != "Tagged audio" {
				t.Fatalf("title after ICY update = %q", title)
			}
			titles = append(titles, update.Metadata.First(tag.NowPlaying))
			frames = append(frames, update.Frame)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(decoded, want) {
		t.Fatal("ICY framing or the leading tag changed the decoded PCM")
	}
	if !slices.Equal(titles, []string{"During tag", "During audio"}) ||
		len(frames) != 2 || frames[0] != 0 || frames[1] < int64((interval-11-44)/2) {
		t.Fatalf("titles = %v at frames %v", titles, frames)
	}
}

func metadataWave(frames int) ([]byte, []int32) {
	const rate = 48000
	header := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	header = binary.LittleEndian.AppendUint32(header, rate)
	header = binary.LittleEndian.AppendUint32(header, rate*2)
	header = append(header, "\x02\x00\x10\x00data"...)
	header = binary.LittleEndian.AppendUint32(header, uint32(frames*2))
	binary.LittleEndian.PutUint32(header[4:], uint32(len(header)-8+frames*2))
	samples := make([]int32, frames)
	for i := range samples {
		samples[i] = int32(i%257 - 128)
		header = binary.LittleEndian.AppendUint16(header, uint16(samples[i]))
	}
	return header, samples
}

func interleaveICY(payload []byte, interval int, fields map[int]string) []byte {
	var stream []byte
	for i := 0; len(payload) >= interval; i++ {
		stream = append(stream, payload[:interval]...)
		payload = payload[interval:]
		record := fields[i]
		units := (len(record) + 15) / 16
		stream = append(stream, byte(units))
		stream = append(stream, record...)
		stream = append(stream, make([]byte, units*16-len(record))...)
	}
	return append(stream, payload...)
}
