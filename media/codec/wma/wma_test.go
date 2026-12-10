package wma_test

import (
	"bytes"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/wma"
	_ "github.com/BeatGlow/audio/media/container/asf"
)

func demux(t testing.TB, name string) (media.Demuxer, media.Stream) {
	t.Helper()
	data, err := os.ReadFile("../../../testdata/" + name + ".wma")
	if err != nil {
		t.Fatal(err)
	}
	var c media.DemuxContainer
	for _, k := range media.Containers() {
		if k.Name() == "asf" {
			c = k.(media.DemuxContainer)
		}
	}
	d, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d, d.Streams()[0]
}

func TestRegistered(t *testing.T) {
	c, ok := media.LookupCodec(wma.ID)
	if !ok || c.ID() != "wma" {
		t.Fatal("codec is not registered")
	}
	if _, ok := c.(media.EncodeCodec); ok {
		t.Fatal("the codec encodes")
	}
}

func TestPreRoll(t *testing.T) {
	for name, cold := range map[string]bool{
		"wma-standard-v1": true, "wma-standard-v2": true, "wma-standard-reservoir": true,
		"wma-standard-variable-asf": true,
		"wma-standard-noise":        false, "wma-pro-51-long": false,
		"wma-voice-8k": false, "wma-lossless-16-trim": false,
	} {
		_, s := demux(t, name)
		dec, err := wma.Codec{}.NewDecoder(t.Context(), s)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got := dec.(media.PreRoller).PreRoll()
		if cold && got != 0 || !cold && got < math.MaxInt32 {
			t.Errorf("%s: pre-roll %d", name, got)
		}
		_ = dec.Close()
	}
}

// collect decodes up to n packets and returns the PCM.
func collect(t *testing.T, dec media.PacketDecoder, d media.Demuxer, n int) [][]float32 {
	t.Helper()
	var out [][]float32
	emit := func(b audio.Block) error {
		buf := b.(audio.Buffer[float32])
		if out == nil {
			out = make([][]float32, len(buf))
		}
		for ch := range buf {
			out[ch] = append(out[ch], buf[ch]...)
		}
		return nil
	}
	for range n {
		p, err := d.ReadPacket()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := dec.Decode(p, emit); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// TestReset checks that a reset decoder starts over: the same packets give
// the same samples.
func TestReset(t *testing.T) {
	for _, name := range []string{"wma-standard-v2", "wma-standard-noise", "wma-standard-reservoir", "wma-voice-8k", "wma-pro-51-long"} {
		d, s := demux(t, name)
		dec, err := wma.Codec{}.NewDecoder(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		first := collect(t, dec, d, 6)
		if _, err := d.(media.PacketSeeker).SeekPacket(0, 0); err != nil {
			t.Fatal(err)
		}
		if err := dec.Reset(); err != nil {
			t.Fatal(err)
		}
		second := collect(t, dec, d, 6)
		if len(first) == 0 || !slices.EqualFunc(first, second, slices.Equal[[]float32]) {
			t.Errorf("%s: %d and %d frames after a reset", name, len(first[0]), len(second[0]))
		}
		if err := dec.Close(); err != nil {
			t.Fatal(err)
		}
		if err := dec.Decode(media.Packet{}, nil); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s: decode after close: %v", name, err)
		}
		if err := dec.Flush(nil); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("%s: flush after close: %v", name, err)
		}
	}
}

func TestErrors(t *testing.T) {
	_, s := demux(t, "wma-standard-v2")
	if _, err := (wma.Codec{}).NewDecoder(nil, s); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	short := s
	short.Config = []byte{0x61}
	if _, err := (wma.Codec{}).NewDecoder(t.Context(), short); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("short config: %v", err)
	}
	odd := s
	odd.Config = slices.Clone(s.Config)
	odd.Config[0], odd.Config[1] = 0x55, 0x00
	if _, err := (wma.Codec{}).NewDecoder(t.Context(), odd); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("unknown format tag: %v", err)
	}
	_, low := demux(t, "wma-pro-low-rate")
	if _, err := (wma.Codec{}).NewDecoder(t.Context(), low); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("low-rate Pro: %v", err)
	}
	dec, err := (wma.Codec{}).NewDecoder(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dec.Close() }()
	if err := dec.Decode(media.Packet{Data: []byte{1, 2, 3}}, func(audio.Block) error { return nil }); err == nil {
		t.Error("decoded a block of the wrong size")
	}
}
