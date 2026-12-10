package aac_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	mediaaac "github.com/BeatGlow/audio/media/codec/aac"
	adtsmux "github.com/BeatGlow/audio/media/container/aac"
	"github.com/BeatGlow/audio/tag"
)

func f32(rate int, layout audio.Layout) audio.Format {
	return audio.Format{RateHz: rate, Layout: layout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}}
}

type sink interface {
	WriteFrames(audio.Buffer[float32]) (int, error)
}

func feed(s sink, pcm audio.Buffer[float32]) error {
	for start := 0; start < pcm.Frames(); start += 333 {
		end := min(start+333, pcm.Frames())
		part := make(audio.Buffer[float32], len(pcm))
		for ch := range part {
			part[ch] = pcm[ch][start:end]
		}
		if n, err := s.WriteFrames(part); err != nil || n != end-start {
			return fmt.Errorf("wrote %d of %d: %w", n, end-start, err)
		}
	}
	return nil
}

// An integer input is rejected by NewWriter[float32] for the type, not the codec.

func TestEncodeOverTheDeclaredCount(t *testing.T) {
	var out memFile
	w, err := media.NewWriter[float32](t.Context(), &out, adtsmux.Container{}, mediaaac.Codec{}, f32(44100, audio.MonoLayout), media.WithFrameCount(10))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteFrames(tone(1, 11, 0)); !errors.Is(err, media.ErrFrameCount) {
		t.Fatalf("over the count: %v", err)
	}
	_ = w.Abort()
}

func TestMuxerChecks(t *testing.T) {
	c := adtsmux.Container{}
	var out memFile
	m, err := c.NewMuxer(t.Context(), &out, media.MuxOptions{Metadata: tag.Metadata{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.WritePacket(media.Packet{Data: []byte{1}}); err == nil {
		t.Fatal("packet before AddStream")
	}
	for _, s := range []media.Stream{
		{Codec: "mp3"},
		{Codec: "aac", Config: []byte{0x12}}, // Truncated.
		{Codec: "aac", Config: []byte{0x2b, 0x11, 0x88, 0x00, 0x08}}, // Object type 5 (SBR).
		{Codec: "aac", Config: []byte{0x12, 0x00}},                   // Channel configuration 0.
		{Codec: "aac", Config: []byte{0x17, 0x90}},                   // 5-bit rate escape without a table index.
	} {
		if _, err := m.AddStream(s); err == nil {
			t.Errorf("AddStream accepted %+v", s)
		}
	}
	if _, err := m.AddStream(media.Stream{Codec: "aac", Config: []byte{0x12, 0x10}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddStream(media.Stream{Codec: "aac", Config: []byte{0x12, 0x10}}); err == nil {
		t.Fatal("second stream accepted")
	}
	if err := m.WritePacket(media.Packet{Data: make([]byte, 8185)}); err == nil {
		t.Fatal("oversized access unit accepted")
	}
	if err := m.WritePacket(media.Packet{Data: []byte{0xe0}}); err != nil {
		t.Fatal(err)
	}
	if want := []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x1f, 0xfc, 0xe0}; !bytes.Equal(out.buf, want) {
		t.Fatalf("frame % x, want % x", out.buf, want)
	}
	if err := m.Finish(nil); err != nil {
		t.Fatal(err)
	}
	if err := m.WritePacket(media.Packet{Data: []byte{0xe0}}); err == nil {
		t.Fatal("packet after Finish")
	}
}
