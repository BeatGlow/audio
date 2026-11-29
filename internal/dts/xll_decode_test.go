package dts_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dts"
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
		block, err := decoder.Decode(encoded[:size])
		if err != nil {
			t.Fatal(err)
		}
		if format.RateHz != 48000 || format.Encoding != (audio.Encoding{
			Kind: audio.SignedPCM,
			Bits: 24,
		}) ||
			len(planesAs[int32](block)) != len(references) || decodedFrames(block) != 1024 {
			t.Fatalf(
				"decoded %+v, %d channels of %d samples",
				format,
				len(planesAs[int32](block)),
				decodedFrames(block),
			)
		}
		for ch, plane := range planesAs[int32](block) {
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
		samples += decodedFrames(block)
		encoded = encoded[size:]
	}
	if samples != 3072 {
		t.Fatalf("got %d samples, want 3072", samples)
	}
}

func TestDTSXLLReconstructsCoreDependentPCMExactly(t *testing.T) {
	for _, tc := range []struct {
		name      string
		layout    audio.Layout
		frames    int
		reference string
	}{
		{
			name:   "xll-71-residual",
			frames: 3072,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.BackLeft,
				audio.BackRight,
				audio.SideLeft,
				audio.SideRight,
			},
			reference: "31d80a6b3959d891e44ac3da25a63ee133fd61c5337caa53c6ac4ee46bdd13fc",
		},
		{
			name:   "xll-core-scalable-18",
			frames: 1024,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.SideLeft,
				audio.SideRight,
			},
			reference: "52fdbe91f877b3f218601a347dbbd57f9bf1eab916cb5cd690c16fecf1f99bf6",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := readFixture(t, tc.name+".dts")
			first, size, err := dts.ParseFrame(data)
			if err != nil || !first.CoreDependent {
				t.Fatalf("expected a Core-dependent XLL packet: %v", err)
			}
			decoder, err := dts.NewDecoder(data[:size])
			if err != nil {
				t.Fatal(err)
			}
			wantFormat := audio.Format{
				RateHz: 48000,
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 24,
				},
				Layout: tc.layout,
			}
			if got := decoder.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("format = %+v, want %+v", got, wantFormat)
			}
			wantSize := tc.frames * len(tc.layout) * 3
			pcm := make([]byte, 0, wantSize)
			for len(data) > 0 {
				_, size, err := dts.ParseFrame(data)
				if err != nil {
					t.Fatal(err)
				}
				block, err := decoder.Decode(data[:size])
				if err != nil || decodedFrames(block) != 512 || len(planesAs[int32](block)) != len(tc.layout) {
					t.Fatalf(
						"decoded %d frames in %d planes: %v",
						decodedFrames(block),
						len(planesAs[int32](block)),
						err,
					)
				}
				for n := range decodedFrames(block) {
					for _, plane := range planesAs[int32](block) {
						v := plane[n]
						pcm = append(pcm, byte(v), byte(v>>8), byte(v>>16))
					}
				}
				data = data[size:]
			}
			// The FFmpeg bit-exact references include the Core lead-in.
			if got := fmt.Sprintf("%x", sha256.Sum256(pcm)); len(pcm) != wantSize || got != tc.reference {
				t.Fatalf(
					"decoded %d bytes with SHA-256 %s, want %d bytes with SHA-256 %s",
					len(pcm),
					got,
					wantSize,
					tc.reference,
				)
			}
		})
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
	if !errors.Is(err, dts.ErrUnsupported) || decodedFrames(block) != 0 || decoder.PCMFormat().RateHz != 48000 {
		t.Fatalf(
			"unexpected format change: %d samples, %v, format %+v",
			decodedFrames(block),
			err,
			decoder.PCMFormat(),
		)
	}
}

func TestSingleSetXLLKeepsIndependentAudioInFirstResidualFrame(t *testing.T) {
	var pcm [6][]int32
	for i := range pcm {
		pcm[i] = make([]int32, 512)
	}
	for i := range pcm[4] {
		pcm[4][i] = int32(i + 1234)
	}
	set := xllLinearSet{
		mask:     0x3f,
		channels: []int{2, 0, 1, 4, 5, 3},
		bits:     24,
		storage:  24,
		entropy:  15,
		residual: 1 << 1, // The front-left speaker depends on Core PCM.
	}
	core, _, err := dts.ParseFrame(readFixture(t, "xll-71-residual.dts"))
	if err != nil {
		t.Fatal(err)
	}
	packet := append(bytes.Clone(core.Core), xllLinearVector(pcm, []xllLinearSet{set}, 0)...)
	decoder, err := dts.NewDecoder(packet)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decoder.Decode(packet)
	if err != nil || decodedFrames(got) != 512 || len(planesAs[int32](got)) != 6 {
		t.Fatalf("decoded %d frames in %d channels: %v", decodedFrames(got), len(planesAs[int32](got)), err)
	}
	for i, want := range pcm[4] {
		if planesAs[int32](got)[4][i] != want {
			t.Fatalf("side left sample %d = %d, want %d", i, planesAs[int32](got)[4][i], want)
		}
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
