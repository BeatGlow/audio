package tta_test

import (
	"bytes"
	"errors"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/tta"
)

func TestHeader(t *testing.T) {
	h := tta.Header{Channels: 2, Bits: 16, Rate: 44100, Samples: 12345}
	b := h.Append(nil)
	if len(b) != tta.HeaderSize || string(b[:4]) != "TTA1" {
		t.Fatalf("header %x", b)
	}
	got, err := tta.ParseHeader(b)
	if err != nil || got != h {
		t.Fatalf("ParseHeader = %+v, %v", got, err)
	}
	if h.FrameSamples() != 46080 || tta.FrameSamples(48000) != 50155 || tta.FrameSamples(8000) != 8359 {
		t.Errorf("frame lengths %d %d %d", h.FrameSamples(), tta.FrameSamples(48000), tta.FrameSamples(8000))
	}
	fix := func(b []byte) []byte {
		b[18], b[19], b[20], b[21] = 0, 0, 0, 0
		sum := crc32.ChecksumIEEE(b[:18])
		b[18], b[19], b[20], b[21] = byte(sum), byte(sum>>8), byte(sum>>16), byte(sum>>24)
		return b
	}
	for _, tc := range []struct {
		name string
		edit func(b []byte)
		want error
	}{
		{"crc", func(b []byte) { b[21] ^= 1 }, audio.ErrFormat},
		{"signature", func(b []byte) { b[3] = '2'; fix(b) }, audio.ErrFormat},
		{"password", func(b []byte) { b[4] = 2; fix(b) }, tta.ErrEncrypted},
		{"format 3", func(b []byte) { b[4] = 3; fix(b) }, media.ErrUnsupported},
		{"no channels", func(b []byte) { b[6] = 0; fix(b) }, audio.ErrFormat},
		{"9 channels", func(b []byte) { b[6] = 9; fix(b) }, media.ErrUnsupported},
		{"12 bits", func(b []byte) { b[8] = 12; fix(b) }, media.ErrUnsupported},
		{"no rate", func(b []byte) { b[10], b[11] = 0, 0; fix(b) }, audio.ErrFormat},
		{"huge rate", func(b []byte) { b[13] = 1; fix(b) }, audio.ErrFormat},
	} {
		bad := bytes.Clone(b)
		tc.edit(bad)
		if _, err := tta.ParseHeader(bad); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
	if _, err := tta.ParseHeader(b[:10]); err == nil {
		t.Error("a short header parsed")
	}
	if !errors.Is(tta.ErrEncrypted, media.ErrUnsupported) {
		t.Error("ErrEncrypted does not match the unsupported errors")
	}
	_, err = tta.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: tta.ID, Config: func() []byte {
		x := bytes.Clone(b)
		x[4] = 2
		return fix(x)
	}()})
	if !errors.Is(err, tta.ErrEncrypted) {
		t.Errorf("NewDecoder on an encrypted stream: %v", err)
	}
}

func format(channels, bits int) audio.Format {
	return audio.Format{
		RateHz:   8000,
		Layout:   tta.Layout(channels),
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: bits},
	}
}

// encodeAll encodes planes into packets and returns them with the stream.
func encodeAll(t testing.TB, f audio.Format, p audio.Buffer[int32], o media.EncodeOptions) ([]media.Packet, media.Stream) {
	t.Helper()
	enc, err := tta.Codec{}.NewEncoder(t.Context(), f, o)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = enc.Close() }()
	var out []media.Packet
	emit := func(pk media.Packet) error {
		pk.Data = bytes.Clone(pk.Data)
		out = append(out, pk)
		return nil
	}
	if err := enc.Encode(p, emit); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatal(err)
	}
	return out, enc.Stream()
}

func random(channels, bits, frames int, seed uint64) audio.Buffer[int32] {
	rng := rand.New(rand.NewPCG(seed, 7))
	lo, hi := -(int32(1) << (bits - 1)), int32(1)<<(bits-1)-1
	b := make(audio.Buffer[int32], channels)
	for c := range b {
		b[c] = make([]int32, frames)
		for i := range b[c] {
			if i%3000 < 1000 {
				b[c][i] = lo + rng.Int32N(hi-lo+1)
			} else {
				b[c][i] = rng.Int32N(65) - 32
			}
		}
	}
	return b
}

