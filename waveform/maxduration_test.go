package waveform_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/waveform"
)

type durationFixture struct {
	name   string
	data   []byte
	rate   int
	frames int64
}

// flacStreamInfoFrames returns the sample rate and total samples of a FLAC
// stream. RFC 9639 section 8.2: after the 4-byte marker and the 4-byte block
// header, STREAMINFO holds 16+16+24+24 bits of block and frame sizes, then
// 20 bits of sample rate, 3 of channels, 5 of bits per sample and 36 bits of
// total samples.
func flacStreamInfoFrames(t *testing.T, data []byte) (rate int, frames int64) {
	t.Helper()
	if len(data) < 8+34 || string(data[:4]) != "fLaC" || data[4]&0x7f != 0 {
		t.Fatal("no STREAMINFO block")
	}
	info := data[8:42]
	rate = int(binary.BigEndian.Uint32(info[10:14]) >> 12)
	frames = int64(binary.BigEndian.Uint64(info[10:18]) & (1<<36 - 1))
	return rate, frames
}

// mp3GaplessFrames returns the sample rate and the gapless length of an MP3
// with a Xing or Info header that carries a LAME tag. The length is the audio
// frame count of the Xing header times 1152 samples per MPEG-1 Layer III
// frame, minus the encoder delay and padding stored in the LAME tag (24 bits
// at offset 0x15 from the tag start; 12 bits each). The Xing header layout
// follows the de facto LAME tag specification, and the 44.1 kHz rate is
// checked against the MPEG audio header sampling_frequency field
// (ISO/IEC 11172-3 section 2.4.1.3).
func mp3GaplessFrames(t *testing.T, data []byte) (rate int, frames int64) {
	t.Helper()
	i := bytes.Index(data, []byte("Info"))
	if i < 0 {
		i = bytes.Index(data, []byte("Xing"))
	}
	if i < 4 {
		t.Fatal("no Xing or Info header")
	}
	// The MPEG header before the tag: 0xFFFB is MPEG-1 Layer III, and
	// sampling_frequency 0 selects 44100 Hz.
	var header uint32
	for j := i - 1; j >= 3 && j >= i-64; j-- {
		if data[j-3] == 0xff && data[j-2]&0xfe == 0xfa {
			header = binary.BigEndian.Uint32(data[j-3:])
			break
		}
	}
	if header == 0 || header>>10&3 != 0 {
		t.Fatalf("unexpected MPEG header %#x", header)
	}
	flags := binary.BigEndian.Uint32(data[i+4:])
	if flags&1 == 0 {
		t.Fatal("Xing header has no frame count")
	}
	audioFrames := int64(binary.BigEndian.Uint32(data[i+8:]))
	// After flags and frame count: bytes (flag 2), TOC (flag 4) and quality
	// (flag 8) fields, then the LAME tag.
	pos := i + 12
	if flags&2 != 0 {
		pos += 4
	}
	if flags&4 != 0 {
		pos += 100
	}
	if flags&8 != 0 {
		pos += 4
	}
	tag := data[pos:]
	delay := int64(tag[21])<<4 | int64(tag[22])>>4
	padding := int64(tag[22]&0xf)<<8 | int64(tag[23])
	return 44100, audioFrames*1152 - delay - padding
}

func durationFixtures(t *testing.T) []durationFixture {
	t.Helper()
	flacData := readMediaFixture(t, "mono-levels-16000.flac")
	flacRate, flacFrames := flacStreamInfoFrames(t, flacData)
	mp3Data := readMediaFixture(t, "mp3-gapless-mono-44100.mp3")
	mp3Rate, mp3Frames := mp3GaplessFrames(t, mp3Data)
	return []durationFixture{
		{"FLAC", flacData, flacRate, flacFrames},
		{"MP3", mp3Data, mp3Rate, mp3Frames},
	}
}

// framesDuration returns the shortest duration whose floor budget at rate is
// exactly frames.
func framesDuration(frames int64, rate int) time.Duration {
	return time.Duration((frames*int64(time.Second) + int64(rate) - 1) / int64(rate))
}

func (f durationFixture) file(t *testing.T, options waveform.Options) ([][waveform.Channels]float32, error) {
	t.Helper()
	r := bytes.NewReader(f.data)
	return waveform.File(t.Context(), r, r.Size(), options)
}

func TestMaxDurationBoundary(t *testing.T) {
	for _, f := range durationFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			if f.frames <= 1 {
				t.Fatalf("fixture has %d frames", f.frames)
			}
			want, err := f.file(t, waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.file(t, waveform.Options{MaxDuration: framesDuration(f.frames, f.rate)})
			if err != nil {
				t.Fatalf("budget of %d frames: %v", f.frames, err)
			}
			if !slices.Equal(got, want) {
				t.Fatal("peaks differ from the unlimited result")
			}
			got, err = f.file(t, waveform.Options{MaxDuration: framesDuration(f.frames-1, f.rate)})
			if !errors.Is(err, waveform.ErrDurationLimit) || got != nil {
				t.Fatalf("budget of %d frames = %v, %v, want ErrDurationLimit and nil peaks", f.frames-1, got, err)
			}
		})
	}
}

func TestMaxDurationZeroAndNegative(t *testing.T) {
	for _, f := range durationFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			want, err := f.file(t, waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.file(t, waveform.Options{MaxDuration: 0})
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("zero MaxDuration = %v, want the unlimited result", err)
			}
			got, err = f.file(t, waveform.Options{MaxDuration: math.MaxInt64})
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("huge MaxDuration = %v, want the unlimited result", err)
			}
			got, err = f.file(t, waveform.Options{MaxDuration: -time.Nanosecond})
			if !errors.Is(err, waveform.ErrOptions) || got != nil {
				t.Fatalf("negative MaxDuration = %v, %v, want ErrOptions", got, err)
			}
		})
	}
}

func TestMaxDurationFollowsOutputRate(t *testing.T) {
	const outRate = 48000
	for _, f := range durationFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			// Resampling changes the frame count, so measure it from the
			// budget: the smallest passing budget at the output rate must
			// be close to the source duration scaled to the new rate.
			scaled := f.frames * outRate / int64(f.rate)
			if _, err := f.file(t, waveform.Options{RateHz: outRate, MaxDuration: framesDuration(scaled+outRate/10, outRate)}); err != nil {
				t.Fatalf("generous budget at %d Hz: %v", outRate, err)
			}
			_, err := f.file(t, waveform.Options{RateHz: outRate, MaxDuration: framesDuration(scaled/2, outRate)})
			if !errors.Is(err, waveform.ErrDurationLimit) {
				t.Fatalf("half budget at %d Hz = %v, want ErrDurationLimit", outRate, err)
			}
		})
	}
}

func TestMaxDurationStopsDecoding(t *testing.T) {
	for _, f := range durationFixtures(t) {
		t.Run(f.name, func(t *testing.T) {
			// The first packet already holds more than one millisecond, so
			// a limit of one packet is never reached when the duration
			// limit stops the read first.
			_, err := f.file(t, waveform.Options{MaxDuration: time.Millisecond, PacketLimit: 1})
			if !errors.Is(err, waveform.ErrDurationLimit) || errors.Is(err, media.ErrPacketLimit) {
				t.Fatalf("err = %v, want ErrDurationLimit", err)
			}
			// Without the duration limit the same packet limit trips.
			_, err = f.file(t, waveform.Options{PacketLimit: 1})
			if !errors.Is(err, media.ErrPacketLimit) {
				t.Fatalf("err = %v, want media.ErrPacketLimit", err)
			}
		})
	}
}
