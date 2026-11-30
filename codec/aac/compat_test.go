package aac_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/aac"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/heaac/adts"
	"github.com/BeatGlow/audio/internal/m4a"
)

func TestStandaloneAACPreservesSignedPCMAndPresentation(t *testing.T) {
	fixture := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	// The active stereo fixture copies the AAC access units from the generated
	// Matroska LC fixture. See testdata/matroska-aac.md for the source tones.
	// ffmpeg -i testdata/matroska-aac-lc-stereo.mka -map_metadata -1 -c copy testdata/aac-lc-stereo-44100.m4a
	stereo := fixture("aac-lc-stereo-44100.m4a")
	raw := fixtureADTS(t, stereo)
	crcRaw := withADTSCRC(t, raw)
	mono := audio.Layout{audio.Mono}
	pair := audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
	}
	// Matroska omits the 1024-sample priming packet from the PCM comparison
	// windows. The MP4 edit starts 1014 samples into the raw packet sequence.
	reference := fixture("matroska-aac-lc-stereo.f32le")
	const (
		matroskaPriming = 1024
		editStart       = 1014
	)
	for _, tc := range []struct {
		name   string
		data   []byte
		layout audio.Layout
		rate   int
		frames int64
		known  bool
		trim   int
	}{
		{
			"progressive mono",
			fixture("aac-48000-progressive.m4a"),
			mono,
			48000,
			11104,
			true,
			0,
		},
		{
			"fragmented mono",
			fixture("aac-48000-fragmented.m4a"),
			mono,
			48000,
			11104,
			true,
			0,
		},
		{
			"trimmed stereo",
			stereo,
			pair,
			44100,
			15892,
			true,
			editStart,
		},
		{
			"trimmed stereo with program configuration",
			fixtureProgramMP4(t, raw, editStart, 15892),
			pair,
			44100,
			15892,
			true,
			editStart,
		},
		{
			"stereo ADTS",
			raw,
			pair,
			44100,
			17408,
			false,
			0,
		},
		{
			"stereo ADTS with CRC field",
			crcRaw,
			pair,
			44100,
			17408,
			false,
			0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			want := audio.Format{
				RateHz: tc.rate,
				Layout: tc.layout,
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 16,
				},
			}
			if got := d.PCMFormat(); !got.Equal(want) {
				t.Fatalf("format = %+v, want %+v", got, want)
			}
			counter, ok := d.(audio.FrameCounter)
			if !ok {
				t.Fatal("decoder lacks FrameCount")
			}
			if count, known := counter.FrameCount(); known != tc.known || known && count != tc.frames {
				t.Fatalf("FrameCount = %d, known = %t, want %d and %t", count, known, tc.frames, tc.known)
			}
			var frames int64
			var checked int
			for {
				block, err := d.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil || block.Frames() == 0 || len(block) != len(tc.layout) {
					t.Fatalf("decoded %d frames across %d signed planes: %v", block.Frames(), len(block), err)
				}
				for i := range block.Frames() {
					for ch, plane := range block {
						sample := plane[i]
						if sample < -32768 || sample > 32767 {
							t.Fatalf("sample %d exceeds signed16", sample)
						}
						if len(block) == 1 && sample != 0 {
							t.Fatalf("expected silence, sample %d was %d", frames+int64(i), sample)
						}
						if len(block) != 2 {
							continue
						}
						for window, start := range [...]int{3072, 6144, 6912} {
							const windowFrames = 128
							offset := int(frames) + i + tc.trim - matroskaPriming - start
							if offset < 0 || offset >= windowFrames {
								continue
							}
							at := 4 * (2*(window*windowFrames+offset) + ch)
							pcm := math.Float32frombits(binary.LittleEndian.Uint32(reference[at:]))
							if delta := math.Abs(float64(sample) - float64(pcm)*32768); delta > 1 {
								t.Fatalf("frame %d channel %d differs from FFmpeg by %.2f signed16 steps", frames+int64(i), ch, delta)
							}
							checked++
						}
					}
				}
				frames += int64(block.Frames())
			}
			if frames != tc.frames || len(tc.layout) == 2 && checked != len(reference)/4 {
				t.Fatalf("decoded %d frames and compared %d stereo samples, want %d frames", frames, checked, tc.frames)
			}
		})
	}
}

