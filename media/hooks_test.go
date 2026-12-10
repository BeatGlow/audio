package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

const (
	rdRateCodec media.CodecID = "rd-rate"
	rdWideCodec media.CodecID = "rd-wide"
)

// rdRate is a codec that implements media.RateDecoder. It records the rates
// its decoders were opened at and reports the requested rate as its output.
type rdRate struct {
	rdCodecImpl
	mu    sync.Mutex
	rates []int
}

func (c *rdRate) NewDecoderAt(ctx context.Context, s media.Stream, rateHz int) (media.PacketDecoder, error) {
	dec, err := c.NewDecoder(ctx, s)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.rates = append(c.rates, rateHz)
	c.mu.Unlock()
	return &atRate{PacketDecoder: dec, rate: rateHz}, nil
}

type atRate struct {
	media.PacketDecoder
	rate int
}

func (d *atRate) PCMFormat() audio.Format {
	f := d.PacketDecoder.PCMFormat()
	f.RateHz = d.rate
	return f
}

// rdWide is a plain codec of the same kind that has no rate hook.
type rdWide struct{ rdCodecImpl }

// rdExpand is a one-bit codec whose packets expand to two bytes per byte.
type rdExpand struct{ id media.CodecID }

func (c rdExpand) ID() media.CodecID { return c.id }

func (rdExpand) ExpandDSD(dst []byte, s media.Stream, p media.Packet) ([]byte, error) {
	if len(p.Data) == 0 {
		return append(dst, 0x69, 0x69), nil
	}
	if p.Data[0] == 0xff {
		return nil, errors.New("rd: bad packet")
	}
	for _, b := range p.Data {
		dst = append(dst, b, ^b)
	}
	return dst, nil
}

var rateCodec = &rdRate{rdCodecImpl: rdCodecImpl{id: rdRateCodec}}

func init() {
	media.RegisterCodec(rateCodec)
	media.RegisterCodec(&rdWide{rdCodecImpl{id: rdWideCodec}})
	media.RegisterCodec(rdExpand{id: "rd-dst"})
}

func rateStream(codec media.CodecID) media.Stream {
	s := rdStream("")
	s.Codec = codec
	return s
}

func TestReaderUsesTheDecoderRateHook(t *testing.T) {
	scenario := func(codec media.CodecID) []byte {
		return newRDScenario(&rdScenario{
			streams: []media.Stream{rateStream(codec)},
			packets: rdPackets(0, 100, 3, 0),
		})
	}
	r := mustReader[float32](t, scenario(rdRateCodec), media.WithRateHz(2000))
	if got := r.PCMFormat().RateHz; got != 2000 {
		t.Fatalf("rate = %d", got)
	}
	n := 0
	for {
		b, err := r.NextBlock()
		n += b.Frames()
		if err != nil {
			break
		}
	}
	// The decoder made 2000 Hz PCM itself, so nothing was resampled.
	if n != 300 {
		t.Fatalf("frames = %d, want 300", n)
	}
	if len(rateCodec.rates) != 1 || rateCodec.rates[0] != 2000 {
		t.Fatalf("rates = %v", rateCodec.rates)
	}
	_ = r.Close()

	// Without a requested rate the plain constructor is used.
	r = mustReader[float32](t, scenario(rdRateCodec))
	if got := r.PCMFormat().RateHz; got != 1000 || len(rateCodec.rates) != 1 {
		t.Fatalf("rate = %d, rates = %v", got, rateCodec.rates)
	}
	_ = r.Close()

	// A codec without the hook is resampled by the reader.
	r = mustReader[float32](t, scenario(rdWideCodec), media.WithRateHz(2000))
	if got := r.PCMFormat().RateHz; got != 2000 {
		t.Fatalf("resampled rate = %d", got)
	}
	n = 0
	for {
		b, err := r.NextBlock()
		n += b.Frames()
		if err != nil {
			break
		}
	}
	if n < 590 || n > 610 {
		t.Fatalf("resampled frames = %d", n)
	}
	_ = r.Close()
}

func TestNewDSDSourceExpandsCodecs(t *testing.T) {
	stream := func(codec media.CodecID) media.Stream {
		return media.Stream{
			Codec: codec, NativeID: "X", TimeBase: 2822400, Frames: 32,
			DSD: &media.DSDFormat{RateHz: 2822400, Layout: audio.StereoLayout, SampleCount: 32},
		}
	}
	open := func(s media.Stream, packets []media.Packet) media.Demuxer {
		d, err := newRDDemuxer(&rdScenario{streams: []media.Stream{s}, packets: packets, seek: true},
			media.Input{Reader: bytes.NewReader(nil), Size: -1}, media.DemuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	packet := func(pts int64, data ...byte) media.Packet {
		return media.Packet{Data: data, PTS: pts, Duration: 8, End: media.NoTime, Sync: true, Offset: -1}
	}
	// Two channels, so four bytes per channel is eight bytes. The second
	// packet is empty and stands for silence.
	src, err := media.NewDSDSource(open(stream("rd-dst"), []media.Packet{
		packet(0, 1, 2), packet(8), packet(16, 3, 4), packet(24, 5, 6),
	}), 0)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(src)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{1, ^byte(1), 2, ^byte(2), 0x69, 0x69, 3, ^byte(3), 4, ^byte(4), 5, ^byte(5), 6, ^byte(6)}
	want = want[:8]
	if !bytes.Equal(got, want) {
		t.Fatalf("data = %v, want %v", got, want)
	}
	if _, ok := src.(io.Seeker); !ok {
		t.Fatal("an expanded source over a seekable demuxer seeks")
	}

	// A packet the codec cannot expand ends the source with its error.
	src, err = media.NewDSDSource(open(stream("rd-dst"), []media.Packet{packet(0, 0xff)}), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(src); err == nil {
		t.Fatal("bad packet read without error")
	}

	// Any other codec is not DSD.
	for _, codec := range []media.CodecID{"", "rd-pcm", "unregistered"} {
		if _, err := media.NewDSDSource(open(stream(codec), nil), 0); !errors.Is(err, media.ErrUnsupported) {
			t.Fatalf("codec %q: err = %v", codec, err)
		}
	}
}
