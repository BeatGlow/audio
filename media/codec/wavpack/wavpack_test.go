package wavpack_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/wavpack"
	_ "github.com/BeatGlow/audio/media/container/wavpack"
)

const fixtureFrames = 449

type pcmFixture struct {
	Name         string       `json:"name"`
	Depth        int          `json:"depth"`
	Rate         int          `json:"rate"`
	Layout       audio.Layout `json:"layout"`
	Floating     bool         `json:"floating"`
	Main         []byte       `json:"main"`
	Correction   []byte       `json:"correction"`
	Lossless     string       `json:"lossless"`
	Lossy        string       `json:"lossy"`
	FromFrame155 string       `json:"from_frame_155"`
}

func pcmFixtures(t testing.TB) []pcmFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/pcm.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []pcmFixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

// correctionOption serves the correction file next to an input named
// "fixture.wv".
func correctionOption(correction []byte) []media.ReaderOption {
	return []media.ReaderOption{
		media.WithInputName("fixture.wv"),
		media.WithOpenFile(func(name string) (io.ReadSeeker, error) {
			if name != "fixture.wvc" || correction == nil {
				return nil, fs.ErrNotExist
			}
			return bytes.NewReader(correction), nil
		}),
	}
}

func TestDecodePCM(t *testing.T) {
	for _, fixture := range pcmFixtures(t) {
		t.Run(fixture.Name, func(t *testing.T) {
			if fixture.Floating {
				testPCM(t, fixture, math.Float32bits, audio.FloatPCM)
			} else {
				testPCM(t, fixture, func(value int32) uint32 { return uint32(value) }, audio.SignedPCM)
			}
		})
	}
}

func testPCM[T audio.Sample](t *testing.T, fixture pcmFixture, word func(T) uint32, kind audio.Kind) {
	t.Helper()
	var options []media.ReaderOption
	if len(fixture.Correction) != 0 {
		options = correctionOption(fixture.Correction)
	}
	reader, err := media.NewReader[T](t.Context(), bytes.NewReader(fixture.Main), options...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	wantFormat := audio.Format{
		RateHz:   fixture.Rate,
		Layout:   fixture.Layout,
		Encoding: audio.Encoding{Kind: kind, Bits: fixture.Depth},
	}
	if got := reader.PCMFormat(); !got.Equal(wantFormat) {
		t.Fatalf("output format = %+v, want %+v", got, wantFormat)
	}
	counter, ok := reader.(audio.FrameCounter)
	if !ok {
		t.Fatal("declared frame count unavailable")
	}
	if count, known := counter.FrameCount(); !known || count != fixtureFrames {
		t.Fatalf("frame count = (%d, %t), want %d", count, known, fixtureFrames)
	}
	checkSampleHash(t, reader, word, fixture.Lossless, fixtureFrames)

	seeker, ok := reader.(audio.FrameSeeker)
	if !ok {
		t.Fatal("seek unavailable for random-access input")
	}
	if err := seeker.SeekFrame(155); err != nil {
		t.Fatal(err)
	}
	checkSampleHash(t, reader, word, fixture.FromFrame155, fixtureFrames-155)
	if err := seeker.SeekFrame(fixtureFrames); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.NextBlock(); !errors.Is(err, io.EOF) {
		t.Fatalf("reading at final frame returned %v, want EOF", err)
	}

	if fixture.Lossy != "" {
		// Without the correction file the lossy stream plays.
		lossy, err := media.NewReader[T](t.Context(), bytes.NewReader(fixture.Main), correctionOption(nil)...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lossy.Close() }()
		checkSampleHash(t, lossy, word, fixture.Lossy, fixtureFrames)

		// So does a forward-only input.
		input := struct{ io.Reader }{Reader: bytes.NewReader(fixture.Main)}
		forward, err := media.NewReader[T](t.Context(), input)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = forward.Close() }()
		checkSampleHash(t, forward, word, fixture.Lossy, fixtureFrames)
	}
}

