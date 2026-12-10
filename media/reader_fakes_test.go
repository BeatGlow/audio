package media_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// The fakes in this file stand in for real formats. A fake file is
// "RDFK", one scenario byte and anything else. The scenario holds the
// streams and packets the demuxer yields, so each test describes its own
// file. Packet data is little-endian uint16 samples, and the fake decoder
// emits them as signed 16-bit PCM, so a sample's value is its position on
// the decoded timeline when a test numbers its packets that way.

const (
	rdCodec      media.CodecID = "rd-pcm"
	rdFloatCodec media.CodecID = "rd-float"
)

type rdScenario struct {
	streams []media.Stream
	packets []media.Packet

	// grow lists streams a chained file adds before it returns the packet
	// at that index.
	grow map[int][]media.Stream

	seek    bool // Expose PacketSeeker.
	counter func(stream int) (int64, bool)
	meta    bool // Expose MetadataSource.
	direct  bool // Implement the capabilities on the demuxer itself.

	file    tag.Metadata
	updates map[int][]tag.Update // Reported before the packet at an index.

	errTracks bool

	mu     sync.Mutex
	input  media.Input
	opts   media.DemuxOptions
	seeks  []int64
	closed int
}

var (
	rdMu        sync.Mutex
	rdScenarios = map[byte]*rdScenario{}
	rdNext      byte
)

// newRDScenario registers a scenario and returns its file content.
func newRDScenario(s *rdScenario) []byte {
	rdMu.Lock()
	defer rdMu.Unlock()
	rdNext++
	rdScenarios[rdNext] = s
	return []byte("RDFK" + string([]byte{rdNext}))
}

func rdLookup(id byte) *rdScenario {
	rdMu.Lock()
	defer rdMu.Unlock()
	return rdScenarios[id]
}

// rdStream describes a mono stream at 1000 Hz with ticks of 1 ms.
func rdStream(config string) media.Stream {
	return media.Stream{
		Codec:    rdCodec,
		NativeID: "RD",
		Config:   []byte(config),
		Format:   audio.Format{RateHz: 1000, Layout: audio.MonoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}},
		TimeBase: 1000,
		Frames:   media.NoTime,
	}
}

// rdPackets makes count packets of per frames each. Sample values count up
// from first, and PTS is first plus the packet's start.
func rdPackets(stream, per, count, first int) []media.Packet {
	var packets []media.Packet
	for i := range count {
		data := make([]byte, per*2)
		for k := range per {
			binary.LittleEndian.PutUint16(data[2*k:], uint16(first+i*per+k))
		}
		packets = append(packets, media.Packet{
			Stream:   stream,
			Data:     data,
			PTS:      int64(first + i*per),
			Duration: int64(per),
			End:      media.NoTime,
			Sync:     true,
			Offset:   -1,
		})
	}
	return packets
}

// rdContainer is the fake container.
type rdContainer struct{}

func (rdContainer) Name() string         { return "rd-fake" }
func (rdContainer) Extensions() []string { return []string{".rdfk"} }

func (rdContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [5]byte
	n, err := r.ReadAt(head[:], 0)
	if n < len(head) {
		if err == nil || errors.Is(err, io.EOF) {
			return false, nil
		}
		return false, err
	}
	return string(head[:4]) == "RDFK", nil
}

func (rdContainer) NewDemuxer(_ context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	var head [5]byte
	if _, err := io.ReadFull(in.Reader, head[:]); err != nil {
		return nil, err
	}
	return newRDDemuxer(rdLookup(head[4]), in, o)
}

func newRDDemuxer(s *rdScenario, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if s == nil {
		return nil, errors.New("rd: unknown scenario")
	}
	if o.TrackSelected && s.errTracks {
		return nil, media.ErrTrackSelectionUnsupported
	}
	// Drain the rest of the input, as a demuxer scanning headers would.
	if _, err := io.Copy(io.Discard, in.Reader); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.input, s.opts = in, o
	s.mu.Unlock()
	d := &rdDemuxer{s: s, visible: slices.Clone(s.streams)}
	if s.direct {
		return rdFull{d}, nil
	}
	var out media.Demuxer = d
	if s.seek {
		out = rdSeekLayer{out, d}
	}
	if s.counter != nil {
		out = rdCountLayer{out, s.counter}
	}
	if s.meta {
		out = rdMetaLayer{out, d}
	}
	return out, nil
}

