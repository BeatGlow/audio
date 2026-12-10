package ima4_test

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	aiffkernel "github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/ima4"
)

func signal(channels, frames int) audio.Buffer[int32] {
	out := make(audio.Buffer[int32], channels)
	for ch := range out {
		out[ch] = make([]int32, frames)
		for i := range out[ch] {
			v := 12000*math.Sin(float64(i)*0.05*float64(ch+1)) + 6000*math.Sin(float64(i)*0.31)
			out[ch][i] = int32(v) + int32((i*7919+ch)%301) - 150
		}
	}
	return out
}

func fakeIMA4(channels, groupsPerPacket int, payload []byte) []byte {
	unit := channels * ima4.BytesPerChannelPacket
	return fakeFile(fakeHeader{
		codec: ima4.ID, channels: channels, rate: 44100,
		encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		packet:   groupsPerPacket * unit, unit: unit, unitFrames: ima4.FramesPerChannelPacket,
	}, payload)
}

// referencePayload encodes each group of 64 frames with the packet kernel,
// padding the last group with silence, and returns the packet bytes in
// stream order.
func referencePayload(input audio.Buffer[int32]) []byte {
	groups := (input.Frames() + ima4.FramesPerChannelPacket - 1) / ima4.FramesPerChannelPacket
	out := make([]byte, groups*len(input)*ima4.BytesPerChannelPacket)
	for g := range groups {
		view := make(audio.Buffer[int32], len(input))
		for ch := range view {
			view[ch] = make([]int32, ima4.FramesPerChannelPacket)
			copy(view[ch], input[ch][min(g*ima4.FramesPerChannelPacket, input.Frames()):min((g+1)*ima4.FramesPerChannelPacket, input.Frames())])
		}
		at := g * len(input) * ima4.BytesPerChannelPacket
		aiffkernel.EncodeIMA4Packets(out[at:at+len(input)*ima4.BytesPerChannelPacket], view)
	}
	return out
}

func TestRegistered(t *testing.T) {
	c, ok := media.LookupCodec(ima4.ID)
	if !ok {
		t.Fatal("ima4 is not registered")
	}
	if _, ok := c.(media.DecodeCodec); !ok {
		t.Error("no decoder")
	}
	if _, ok := c.(media.EncodeCodec); !ok {
		t.Error("no encoder")
	}
	if ima4.ID != "ima4" || ima4.BytesPerChannelPacket != 34 || ima4.FramesPerChannelPacket != 64 {
		t.Error("constants changed")
	}
}

func TestDecodeMatchesKernel(t *testing.T) {
	payload := referencePayload(signal(2, 64*40))
	r := newReader[int32](t, fakeIMA4(2, 5, payload))
	got := drain[int32](t, r)
	for g := range 40 {
		for ch := range 2 {
			var want [ima4.FramesPerChannelPacket]int32
			at := g*2*ima4.BytesPerChannelPacket + ch*ima4.BytesPerChannelPacket
			if err := aiffkernel.DecodeIMA4Packet(want[:], payload[at:at+ima4.BytesPerChannelPacket]); err != nil {
				t.Fatal(err)
			}
			for i, v := range want {
				if got[ch][g*ima4.FramesPerChannelPacket+i] != v {
					t.Fatalf("group %d channel %d frame %d = %d, kernel %d", g, ch, g, got[ch][g*ima4.FramesPerChannelPacket+i], v)
				}
			}
		}
	}
	if f := r.PCMFormat(); f.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
		t.Errorf("format = %+v", f)
	}
}

func TestDecodeRejectsBadPackets(t *testing.T) {
	c, _ := media.LookupCodec(ima4.ID)
	d, err := c.(media.DecodeCodec).NewDecoder(ctx, media.Stream{Format: audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(2, 0)}})
	if err != nil {
		t.Fatal(err)
	}
	sink := func(audio.Block) error { return nil }
	if err := d.Decode(media.Packet{Data: make([]byte, 68+1)}, sink); err == nil {
		t.Error("partial group accepted")
	}
	bad := make([]byte, 68)
	bad[1] = 0x7f // Step index 127 is outside the table.
	if err := d.Decode(media.Packet{Data: bad}, sink); err == nil {
		t.Error("bad step index accepted")
	}
}