func decodeInto(t testing.TB, s media.Stream, packets []media.Packet) audio.Buffer[int32] {
	t.Helper()
	dec, err := tta.Codec{}.NewDecoder(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dec.Close() }()
	out := make(audio.Buffer[int32], len(dec.PCMFormat().Layout))
	for _, p := range packets {
		err := dec.Decode(p, func(b audio.Block) error {
			for c, plane := range b.(audio.Buffer[int32]) {
				out[c] = append(out[c], plane...)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	for _, bits := range []int{8, 16, 24} {
		for _, channels := range []int{1, 2, 3, 5, 6, 8} {
			t.Run(fmt.Sprintf("%d-%d", bits, channels), func(t *testing.T) {
				in := random(channels, bits, 8359+777, uint64(bits+channels))
				for _, known := range []bool{false, true} {
					packets, s := encodeAll(t, format(channels, bits), in,
						media.EncodeOptions{Frames: int64(in.Frames()), FramesKnown: known})
					if len(packets) != 2 || packets[0].Duration != 8359 || packets[1].Duration != 777 || packets[1].PTS != 8359 {
						t.Fatalf("packets: %d", len(packets))
					}
					if s.Frames != int64(in.Frames()) || s.TimeBase != 8000 {
						t.Errorf("stream %+v", s)
					}
					h, err := tta.ParseHeader(s.Config)
					if err != nil || int(h.Samples) != in.Frames() {
						t.Errorf("final config %+v, %v", h, err)
					}
					for _, mode := range []string{"duration", "samples", "wrong length"} {
						stream := s
						pk := slices.Clone(packets)
						for i := range pk {
							switch mode {
							case "duration":
								// A header without the length relies on the packet.
								h.Samples = 0
								stream.Config = h.Append(nil)
							case "wrong length":
								// A header and a duration that are both wrong.
								h.Samples = uint32(in.Frames() + 1000)
								stream.Config = h.Append(nil)
								pk[i].PTS = media.NoTime
								pk[i].Duration = 5000
							}
						}
						got := decodeInto(t, stream, pk)
						for c := range in {
							if !bytes.Equal(int32Bytes(got[c]), int32Bytes(in[c])) {
								t.Fatalf("%s: channel %d differs", mode, c)
							}
						}
					}
				}
			})
		}
	}
}

func int32Bytes(v []int32) []byte {
	out := make([]byte, 0, 4*len(v))
	for _, x := range v {
		out = append(out, byte(x), byte(x>>8), byte(x>>16), byte(x>>24))
	}
	return out
}

func TestLayoutOrder(t *testing.T) {
	// A layout that is a permutation of the WAVE order is stored in it.
	f := format(6, 16)
	f.Layout = audio.Layout{audio.FrontCenter, audio.FrontLeft, audio.Subwoofer, audio.FrontRight, audio.BackRight, audio.BackLeft}
	in := random(6, 16, 5000, 3)
	packets, s := encodeAll(t, f, in, media.EncodeOptions{})
	got := decodeInto(t, s, packets)
	canonical := tta.Layout(6)
	for c, speaker := range canonical {
		src := indexOf(f.Layout, speaker)
		if !bytes.Equal(int32Bytes(got[c]), int32Bytes(in[src])) {
			t.Errorf("stored channel %d (%v) is not input plane %d", c, speaker, src)
		}
	}
	if len(s.Format.Layout) != 6 || s.Format.Layout[0] != canonical[0] {
		t.Errorf("stream layout %v", s.Format.Layout)
	}
}

func indexOf(l audio.Layout, c audio.Channel) int {
	for i := range l {
		if l[i] == c {
			return i
		}
	}
	return -1
}

func TestEncoderErrors(t *testing.T) {
	ctx := t.Context()
	for name, f := range map[string]audio.Format{
		"float":      {RateHz: 44100, Layout: tta.Layout(2), Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}},
		"unsigned":   {RateHz: 44100, Layout: tta.Layout(2), Encoding: audio.Encoding{Kind: audio.UnsignedPCM, Bits: 16}},
		"20 bits":    format(2, 20),
		"32 bits":    format(2, 32),
		"9 channels": format(9, 16),
		"no rate":    {Layout: tta.Layout(2), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
	} {
		if _, err := (tta.Codec{}).NewEncoder(ctx, f, media.EncodeOptions{}); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (tta.Codec{}).NewEncoder(nil, format(2, 16), media.EncodeOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	enc, err := tta.Codec{}.NewEncoder(ctx, format(2, 16), media.EncodeOptions{Frames: 100, FramesKnown: true})
	if err != nil {
		t.Fatal(err)
	}
	emit := func(media.Packet) error { return nil }
	if err := enc.Encode(random(2, 16, 101, 1), emit); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("too many frames: %v", err)
	}
	if err := enc.Encode(audio.Buffer[int32]{{40000, 0}, {0, 0}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("sample out of range: %v", err)
	}
	if err := enc.Encode(audio.Buffer[int32]{{1}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong plane count: %v", err)
	}
	if err := enc.Encode(audio.Buffer[float32]{{1}, {1}}, emit); !errors.Is(err, audio.ErrFormat) {
		t.Errorf("wrong block type: %v", err)
	}
	if err := enc.Encode(random(2, 16, 99, 1), emit); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(emit); !errors.Is(err, media.ErrFrameCount) {
		t.Errorf("short input: %v", err)
	}
}

func TestDecoderErrors(t *testing.T) {
	in := random(2, 16, 3000, 5)
	packets, s := encodeAll(t, format(2, 16), in, media.EncodeOptions{})
	dec, err := tta.Codec{}.NewDecoder(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dec.Close() }()
	emit := func(audio.Block) error { return nil }
	if f := dec.PCMFormat(); f.RateHz != 8000 || len(f.Layout) != 2 || f.Encoding.Bits != 16 {
		t.Errorf("PCMFormat %+v", f)
	}
	bad := bytes.Clone(packets[0].Data)
	bad[3] ^= 0x10
	if err := dec.Decode(media.Packet{Data: bad, PTS: 0, Duration: 3000}, emit); err == nil {
		t.Error("a frame with a wrong CRC decoded")
	}
	if err := dec.Decode(media.Packet{Data: []byte{1, 2, 3}}, emit); err == nil {
		t.Error("a short frame decoded")
	}
	// A frame cut short, with a CRC that is right for what is left.
	cut := packets[0].Data[:len(packets[0].Data)/2]
	cut = append(cut[:len(cut):len(cut)], 0, 0, 0, 0)
	sum := crc32.ChecksumIEEE(cut[:len(cut)-4])
	cut[len(cut)-4], cut[len(cut)-3], cut[len(cut)-2], cut[len(cut)-1] = byte(sum), byte(sum>>8), byte(sum>>16), byte(sum>>24)
	// The length then comes from the bit stream, as for any frame whose
	// length is wrong.
	if err := dec.Decode(media.Packet{Data: cut, PTS: 0, Duration: 3000}, emit); err != nil {
		t.Errorf("a frame cut to half: %v", err)
	}
	if _, err := (tta.Codec{}).NewDecoder(t.Context(), media.Stream{Codec: "flac", Config: s.Config}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("wrong codec: %v", err)
	}
	if _, err := (tta.Codec{}).NewDecoder(t.Context(), media.Stream{Codec: tta.ID, Config: s.Config[:10]}); err == nil {
		t.Error("a short configuration was accepted")
	}
	// A frame past the end of a stream whose length the header gives.
	h, _ := tta.ParseHeader(s.Config)
	h.Samples = 3000
	dec2, _ := tta.Codec{}.NewDecoder(t.Context(), media.Stream{Codec: tta.ID, Config: h.Append(nil)})
	defer func() { _ = dec2.Close() }()
	if err := dec2.Decode(media.Packet{Data: packets[0].Data, PTS: 8359 * 5, Duration: media.NoTime}, emit); err == nil {
		t.Error("a frame beyond the end decoded")
	}
}

func FuzzDecode(f *testing.F) {
	in := random(2, 16, 2000, 9)
	enc, _ := tta.Codec{}.NewEncoder(f.Context(), format(2, 16), media.EncodeOptions{})
	var first []byte
	_ = enc.Encode(in, func(media.Packet) error { return nil })
	_ = enc.Flush(func(p media.Packet) error { first = bytes.Clone(p.Data); return nil })
	f.Add(first, int64(2000))
	f.Add([]byte{0, 0, 0, 0, 0}, int64(1))
	s := enc.Stream()
	f.Fuzz(func(t *testing.T, data []byte, n int64) {
		dec, err := tta.Codec{}.NewDecoder(t.Context(), s)
		if err != nil {
			t.Skip()
		}
		defer func() { _ = dec.Close() }()
		if len(data) >= 4 {
			// Make the CRC right so the bit stream gets decoded.
			sum := crc32.ChecksumIEEE(data[:len(data)-4])
			data = bytes.Clone(data)
			data[len(data)-4], data[len(data)-3], data[len(data)-2], data[len(data)-1] = byte(sum), byte(sum>>8), byte(sum>>16), byte(sum>>24)
		}
		_ = dec.Decode(media.Packet{Data: data, PTS: 0, Duration: n}, func(audio.Block) error { return nil })
	})
}