type rdDemuxer struct {
	s       *rdScenario
	visible []media.Stream
	index   int
	updates []tag.Update
}

func (d *rdDemuxer) Streams() []media.Stream { return slices.Clone(d.visible) }

func (d *rdDemuxer) ReadPacket() (media.Packet, error) {
	if d.index >= len(d.s.packets) {
		return media.Packet{}, io.EOF
	}
	if more, ok := d.s.grow[d.index]; ok {
		d.visible = append(d.visible, more...)
		delete(d.s.grow, d.index)
	}
	d.updates = append(d.updates, d.s.updates[d.index]...)
	p := d.s.packets[d.index]
	d.index++
	return p, nil
}

func (d *rdDemuxer) Close() error {
	d.s.mu.Lock()
	d.s.closed++
	d.s.mu.Unlock()
	return nil
}

func (d *rdDemuxer) seek(stream int, pts int64) (int64, error) {
	d.s.mu.Lock()
	d.s.seeks = append(d.s.seeks, pts)
	d.s.mu.Unlock()
	best := -1
	for i, p := range d.s.packets {
		if p.Stream == stream && p.Sync && p.PTS != media.NoTime && p.PTS <= pts {
			best = i
		}
	}
	if best < 0 {
		return 0, fmt.Errorf("rd: nothing at or before %d", pts)
	}
	d.index = best
	return d.s.packets[best].PTS, nil
}

// Layers add one capability each and expose the demuxer below through
// Unwrap, as a tag-skipping wrapper would.
type rdSeekLayer struct {
	media.Demuxer
	d *rdDemuxer
}

func (l rdSeekLayer) Unwrap() media.Demuxer { return l.Demuxer }
func (l rdSeekLayer) SeekPacket(stream int, pts int64) (int64, error) {
	return l.d.seek(stream, pts)
}

type rdCountLayer struct {
	media.Demuxer
	count func(int) (int64, bool)
}

func (l rdCountLayer) Unwrap() media.Demuxer            { return l.Demuxer }
func (l rdCountLayer) StreamLength(s int) (int64, bool) { return l.count(s) }

type rdMetaLayer struct {
	media.Demuxer
	d *rdDemuxer
}

func (l rdMetaLayer) Unwrap() media.Demuxer  { return l.Demuxer }
func (l rdMetaLayer) Metadata() tag.Metadata { return l.d.s.file }
func (l rdMetaLayer) TakeMetadataUpdates() []tag.Update {
	u := l.d.updates
	l.d.updates = nil
	return u
}

// rdFull implements every capability directly.
type rdFull struct{ *rdDemuxer }

func (f rdFull) SeekPacket(stream int, pts int64) (int64, error) { return f.seek(stream, pts) }
func (f rdFull) StreamLength(s int) (int64, bool) {
	if f.s.counter == nil {
		return 0, false
	}
	return f.s.counter(s)
}
func (f rdFull) Metadata() tag.Metadata { return f.s.file }
func (f rdFull) TakeMetadataUpdates() []tag.Update {
	u := f.updates
	f.updates = nil
	return u
}

// rdWrapContainer finds the real file after four bytes, through the
// nested open callback.
type rdWrapContainer struct{}

func (rdWrapContainer) Name() string         { return "rd-wrap" }
func (rdWrapContainer) Extensions() []string { return []string{".rdwp"} }

func (rdWrapContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [4]byte
	if n, _ := r.ReadAt(head[:], 0); n < 4 {
		return false, nil
	}
	return string(head[:]) == "RDWP", nil
}

func (rdWrapContainer) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	var head [4]byte
	if _, err := io.ReadFull(in.Reader, head[:]); err != nil {
		return nil, err
	}
	inner := in
	if in.RandomAccess() {
		section := io.NewSectionReader(in.At, 4, in.Size-4)
		inner = media.Input{Reader: section, At: section, Size: section.Size()}
	}
	return o.Open(ctx, inner)
}

// rdHandle is an input an input container recognizes without a probe.
type rdHandle struct{ io.Reader }

func (rdHandle) RDHandle() {}

type rdInputContainer struct{}

func (rdInputContainer) Name() string         { return "rd-input" }
func (rdInputContainer) Extensions() []string { return nil }

func (rdInputContainer) Probe(context.Context, io.ReaderAt, int64) (bool, error) {
	return false, nil
}

func (rdInputContainer) MatchInput(r io.Reader) bool {
	_, ok := r.(interface{ RDHandle() })
	return ok
}

