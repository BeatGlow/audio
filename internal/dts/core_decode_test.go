package dts_test

import (
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

func TestDTSCoreScalarPCMMatchesReferenceAcrossPackets(t *testing.T) {
	t.Run("mono", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-mono-nfe", 48000, 512, 3072, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("perfect reconstruction filter", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-perfect-fir", 48000, 512, 3072, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("stereo", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-stereo-nfe", 24000, 512, 3072, pcmformat.ChannelLayout{pcmformat.FrontLeft, pcmformat.FrontRight})
	})
	t.Run("scale-factor codebooks", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-scale-books-nfe", 48000, 512, 3072, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("block-coded subbands", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-block-codes", 48000, 512, 1536, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("Huffman bit allocation", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-allocation-books", 48000, 512, 2560, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("Huffman sample quanta", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-sample-books", 48000, 512, 3584, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("subband transients", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-transients", 48000, 1024, 4096, pcmformat.ChannelLayout{pcmformat.Mono})
	})
	t.Run("surround with LFE", func(t *testing.T) {
		checkDTSCoreScalarReference(t, "core-surround-nfe", 24000, 512, 1536, pcmformat.ChannelLayout{
			pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter,
			pcmformat.LFE, pcmformat.SideLeft, pcmformat.SideRight,
		})
	})
}

func checkDTSCoreScalarReference(t *testing.T, fixture string, rate, packetSamples, wantSamples int, layout pcmformat.ChannelLayout) {
	t.Helper()
	encoded := readFixture(t, fixture+".dts")
	reference := readFixture(t, fixture+".f32le")
	_, firstSize, err := dts.ParseFrame(encoded)
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := dts.NewDecoder(encoded[:firstSize])
	if err != nil {
		t.Fatal(err)
	}
	wantFormat := pcmformat.Format{
		RateHz: rate, Layout: layout,
		Encoding: pcmformat.Encoding{Kind: pcmformat.FloatPCM, Bits: 32},
	}
	if got := decoder.PCMFormat(); !got.Equal(wantFormat) {
		t.Fatalf("format = %+v, want %+v", got, wantFormat)
	}

	var samples int
	channels := len(layout)
	signal, difference := make([]float64, channels), make([]float64, channels)
	for len(encoded) > 0 {
		_, size, err := dts.ParseFrame(encoded)
		if err != nil {
			t.Fatal(err)
		}
		block, err := decoder.Decode(encoded[:size])
		if err != nil {
			t.Fatal(err)
		}
		if len(block.Float32) != channels || block.Frames() != packetSamples || len(reference) < block.Frames()*channels*4 {
			t.Fatalf("PCM has %d planes and %d samples for frame %d", len(block.Float32), block.Frames(), samples/packetSamples)
		}
		for ch, plane := range block.Float32 {
			for i, sample := range plane {
				want := float64(math.Float32frombits(binary.LittleEndian.Uint32(reference[4*(i*channels+ch):])))
				delta := float64(sample) - want
				signal[ch] += want * want
				difference[ch] += delta * delta
			}
		}
		samples += block.Frames()
		reference = reference[block.Frames()*channels*4:]
		encoded = encoded[size:]
	}
	if samples != wantSamples || len(reference) != 0 {
		t.Fatalf("decoded %d PCM samples, want %d, with %d reference bytes remaining", samples, wantSamples, len(reference))
	}
	for ch := range channels {
		snr := 10 * math.Log10(signal[ch]/difference[ch])
		if math.IsNaN(snr) || snr < 100 {
			t.Errorf("DTS Core %s PCM differs from independent reference: %.2f dB SNR, want at least 100 dB", layout[ch], snr)
		}
	}
}

func TestDTSCoreRejectsPacketThatRequiresMissingCodebooks(t *testing.T) {
	encoded := readFixture(t, "core-51.dts")
	_, size, err := dts.ParseFrame(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dts.NewDecoder(encoded[:size]); !errors.Is(err, dts.ErrUnsupported) {
		t.Fatalf("Core with high-frequency VQ returned %v, want unsupported", err)
	}
}

func TestDTSCoreRejectsOutOfRangeBlockCode(t *testing.T) {
	encoded := readFixture(t, "core-block-codes.dts")[:2048]
	// The first 7-bit base-3 code carries four samples. The code 127
	// exceeds the 81 possible combinations and must not produce PCM.
	const firstCode = 409
	encoded[firstCode/8] |= 0x7f
	decoder, err := dts.NewDecoder(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decoder.Decode(encoded); !errors.Is(err, dts.ErrInvalid) {
		t.Fatalf("Core with out-of-range block code returned %v, want invalid", err)
	}
}

func TestDTSCoreAuxiliaryMetadataPreservesPCM(t *testing.T) {
	const packetSize = 2048
	plain := readFixture(t, "core-block-codes.dts")
	withMetadata := readFixture(t, "core-auxiliary.dts")
	baseline, err := dts.NewDecoder(plain[:packetSize])
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := dts.NewDecoder(withMetadata[:packetSize])
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(plain); i += packetSize {
		want, err := baseline.Decode(plain[i : i+packetSize])
		if err != nil {
			t.Fatal(err)
		}
		got, err := decoder.Decode(withMetadata[i : i+packetSize])
		if err != nil {
			t.Fatal(err)
		}
		if got.Frames() != want.Frames() || !slices.Equal(got.Float32[0], want.Float32[0]) {
			t.Fatalf("auxiliary metadata changed PCM in packet %d", i/packetSize)
		}
	}

	// Shorten the first packet by one byte of its 7-byte auxiliary record
	// and keep the frame-size header consistent with the shorter packet.
	truncated := withMetadata[:110]
	sizeWord := binary.BigEndian.Uint32(truncated[4:8])
	const sizeMask = 0x3fff << 4
	binary.BigEndian.PutUint32(truncated[4:8], sizeWord&^sizeMask|uint32(len(truncated)-1)<<4)
	if _, err := decoder.Decode(truncated); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated auxiliary record returned %v, want unexpected EOF", err)
	}
}
