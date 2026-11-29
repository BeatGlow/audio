package aac_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/aac"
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
	const silence = "baa77244f2efc19264c8a09f7c9b0cf7de2287f972d7d8c9095e81d8f3000ce4"
	const fullStereo = "4fd9009e658f71ebf855f9206dec430e56ea740777636336b4f203f3238ce65a"
	// Hashes were recorded through codec.Open at revision acb2e17,
	// serializing signed PCM as interleaved little-endian 16-bit samples.
	for _, tc := range []struct {
		name   string
		data   []byte
		layout audio.Layout
		rate   int
		frames int64
		known  bool
		sha256 string
	}{
		{
			"progressive mono",
			fixture("aac-48000-progressive.m4a"),
			mono,
			48000,
			11104,
			true,
			silence,
		},
		{
			"fragmented mono",
			fixture("aac-48000-fragmented.m4a"),
			mono,
			48000,
			11104,
			true,
			silence,
		},
		{
			"trimmed stereo",
			stereo,
			pair,
			44100,
			15892,
			true,
			"afb53f1fe90053206ee38057468393a16641f52d8659b4891e57b52028bacdb3",
		},
		{
			"stereo ADTS",
			raw,
			pair,
			44100,
			17408,
			false,
			fullStereo,
		},
		{
			"stereo ADTS with CRC field",
			crcRaw,
			pair,
			44100,
			17408,
			false,
			fullStereo,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(tc.data), nil)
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
			digest := sha256.New()
			for {
				block, err := d.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil || block.Frames() == 0 || len(block) != len(tc.layout) {
					t.Fatalf("decoded %d frames across %d signed planes: %v", block.Frames(), len(block), err)
				}
				frames += int64(block.Frames())
				for i := range block.Frames() {
					for _, plane := range block {
						if plane[i] < -32768 || plane[i] > 32767 {
							t.Fatalf("sample %d exceeds signed16", plane[i])
						}
						if err := binary.Write(digest, binary.LittleEndian, int16(plane[i])); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			if got := fmt.Sprintf("%x", digest.Sum(nil)); frames != tc.frames || got != tc.sha256 {
				t.Fatalf("decoded %d frames with PCM hash %s, want %d and %s", frames, got, tc.frames, tc.sha256)
			}
		})
	}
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
	d, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(append(frame, frame...)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if block, err := d.NextBlock(); block.Frames() != 0 || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("standalone ADTS returned %d frames and %v for SBR", block.Frames(), err)
	}
}

func fixtureADTS(t *testing.T, dataM4A []byte) []byte {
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