func checkSampleHash[T audio.Sample](t *testing.T, reader media.Reader[T], word func(T) uint32, expected string, frames int) {
	t.Helper()
	hash := sha256.New()
	var count int
	for {
		block, err := reader.NextBlock()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		count += block.Frames()
		for i := range block.Frames() {
			for _, plane := range block {
				var sample [4]byte
				binary.LittleEndian.PutUint32(sample[:], word(plane[i]))
				_, _ = hash.Write(sample[:])
			}
		}
	}
	got := hex.EncodeToString(hash.Sum(nil))
	if count != frames || got != expected {
		t.Fatalf("PCM has %d frames and SHA-256 %s, want %d and %s", count, got, frames, expected)
	}
}

func TestHybridRejectsWrongOrIncompleteCorrection(t *testing.T) {
	var main, sidecar, wrong []byte
	for _, fixture := range pcmFixtures(t) {
		switch fixture.Name {
		case "s24-hybrid":
			main, sidecar = fixture.Main, fixture.Correction
		case "float-hybrid":
			wrong = fixture.Correction
		}
	}
	for _, test := range []struct {
		name       string
		correction []byte
		firstBlock bool
		wantError  error
	}{
		{name: "wrong sidecar", correction: wrong, firstBlock: true},
		{name: "truncated sidecar", correction: sidecar[:len(sidecar)-1], wantError: io.ErrUnexpectedEOF},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader, err := media.NewReader[int32](t.Context(), bytes.NewReader(main), correctionOption(test.correction)...)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			var delivered int
			for err == nil {
				var block audio.Buffer[int32]
				block, err = reader.NextBlock()
				delivered += block.Frames()
			}
			if err == io.EOF || test.wantError != nil && !errors.Is(err, test.wantError) {
				t.Fatalf("decoded %d frames before %v", delivered, err)
			}
			if test.firstBlock && delivered != 0 || !test.firstBlock && delivered == 0 {
				t.Fatalf("decoded %d frames before discovering a bad correction block", delivered)
			}
		})
	}
}

// TestSiblingCorrectionFile opens a file by its handle and finds the .wvc
// file next to it.
func TestSiblingCorrectionFile(t *testing.T) {
	for _, fixture := range pcmFixtures(t) {
		if fixture.Name != "s24-hybrid" {
			continue
		}
		dir := t.TempDir()
		main := dir + "/song.wv"
		if err := os.WriteFile(main, fixture.Main, 0o600); err != nil {
			t.Fatal(err)
		}
		open := func() media.Reader[int32] {
			file, err := os.Open(main)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = file.Close() })
			reader, err := media.NewReader[int32](t.Context(), file)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = reader.Close() })
			return reader
		}
		word := func(value int32) uint32 { return uint32(value) }
		checkSampleHash(t, open(), word, fixture.Lossy, fixtureFrames)
		if err := os.WriteFile(dir+"/song.wvc", fixture.Correction, 0o600); err != nil {
			t.Fatal(err)
		}
		reader := open()
		checkSampleHash(t, reader, word, fixture.Lossless, fixtureFrames)
		if err := reader.(audio.FrameSeeker).SeekFrame(155); err != nil {
			t.Fatal(err)
		}
		checkSampleHash(t, reader, word, fixture.FromFrame155, fixtureFrames-155)
	}
}

type closeCounter struct {
	*bytes.Reader
	closed *int
}

func (c closeCounter) Close() error { *c.closed++; return nil }

// TestCorrectionFileIsClosed checks that the demuxer closes the file it asked for.
func TestCorrectionFileIsClosed(t *testing.T) {
	for _, fixture := range pcmFixtures(t) {
		if fixture.Name != "s24-hybrid" {
			continue
		}
		var closed int
		reader, err := media.NewReader[int32](t.Context(), bytes.NewReader(fixture.Main),
			media.WithInputName("a.wv"),
			media.WithOpenFile(func(string) (io.ReadSeeker, error) {
				return closeCounter{bytes.NewReader(fixture.Correction), &closed}, nil
			}))
		if err != nil {
			t.Fatal(err)
		}
		if err := reader.Close(); err != nil || closed != 1 {
			t.Fatalf("Close = %v after %d closes of the correction file, want one", err, closed)
		}
	}
}