func (rdInputContainer) NewDemuxer(_ context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	var head [5]byte
	if _, err := io.ReadFull(in.Reader, head[:]); err != nil {
		return nil, err
	}
	return newRDDemuxer(rdLookup(head[4]), in, o)
}

// rdCodecImpl decodes the fake packets. Stream.Config is a comma separated
// list of options.
//
//	x2         the decoder runs at twice the stream's TimeBase, as HE-AAC
//	lag        output trails by one packet and Flush drains it
//	split      each packet is emitted as two blocks
//	preroll=N  the decoder asks for N ticks of pre-roll
//	stereo     a second plane holds the negated samples
type rdCodecImpl struct {
	id   media.CodecID
	mu   sync.Mutex
	made []*rdDecoder
}

func (c *rdCodecImpl) ID() media.CodecID { return c.id }

func (c *rdCodecImpl) NewDecoder(_ context.Context, s media.Stream) (media.PacketDecoder, error) {
	d := &rdDecoder{codec: c, stream: s}
	for _, opt := range strings.Split(string(s.Config), ",") {
		switch {
		case opt == "x2":
			d.x2 = true
		case opt == "lag":
			d.lag = true
		case opt == "split":
			d.split = true
		case opt == "stereo":
			d.stereo = true
		case strings.HasPrefix(opt, "preroll="):
			_, _ = fmt.Sscanf(opt, "preroll=%d", &d.preroll)
		}
	}
	c.mu.Lock()
	c.made = append(c.made, d)
	c.mu.Unlock()
	return d, nil
}

type rdDecoder struct {
	codec                  *rdCodecImpl
	stream                 media.Stream
	x2, lag, split, stereo bool
	preroll                int64

	buf     audio.Buffer[int32]
	fbuf    audio.Buffer[float32]
	held    audio.Buffer[int32]
	resets  int
	flushes int
	closed  int
}

func (d *rdDecoder) PCMFormat() audio.Format {
	f := d.stream.Format.Clone()
	if d.x2 {
		f.RateHz *= 2
	}
	if d.stereo {
		f.Layout = audio.StereoLayout
	}
	if d.codec.id == rdFloatCodec {
		f.Encoding = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	}
	return f
}

func (d *rdDecoder) PreRoll() int64 { return d.preroll }

func (d *rdDecoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	n := len(p.Data) / 2
	channels := 1
	if d.stereo {
		channels = 2
	}
	frames := n
	if d.x2 {
		frames = 2 * n
	}
	value := func(i int) int32 {
		v := int32(binary.LittleEndian.Uint16(p.Data[2*i:]))
		return v
	}
	var blocks []audio.Block
	if d.codec.id == rdFloatCodec {
		d.fbuf = make(audio.Buffer[float32], channels)
		for ch := range d.fbuf {
			d.fbuf[ch] = make([]float32, frames)
			for i := range frames {
				src := i
				if d.x2 {
					src = i / 2
				}
				d.fbuf[ch][i] = float32(value(src)) / 32768
			}
		}
		return emit(d.fbuf)
	}
	d.buf = make(audio.Buffer[int32], channels)
	for ch := range d.buf {
		d.buf[ch] = make([]int32, frames)
		for i := range frames {
			src := i
			if d.x2 {
				src = i / 2
			}
			v := value(src)
			if ch == 1 {
				v = -v
			}
			d.buf[ch][i] = v
		}
	}
	if d.split && frames > 1 {
		half := frames / 2
		first, second := make(audio.Buffer[int32], channels), make(audio.Buffer[int32], channels)
		for ch := range d.buf {
			first[ch], second[ch] = d.buf[ch][:half], d.buf[ch][half:]
		}
		blocks = append(blocks, first, second)
	} else {
		blocks = append(blocks, d.buf)
	}
	for _, b := range blocks {
		if d.lag {
			if d.held != nil {
				if err := emit(d.held); err != nil {
					return err
				}
			}
			d.held = slices.Clone(b.(audio.Buffer[int32]))
			continue
		}
		if err := emit(b); err != nil {
			return err
		}
	}
	return nil
}

func (d *rdDecoder) Flush(emit func(audio.Block) error) error {
	d.flushes++
	if d.held != nil {
		held := d.held
		d.held = nil
		return emit(held)
	}
	return nil
}

func (d *rdDecoder) Reset() error { d.resets++; d.held = nil; return nil }
func (d *rdDecoder) Close() error { d.closed++; return nil }

