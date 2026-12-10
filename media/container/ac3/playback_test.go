package ac3_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/truehd"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

const (
	ac3Fixture    = "../../../internal/dolby/testdata/tones-5.1.ac3"
	eac3Fixture   = "../../../internal/dolby/testdata/tones-7.1-replacement.eac3"
	trueHDFixture = "../../../internal/truehd/testdata/48000-51.thd"
)

func TestStandaloneDolbyPlaybackAndWaveforms(t *testing.T) {
	surround := audio.Layout{
		audio.FrontLeft, audio.FrontRight, audio.FrontCenter,
		audio.Subwoofer, audio.SideLeft, audio.SideRight,
	}
	seven := audio.Layout{
		audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer,
		audio.BackLeft, audio.BackRight, audio.SideLeft, audio.SideRight,
	}
	for _, tc := range []struct {
		name, fixture, codec, matroska string
		rate, frames                   int
		layout                         audio.Layout
		timestamp                      bool
	}{
		{name: "AC3 5.1", fixture: ac3Fixture, codec: "AC-3", rate: 48000, frames: 3072, layout: surround},
		{name: "EAC3 mono", fixture: "../../../internal/dolby/testdata/tone-mono.eac3", codec: "E-AC-3", rate: 48000, frames: 3072, layout: audio.Layout{audio.Mono}},
		{name: "EAC3 7.1 additive", fixture: "../../../internal/dolby/testdata/tones-7.1-additive.eac3", codec: "E-AC-3", rate: 48000, frames: 4608, layout: seven},
		{name: "EAC3 7.1 replacement", fixture: eac3Fixture, codec: "E-AC-3", matroska: "../../../testdata/matroska-eac3-71.mka", rate: 48000, frames: 4608, layout: seven},
		{name: "TrueHD 5.1", fixture: trueHDFixture, codec: truehd.Identifier, matroska: "../../../testdata/matroska-truehd-51.mka", rate: 48000, frames: 2880, layout: surround},
		{name: "TrueHD 96 kHz with timestamp", fixture: "../../../internal/truehd/testdata/96000-stereo.thd", codec: truehd.Identifier, rate: 96000, frames: 2016, layout: audio.Layout{audio.FrontLeft, audio.FrontRight}, timestamp: true},
		{name: "TrueHD channel presentation with objects", fixture: "../../../internal/truehd/testdata/48000-71-objects.thd", codec: truehd.Identifier, rate: 48000, frames: 800, layout: append(surround[:6:6], audio.BackLeft, audio.BackRight)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := readStandaloneDolbyFixture(t, tc.fixture)
			if tc.timestamp {
				// SMPTE ST 339 timestamp, zero time and 24 fps.
				data = append([]byte{0x01, 0x10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0}, data...)
			}
			file := bytes.NewReader(append([]byte("prefix"), data...))
			if _, err := file.Seek(6, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			wantSourceCodec, wantSourceRate := strings.ToUpper(strings.ReplaceAll(tc.codec, "-", "")), tc.rate
			gotCodec, gotRate := probeSource(t, file)
			position, err := file.Seek(0, io.SeekCurrent)
			if gotCodec != wantSourceCodec || gotRate != wantSourceRate || position != 6 || err != nil {
				t.Fatalf("file probe = %q at %d Hz at %d (%v), want %q at %d Hz at 6", gotCodec, gotRate, position, err, wantSourceCodec, wantSourceRate)
			}
			if gotCodec, gotRate := probeSource(t, iotest.OneByteReader(bytes.NewReader(data))); gotCodec != wantSourceCodec || gotRate != wantSourceRate {
				t.Fatalf("stream probe = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantSourceCodec, wantSourceRate)
			}

			format, pcm := decodeStandaloneDolby[float32](t, file)
			if format.RateHz != tc.rate || !reflect.DeepEqual(format.Layout, tc.layout) || pcm.Frames() != tc.frames {
				t.Fatalf("decoded format %+v and %d frames, want %d Hz, %v and %d frames", format, pcm.Frames(), tc.rate, tc.layout, tc.frames)
			}
			streamFormat, streamPCM := decodeStandaloneDolby[float32](t, iotest.OneByteReader(bytes.NewReader(data)))
			if !streamFormat.Equal(format) || !reflect.DeepEqual(streamPCM, pcm) {
				t.Fatal("short reads changed the PCM")
			}
			if tc.matroska != "" {
				mkvFormat, mkvPCM := decodeStandaloneDolby[float32](t, bytes.NewReader(readStandaloneDolbyFixture(t, tc.matroska)))
				if !mkvFormat.Equal(format) || !reflect.DeepEqual(mkvPCM, pcm) {
					t.Fatal("standalone PCM differs from the same access units in Matroska")
				}
			}
			peaks, err := waveform.File(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil || len(peaks) != waveform.DefaultPoints {
				t.Fatalf("waveform = %d points, %v", len(peaks), err)
			}
			for _, peak := range peaks {
				if peak[0] > 0.01 || peak[1] > 0.01 {
					return
				}
			}
			t.Fatal("waveform lost the test tones")
		})
	}
}

func TestStandaloneTrueHDPreservesExact24BitPCM(t *testing.T) {
	data := readStandaloneDolbyFixture(t, trueHDFixture)
	format, pcm := decodeStandaloneDolby[int32](t, bytes.NewReader(data))
	if format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 24}) || pcm.Frames() != 2880 {
		t.Fatalf("decoded %d frames with encoding %+v", pcm.Frames(), format.Encoding)
	}
	hash := sha256.New()
	for i := range pcm.Frames() {
		for _, plane := range pcm {
			sample := plane[i]
			_, _ = hash.Write([]byte{byte(sample), byte(sample >> 8), byte(sample >> 16)})
		}
	}
	const want = "6d8a5e3035f0f1c68172a5a801d6e3aa5bf496c66e884c0fe4b5fddafbc6e1d2"
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != want {
		t.Fatalf("PCM SHA-256 = %s, want %s", got, want)
	}
}