func TestEncodeMatchesKernel(t *testing.T) {
	// 64*70+17 frames: more than one full packet and a padded last group.
	for _, frames := range []int{64 * 70 * 2, 64*70 + 17, 5, 64, 64 * 64} {
		for _, channels := range []int{1, 2, 3} {
			t.Run(fmt.Sprintf("%dch/%dframes", channels, frames), func(t *testing.T) {
				input := signal(channels, frames)
				want := referencePayload(input)
				format := audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(channels, 0),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
				codec, _ := media.LookupCodec(ima4.ID)
				w, err := media.NewWriter[int32](ctx, io.Discard, fakeContainer{}, codec.(media.EncodeCodec), format,
					media.WithFrameCount(int64(frames)))
				if err != nil {
					t.Fatal(err)
				}
				for off := 0; off < frames; off += 777 {
					end := min(off+777, frames)
					view := make(audio.Buffer[int32], channels)
					for ch := range view {
						view[ch] = input[ch][off:end]
					}
					if _, err := w.WriteFrames(view); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.Close(); err != nil {
					t.Fatal(err)
				}
				if got := lastMux.payload(); !bytes.Equal(got, want) {
					t.Fatalf("payload is %d bytes and differs from the kernel's %d", len(got), len(want))
				}
				groups := (frames + 63) / 64
				pad := groups*64 - frames
				var pts int64
				for i, p := range lastMux.packets {
					last := i == len(lastMux.packets)-1
					if p.pts != pts || int(p.duration/64)*channels*ima4.BytesPerChannelPacket != len(p.data) {
						t.Fatalf("packet %d: pts %d duration %d bytes %d", i, p.pts, p.duration, len(p.data))
					}
					if !last && p.duration != 64*64 || !last && p.trimEnd != 0 {
						t.Fatalf("packet %d: duration %d trim %d", i, p.duration, p.trimEnd)
					}
					if last && int(p.trimEnd) != pad {
						t.Fatalf("last packet trim = %d, want %d", p.trimEnd, pad)
					}
					pts += p.duration
				}
				if int(pts) != groups*64 {
					t.Fatalf("packets cover %d frames, want %d", pts, groups*64)
				}
				if lastMux.stream.Frames != int64(frames) || lastMux.last.Frames != int64(frames) {
					t.Fatalf("stream frames = %d then %d", lastMux.stream.Frames, lastMux.last.Frames)
				}
			})
		}
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	input := signal(2, 64*10+9)
	codec, _ := media.LookupCodec(ima4.ID)
	format := audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(2, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
	enc, err := codec.(media.EncodeCodec).NewEncoder(ctx, format, media.EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var payload []byte
	emit := func(p media.Packet) error { payload = append(payload, p.Data...); return nil }
	if err := enc.Encode(input, emit); err != nil {
		t.Fatal(err)
	}
	if err := enc.Flush(emit); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(payload, referencePayload(input)) {
		t.Fatal("packets differ from the kernel")
	}
	if enc.Stream().Frames != int64(input.Frames()) {
		t.Fatalf("final frames = %d", enc.Stream().Frames)
	}
}

func TestEncoderRejectsWrongInput(t *testing.T) {
	codec, _ := media.LookupCodec(ima4.ID)
	f24 := audio.Format{RateHz: 44100, Layout: audio.LayoutFromMask(1, 0), Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	if _, err := codec.(media.EncodeCodec).NewEncoder(ctx, f24, media.EncodeOptions{}); err == nil {
		t.Error("24-bit input accepted")
	}
}

func BenchmarkDecode(b *testing.B) {
	cur := fakeIMA4(2, 64, referencePayload(signal(2, 1<<18)))
	b.SetBytes(1 << 20)
	b.ReportAllocs()
	for b.Loop() {
		r := newReader[int32](b, cur)
		count[int32](b, r)
		_ = r.Close()
	}
}