var rdPCM = &rdCodecImpl{id: rdCodec}

func init() {
	media.RegisterContainer(rdInputContainer{})
	media.RegisterContainer(rdWrapContainer{})
	media.RegisterContainer(rdContainer{})
	media.RegisterCodec(rdPCM)
	media.RegisterCodec(&rdCodecImpl{id: rdFloatCodec})
	media.RegisterSequencer(rdSequencer{})
}

// rdSequencer recognizes "RDMD" and renders a ramp.
type rdSequencer struct{}

func (rdSequencer) Name() string         { return "rd-module" }
func (rdSequencer) Extensions() []string { return []string{".rdmd"} }

func (rdSequencer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [4]byte
	if n, _ := r.ReadAt(head[:], 0); n < 4 {
		return false, nil
	}
	return string(head[:]) == "RDMD", nil
}

func (rdSequencer) Load(_ context.Context, r io.Reader, o media.LoadOptions) (media.Module, error) {
	rdLoadOptions.Store(&o)
	if o.TrackSelected && o.Track > 1 {
		return nil, media.ErrTrackSelectionUnsupported
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	if len(data) < 5 {
		return nil, io.ErrUnexpectedEOF
	}
	// Byte 4 is the rate the renderer is stuck with, in hundreds of Hz.
	return rdModule{fixedRate: int(data[4]) * 100}, nil
}

// rdLoadOptions records the options of the last rdSequencer.Load.
var rdLoadOptions atomic.Pointer[media.LoadOptions]

type rdModule struct{ fixedRate int }

func (rdModule) Metadata() tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{{Namespace: "rd", Name: "TITLE", Values: []string{"module"}, Key: tag.Title}}, nil)
}

const rdModuleFrames = 480

func (m rdModule) NewSource(_ context.Context, rateHz int) (audio.Source[int32], error) {
	rate := 48000
	switch {
	case m.fixedRate != 0:
		rate = m.fixedRate
	case rateHz != 0:
		rate = rateHz
	}
	return &rdModuleSource{rate: rate, frames: rdModuleFrames * rate / 48000}, nil
}

type rdModuleSource struct {
	rate, frames int
	pos          int
}

func (s *rdModuleSource) PCMFormat() audio.Format {
	return audio.Format{RateHz: s.rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
}

func (s *rdModuleSource) ReadFrames(dst audio.Buffer[int32]) (int, error) {
	n := min(dst.Frames(), s.frames-s.pos)
	for i := range n {
		dst[0][i] = int32(s.pos + i)
		dst[1][i] = -int32(s.pos + i)
	}
	s.pos += n
	if s.pos == s.frames {
		return n, io.EOF
	}
	return n, nil
}

func (s *rdModuleSource) SeekFrame(frame int64) error {
	if frame < 0 || frame > int64(s.frames) {
		return fmt.Errorf("rd: bad frame %d", frame)
	}
	s.pos = int(frame)
	return nil
}

func (s *rdModuleSource) FrameCount() (int64, bool) { return int64(s.frames), true }

// readAll reads a reader to its end with ReadFrames in small chunks and
// returns the first plane.
func readAll[T audio.Sample](t *testing.T, r media.Reader[T]) ([]T, error) {
	t.Helper()
	var out []T
	channels := len(r.PCMFormat().Layout)
	buf := make(audio.Buffer[T], channels)
	for ch := range buf {
		buf[ch] = make([]T, 7)
	}
	for {
		n, err := r.ReadFrames(buf)
		out = append(out, buf[0][:n]...)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// blocks reads a reader to its end with NextBlock.
func blocks[T audio.Sample](t *testing.T, r media.Reader[T]) ([]T, error) {
	t.Helper()
	var out []T
	for {
		b, err := r.NextBlock()
		if len(b) > 0 {
			out = append(out, b[0]...)
		}
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
	}
}

// seq lists from, from+1, ... up to but not including to.
func seq[T audio.Sample](from, to int) []T {
	var out []T
	for i := from; i < to; i++ {
		out = append(out, T(i))
	}
	return out
}

func mustReader[T audio.Sample](t *testing.T, content []byte, o ...media.ReaderOption) media.Reader[T] {
	t.Helper()
	r, err := media.NewReader[T](context.Background(), bytes.NewReader(content), o...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// rdLookupLast returns the most recently created scenario.
func rdLookupLast() *rdScenario { return rdLookup(rdNext) }
