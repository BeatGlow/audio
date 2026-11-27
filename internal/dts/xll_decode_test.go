package dts_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

func TestDTSXLLReconstructsPublicDomainPCMExactly(t *testing.T) {
	encoded := readFixture(t, "xll-51.dts")
	references := [][]byte{
		wavePCMPayload(t, "L"), wavePCMPayload(t, "R"),
		wavePCMPayload(t, "C"), wavePCMPayload(t, "LFE"),
		wavePCMPayload(t, "Ls"), wavePCMPayload(t, "Rs"),
	}
	samples := 0
	decoder, err := dts.NewDecoder(encoded[:68])
	if err != nil {
		t.Fatal(err)
	}
	for len(encoded) != 0 {
		_, size, err := dts.ParseFrame(encoded)
		if err != nil {
			t.Fatal(err)
		}
		format := decoder.PCMFormat()
		pcm, err := decoder.Decode(encoded[:size])
		if err != nil {
			t.Fatal(err)
		}
		if format.RateHz != 48000 || format.Encoding != (pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: 24}) ||
			len(pcm.Int32) != len(references) || pcm.Frames() != 1024 {
			t.Fatalf("decoded %+v, %d channels of %d samples", format, len(pcm.Int32), pcm.Frames())
		}
		for ch, plane := range pcm.Int32 {
			for i, got := range plane {
				// The public reference starts after 1024 silent lead-in
				// samples. The remaining two frames must match every bit.
				want := int32(0)
				if pos := samples + i - 1024; pos >= 0 {
					raw := references[ch][pos*3:]
					want = (int32(raw[0])<<8 | int32(raw[1])<<16 | int32(raw[2])<<24) >> 8
				}
				if got != want {
					t.Fatalf("channel %s, sample %d: got %d, want %d", format.Layout[ch], samples+i, got, want)
				}
			}
		}
		samples += pcm.Frames()
		encoded = encoded[size:]
	}
	if samples != 3072 {
		t.Fatalf("got %d samples, want 3072", samples)
	}
}

func TestDTSXLLDoesNotDecodeAResidualWithoutCoreSynthesis(t *testing.T) {
	data := readFixture(t, "xll-71-residual.dts")
	f, size, err := dts.ParseFrame(data)
	if err != nil || !f.CoreDependent {
		t.Fatalf("expected a valid Core-dependent XLL frame, got %+v, %v", f.Fmt, err)
	}
	if _, err := dts.NewDecoder(data[:size]); !errors.Is(err, dts.ErrUnsupported) {
		t.Fatalf("got %v, want unsupported", err)
	}
}

func TestDTSXLLRejectsAChangedSampleRate(t *testing.T) {
	original := readFixture(t, "xll-51.dts")[:68]
	changed := bytes.Clone(original)
	// Set the ExSS clock to 44.1 kHz and the asset and XLL channel-set
	// rate codes to 44.1 kHz. No sample payload or duration needs to change.
	xllTestSetBits(changed, 68, 2, 1)
	xllTestSetBits(changed, 126, 4, 6)
	xllTestSetBits(changed, 350, 4, 6)
	xllTestWriteCRC(changed[5:28])
	xllTestWriteCRC(changed[40:56])
	other, err := dts.NewDecoder(changed)
	if err != nil || other.PCMFormat().RateHz != 44100 {
		t.Fatalf("alternate packet should open at 44100 Hz, got %v", err)
	}
	if _, err := other.Decode(changed); err != nil {
		t.Fatalf("alternate packet is independently decodable: %v", err)
	}
	decoder, err := dts.NewDecoder(original)
	if err != nil {
		t.Fatal(err)
	}
	block, err := decoder.Decode(changed)
	if !errors.Is(err, dts.ErrUnsupported) || block.Frames() != 0 || decoder.PCMFormat().RateHz != 48000 {
		t.Fatalf("unexpected format change: %d samples, %v, format %+v", block.Frames(), err, decoder.PCMFormat())
	}
}

func xllTestSetBits(data []byte, start, count, value int) {
	for pos := start; pos < start+count; pos++ {
		shift := 7 - pos%8
		bit := byte(value >> (start + count - pos - 1) & 1)
		data[pos/8] = data[pos/8]&^(1<<shift) | bit<<shift
	}
}

func xllTestWriteCRC(data []byte) {
	r := uint16(0xffff)
	for _, value := range data[:len(data)-2] {
		for i := 7; i >= 0; i-- {
			feedback := r>>15 ^ uint16(value>>i&1)
			r = (r << 1) ^ feedback*0x1021
		}
	}
	binary.BigEndian.PutUint16(data[len(data)-2:], r)
}

func wavePCMPayload(t *testing.T, channel string) []byte {
	t.Helper()
	wav := readFixture(t, "xll-51-"+channel+".wav")
	if len(wav) != 44+2048*3 || string(wav[:4]) != "RIFF" || string(wav[8:16]) != "WAVEfmt " ||
		string(wav[36:40]) != "data" || binary.LittleEndian.Uint16(wav[20:22]) != 1 ||
		binary.LittleEndian.Uint16(wav[22:24]) != 1 || binary.LittleEndian.Uint32(wav[24:28]) != 48000 ||
		binary.LittleEndian.Uint16(wav[34:36]) != 24 {
		t.Fatalf("unexpected PCM reference WAV for channel %s", channel)
	}
	return wav[44:]
}
