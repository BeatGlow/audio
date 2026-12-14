package mp3_test

import (
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	mp3core "github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/mp3"
)

func registered(t *testing.T) media.Codec {
	t.Helper()
	c, ok := media.LookupCodec(mp3.ID)
	if !ok {
		t.Fatal("codec mp3 is not registered")
	}
	return c
}

func stereo(rate int) audio.Format {
	return audio.Format{
		RateHz: rate, Layout: audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}
}

func stream(f audio.Format) media.Stream {
	return media.Stream{Codec: mp3.ID, Format: f, TimeBase: f.RateHz, Frames: media.NoTime}
}

// fileFrames splits an MP3 file without a leading tag into its frames.
func fileFrames(t testing.TB, data []byte) [][]byte {
	t.Helper()
	var out [][]byte
	for len(data) > mp3core.HeaderSize && mp3core.IsLayerIIIHeader(data) {
		info, _, err := mp3core.Parse(data, 0)
		if err != nil || info.Bytes > len(data) {
			break
		}
		out = append(out, data[:info.Bytes])
		data = data[info.Bytes:]
	}
	return out
}

// mainDataBegin reads the reservoir back pointer of an MPEG-1 frame.
func mainDataBegin(frame []byte) int {
	at := mp3core.HeaderSize
	if frame[1]&1 == 0 {
		at += 2
	}
	return int(frame[at])<<1 | int(frame[at+1])>>7
}

// withMainDataBegin returns a copy of an MPEG-1 frame with its 9-bit
// main_data_begin set to v.
func withMainDataBegin(frame []byte, v int) []byte {
	out := slices.Clone(frame)
	at := mp3core.HeaderSize
	if out[1]&1 == 0 {
		at += 2
	}
	out[at] = byte(v >> 1)
	out[at+1] = out[at+1]&0x7f | byte(v&1)<<7
	return out
}