func TestStandaloneDolbyReportsTruncationAndCancellation(t *testing.T) {
	for _, fixture := range []string{ac3Fixture, eac3Fixture, trueHDFixture} {
		t.Run(fixture, func(t *testing.T) {
			data := readStandaloneDolbyFixture(t, fixture)
			d, err := media.NewReader[float32](t.Context(), iotest.OneByteReader(bytes.NewReader(data[:len(data)-1])))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			var frames int
			for {
				block, err := d.NextBlock()
				frames += block.Frames()
				if err != nil {
					if frames == 0 || !errors.Is(err, io.ErrUnexpectedEOF) {
						t.Fatalf("truncated stream ended after %d frames with %v", frames, err)
					}
					break
				}
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			live, err := media.NewReader[float32](ctx, bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = live.Close() }()
			cancel()
			if block, err := live.NextBlock(); block.Frames() != 0 || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled stream returned %d frames and %v", block.Frames(), err)
			}
		})
	}
}

func TestStandaloneDolbyRejectsCorruptFirstUnit(t *testing.T) {
	for _, fixture := range []string{ac3Fixture, eac3Fixture, trueHDFixture} {
		t.Run(fixture, func(t *testing.T) {
			data := readStandaloneDolbyFixture(t, fixture)
			// Byte 12 is protected by the AC-3/E-AC-3 CRC or TrueHD major sync CRC.
			data[12] ^= 1
			if gotCodec, gotRate := probeSource(t, bytes.NewReader(data)); gotCodec != "" || gotRate != 0 {
				t.Fatalf("probe claimed a stream with a bad first-unit CRC: %q at %d Hz", gotCodec, gotRate)
			}
			_, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err == nil || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
				errors.Is(err, media.ErrUnsupported) {
				t.Fatalf("opening a corrupt stream returned %v", err)
			}
		})
	}
}

func readStandaloneDolbyFixture(t *testing.T, fixture string) []byte {
	t.Helper()
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeStandaloneDolby[T audio.Sample](t *testing.T, input io.Reader) (audio.Format, audio.Buffer[T]) {
	t.Helper()
	d, err := media.NewReader[T](t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	format := d.PCMFormat()
	pcm := make(audio.Buffer[T], len(format.Layout))
	for {
		block, err := d.NextBlock()
		for ch, plane := range block {
			pcm[ch] = append(pcm[ch], plane...)
		}
		if errors.Is(err, io.EOF) {
			return format, pcm
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// probeSource returns the codec name and sample rate of the first stream.
func probeSource(t testing.TB, r io.Reader) (string, int) {
	t.Helper()
	info, err := media.Probe(t.Context(), r)
	if err != nil || len(info.Streams) == 0 {
		return "", 0
	}
	return strings.ToUpper(string(info.Streams[0].Codec)), info.Streams[0].Format.RateHz
}