func fixtureProgramMP4(t *testing.T, raw []byte, priming, frames int) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "program.m4a")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	writer, err := mp4.StartWriter(file, 0)
	if err != nil {
		t.Fatal(err)
	}
	for len(raw) != 0 {
		header, err := adts.Parse(raw)
		if err != nil || header.FrameLength > len(raw) {
			t.Fatalf("invalid ADTS fixture: %+v, %v", header, err)
		}
		if err := writer.WritePacket(raw[header.PayloadOffset():header.FrameLength]); err != nil {
			t.Fatal(err)
		}
		raw = raw[header.FrameLength:]
	}
	// AAC-LC, 44100 Hz, channelConfiguration 0. The PCE names one
	// front CPE (tag 0) and carries no associated data or comments.
	config := []byte{0x12, 0x00, 0x05, 0x04, 0x00, 0x00, 0x20, 0x00}
	if err := writer.FinishAAC(mp4.AACDescription{
		Rate:               44100,
		Channels:           2,
		Config:             config,
		FramesPerPacket:    1024,
		Priming:            uint32(priming),
		PresentationFrames: uint64(frames),
	}, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func withADTSCRC(t *testing.T, raw []byte) []byte {
	t.Helper()
	var out []byte
	for len(raw) > 0 {
		h, err := adts.Parse(raw)
		if err != nil || h.FrameLength > len(raw) {
			t.Fatalf("invalid test ADTS frame: %+v, %v", h, err)
		}
		payload := raw[h.PayloadOffset():h.FrameLength]
		raw = raw[h.FrameLength:]
		h.FrameLength += adts.CRCSize
		header, err := adts.Build(h)
		if err != nil {
			t.Fatal(err)
		}
		header[1] &^= 1 // protection_absent
		out = append(out, header...)
		out = append(out, 0x12, 0x34) // CRC field is skipped by the transport reader.
		out = append(out, payload...)
	}
	return out
}

func TestStandaloneADTSRefusesAnEmbeddedSBRExtension(t *testing.T) {
	// FIL, one byte of extension data, EXT_SBR_DATA, then END and padding.
	payload := []byte{0xc3, 0xa1, 0xc0}
	header, err := adts.Build(adts.Header{
		Profile:                1,
		SamplingFrequencyIndex: 3,
		ChannelConfiguration:   1,
		FrameLength:            adts.HeaderSize + len(payload),
		BufferFullness:         adts.VariableBitRateBufferFullness,
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := append(header, payload...)
	d, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(append(frame, frame...)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if block, err := d.NextBlock(); block.Frames() != 0 || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("standalone ADTS returned %d frames and %v for SBR", block.Frames(), err)
	}
}

func fixtureADTS(t testing.TB, dataM4A []byte) []byte {
	t.Helper()
	media, err := m4a.NewReader(bytes.NewReader(dataM4A))
	if err != nil {
		t.Fatal(err)
	}
	channels := uint8(media.Info().Channels)
	samplingFrequencyIndex, ok := aac.ReverseFrequencies[media.Info().SampleRate]
	if !ok {
		t.Fatalf("no ADTS frequency index for %d Hz", media.Info().SampleRate)
	}
	var data []byte
	var packet [(1 << 13) - 1]byte
	for {
		n, err := media.ReadFrameInto(packet[:])
		if err == io.EOF {
			return data
		}
		if err != nil {
			t.Fatal(err)
		}
		header, err := adts.Build(adts.Header{
			Profile:                1,
			SamplingFrequencyIndex: samplingFrequencyIndex,
			ChannelConfiguration:   channels,
			FrameLength:            n + adts.HeaderSize,
			BufferFullness:         0x7ff,
		})
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, header...)
		data = append(data, packet[:n]...)
	}
}