func decodeAll(t *testing.T, d media.PacketDecoder, frames [][]byte) [][]float32 {
	t.Helper()
	var out [][]float32
	for _, f := range frames {
		err := d.Decode(media.Packet{Data: f}, func(b audio.Block) error {
			buf := b.(audio.Buffer[float32])
			out = append(out, slices.Clone(buf[0]))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestRegistration(t *testing.T) {
	c := registered(t)
	if c.ID() != "mp3" {
		t.Fatalf("ID %q", c.ID())
	}
	if _, ok := c.(media.DecodeCodec); !ok {
		t.Error("cannot decode")
	}
	if _, ok := c.(media.EncodeCodec); !ok {
		t.Error("cannot encode")
	}
	if (mp3.Codec{}).ID() != mp3.ID {
		t.Error("Codec has another ID")
	}
}

func TestNewDecoderChecksTheStream(t *testing.T) {
	c := registered(t).(media.DecodeCodec)
	if _, err := c.NewDecoder(nil, stream(stereo(44100))); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	six := audio.Format{RateHz: 44100, Layout: audio.Surround51Layout, Encoding: stereo(44100).Encoding}
	for name, s := range map[string]media.Stream{
		"no format":  {Codec: mp3.ID},
		"no rate":    stream(audio.Format{Layout: audio.StereoLayout}),
		"six planes": stream(six),
	} {
		if _, err := c.NewDecoder(t.Context(), s); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d, err := c.NewDecoder(t.Context(), stream(audio.Format{RateHz: 22050, Layout: audio.MonoLayout}))
	if err != nil {
		t.Fatal(err)
	}
	f := d.PCMFormat()
	if f.RateHz != 22050 || len(f.Layout) != 1 || f.Encoding != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
		t.Errorf("format %+v", f)
	}
	if got := d.(media.PreRoller).PreRoll(); got != 12*576 {
		t.Errorf("pre-roll at 22.05 kHz is %d", got)
	}
	d44, _ := c.NewDecoder(t.Context(), stream(stereo(44100)))
	if got := d44.(media.PreRoller).PreRoll(); got != 12*1152 {
		t.Errorf("pre-roll at 44.1 kHz is %d", got)
	}
	if d.Flush(nil) != nil || d.Reset() != nil || d.Close() != nil {
		t.Error("flush, reset or close failed")
	}
}

func TestDecodeRejectsBadPackets(t *testing.T) {
	c := registered(t).(media.DecodeCodec)
	d, err := c.NewDecoder(t.Context(), stream(audio.Format{RateHz: 44100, Layout: audio.MonoLayout}))
	if err != nil {
		t.Fatal(err)
	}
	noEmit := func(audio.Block) error { t.Error("a bad packet produced audio"); return nil }
	good := make([]byte, 417)
	copy(good, "\xff\xfb\x90\xc0")
	for name, data := range map[string][]byte{
		"empty":         nil,
		"short":         {0xff, 0xfb},
		"no sync":       withByte(good, 0, 0x12),
		"short body":    good[:200],
		"other rate":    withByte(good, 2, 0x94), // 48 kHz
		"other channel": withByte(good, 3, 0x00), // stereo
	} {
		if err := d.Decode(media.Packet{Data: data}, noEmit); !errors.Is(err, mp3.ErrCorruptStream) && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var frames int
	err = d.Decode(media.Packet{Data: good}, func(b audio.Block) error {
		frames += b.Frames()
		return nil
	})
	if err != nil || frames != 1152 {
		t.Errorf("a good frame after the bad ones: %d frames, %v", frames, err)
	}
	emitErr := errors.New("sink failed")
	if err := d.Decode(media.Packet{Data: good}, func(audio.Block) error { return emitErr }); !errors.Is(err, emitErr) {
		t.Errorf("emit error: %v", err)
	}
}

func withByte(b []byte, at int, v byte) []byte {
	out := append([]byte(nil), b...)
	out[at] = v
	return out
}

func TestSeekWarmUpRebuildsTheReservoir(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "mp3-left-44100.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	frames := fileFrames(t, data)
	start := -1
	for i, f := range frames {
		if i > 3 && mainDataBegin(f) > 0 {
			start = i
			break
		}
	}
	if start < 0 {
		t.Skip("the fixture never reads back into the reservoir")
	}
	c := registered(t).(media.DecodeCodec)
	open := func() media.PacketDecoder {
		d, err := c.NewDecoder(t.Context(), stream(stereo(44100)))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	full := decodeAll(t, open(), frames)

	// After a Reset the frame plays as silence and the stream recovers.
	d := open()
	if err := d.Reset(); err != nil {
		t.Fatal(err)
	}
	checkWarmUp(t, decodeAll(t, d, frames[start:]), full[start:])
}

// A new decoder that joins a live stream at a frame whose main data begins
// in the reservoir, as an Icecast listener does, plays silence until the
// reservoir fills and then decodes the stream exactly.
func TestJoinMidStreamRebuildsTheReservoir(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "mp3-left-44100.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	frames := fileFrames(t, data)
	c := registered(t).(media.DecodeCodec)
	open := func() media.PacketDecoder {
		d, err := c.NewDecoder(t.Context(), stream(stereo(44100)))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	full := decodeAll(t, open(), frames)
	joins := 0
	for start, f := range frames {
		if start == 0 || mainDataBegin(f) == 0 {
			continue
		}
		joins++
		checkWarmUp(t, decodeAll(t, open(), frames[start:]), full[start:])
	}
	if joins == 0 {
		t.Fatal("the fixture never reads back into the reservoir")
	}
}

// Once a frame has decoded, a frame that reaches further back than the
// reservoir holds is still corrupt.
func TestReservoirMissAfterDecodeIsCorrupt(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "mp3-left-44100.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	frames := fileFrames(t, data)
	d, err := registered(t).(media.DecodeCodec).NewDecoder(t.Context(), stream(stereo(44100)))
	if err != nil {
		t.Fatal(err)
	}
	noEmit := func(audio.Block) error { return nil }
	if err := d.Decode(media.Packet{Data: frames[0]}, noEmit); err != nil {
		t.Fatal(err)
	}
	// Point main_data_begin, the first 9 bits of the side information, at
	// 511 bytes back: more than one frame of main data can supply.
	bad := withMainDataBegin(frames[1], 511)
	if err := d.Decode(media.Packet{Data: bad}, noEmit); !errors.Is(err, mp3.ErrCorruptStream) {
		t.Fatalf("a reservoir miss after a decoded frame: %v, want ErrCorruptStream", err)
	}
}

// checkWarmUp checks a decode that started inside the reservoir: one block
// per frame, the first silent, and all but the first four equal to the
// continuous decode.
func checkWarmUp(t *testing.T, got, full [][]float32) {
	t.Helper()
	if len(got) != len(full) {
		t.Fatalf("%d blocks, want %d", len(got), len(full))
	}
	for _, v := range got[0] {
		if v != 0 {
			t.Fatal("the first frame is not silence")
		}
	}
	// Two frames after the first decodable one, the output is exact.
	exact := 0
	for i := len(got) - 1; i >= 0 && slices.Equal(got[i], full[i]); i-- {
		exact++
	}
	if exact < len(got)-4 {
		t.Errorf("only the last %d of %d frames equal the continuous decode", exact, len(got))
	}
}

func TestEncoder(t *testing.T) {
	c := mp3.Codec{BitrateKbps: 128}
	pcm := audio.Buffer[float32]{make([]float32, 5000), make([]float32, 5000)}
	for i := range pcm[0] {
		pcm[0][i] = float32(0.5 * math.Sin(float64(i)*0.05))
	}
	t.Run("stream and packets", func(t *testing.T) {
		e, err := c.NewEncoder(t.Context(), stereo(44100), media.EncodeOptions{Frames: 5000, FramesKnown: true})
		if err != nil {
			t.Fatal(err)
		}
		s := e.Stream()
		if s.Codec != "mp3" || s.PreSkip != 1057 || s.Frames != 5000 || s.TimeBase != 44100 || len(s.Config) != 0 {
			t.Fatalf("stream %+v", s)
		}
		var packets []media.Packet
		var sizes []int
		emit := func(p media.Packet) error {
			packets = append(packets, p)
			sizes = append(sizes, len(p.Data))
			if !mp3core.IsLayerIIIHeader(p.Data) {
				t.Errorf("packet %d is not a frame", len(packets))
			}
			return nil
		}
		if err := e.Encode(pcm, emit); err != nil {
			t.Fatal(err)
		}
		if err := e.Flush(emit); err != nil {
			t.Fatal(err)
		}
		if len(packets) != 6 { // 5 frames hold the input, one more drains the filterbank.
			t.Fatalf("%d packets", len(packets))
		}
		for i, p := range packets {
			if p.PTS != int64(i)*1152 || p.Duration != 1152 || !p.Sync || p.Offset != -1 || p.End != media.NoTime {
				t.Errorf("packet %d: %+v", i, p)
			}
		}
		if f := e.Stream().Frames; f != 5000 {
			t.Errorf("final Frames %d", f)
		}
		if err := e.Flush(emit); err != nil || e.Close() != nil {
			t.Errorf("second flush or close: %v", err)
		}
		if err := e.Encode(pcm, emit); err == nil {
			t.Error("encoding after Flush succeeded")
		}
	})
	t.Run("unknown length", func(t *testing.T) {
		e, err := c.NewEncoder(t.Context(), stereo(48000), media.EncodeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if f := e.Stream().Frames; f != media.NoTime {
			t.Errorf("Frames %d before input", f)
		}
		emit := func(media.Packet) error { return nil }
		_ = e.Encode(pcm, emit)
		_ = e.Flush(emit)
		if f := e.Stream().Frames; f != 5000 {
			t.Errorf("Frames %d after Flush", f)
		}
	})
	t.Run("rejects", func(t *testing.T) {
		emit := func(media.Packet) error { return nil }
		if _, err := c.NewEncoder(nil, stereo(44100), media.EncodeOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
			t.Errorf("nil context: %v", err)
		}
		ints := stereo(44100)
		ints.Encoding = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
		six := audio.Format{RateHz: 44100, Layout: audio.Surround51Layout, Encoding: stereo(44100).Encoding}
		for name, f := range map[string]audio.Format{"integers": ints, "six channels": six, "22.05 kHz": stereo(22050)} {
			if _, err := c.NewEncoder(t.Context(), f, media.EncodeOptions{}); !errors.Is(err, audio.ErrFormat) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if _, err := (mp3.Codec{BitrateKbps: 100}).NewEncoder(t.Context(), stereo(44100), media.EncodeOptions{}); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("bitrate 100: %v", err)
		}
		for _, n := range []int64{0, -1, math.MaxInt64} {
			if _, err := c.NewEncoder(t.Context(), stereo(44100), media.EncodeOptions{Frames: n, FramesKnown: true}); !errors.Is(err, media.ErrFrameCount) {
				t.Errorf("declared %d: %v", n, err)
			}
		}
		e, _ := c.NewEncoder(t.Context(), stereo(44100), media.EncodeOptions{})
		if err := e.Flush(emit); !errors.Is(err, media.ErrFrameCount) {
			t.Errorf("flush without input: %v", err)
		}
		e, _ = c.NewEncoder(t.Context(), stereo(44100), media.EncodeOptions{})
		if err := e.Encode(audio.Buffer[int32]{{1}, {1}}, emit); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("an int32 block: %v", err)
		}
		bad := audio.Buffer[float32]{{2}, {0}}
		if err := e.Encode(bad, emit); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("a sample out of range: %v", err)
		}
	})
	t.Run("sink failure", func(t *testing.T) {
		e, _ := c.NewEncoder(t.Context(), stereo(44100), media.EncodeOptions{})
		failure := errors.New("sink failed")
		if err := e.Encode(pcm, func(media.Packet) error { return failure }); !errors.Is(err, failure) {
			t.Errorf("encode: %v", err)
		}
	})
}
