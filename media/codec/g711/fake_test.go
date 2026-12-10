package g711_test

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// The fake container "FAKE" holds one stream and no index. Its header is
// the magic, the codec ID length and bytes, the channel count, the rate, the
// encoding kind and valid bits, the packet size in bytes, the size of one
// unit in bytes and the frames in one unit. A unit is a frame for PCM and
// G.711 and a group for IMA4. The payload follows.

type fakeHeader struct {
	codec      media.CodecID
	channels   int
	rate       int
	encoding   audio.Encoding
	packet     int // Bytes in a packet, a multiple of unit.
	unit       int // Bytes in one unit.
	unitFrames int
}

func (h fakeHeader) bytes() []byte {
	le := binary.LittleEndian
	b := []byte("FAKE")
	b = append(b, byte(len(h.codec)))
	b = append(b, h.codec...)
	b = append(b, byte(h.channels))
	b = le.AppendUint32(b, uint32(h.rate))
	b = append(b, byte(h.encoding.Kind), byte(h.encoding.Bits))
	b = le.AppendUint32(b, uint32(h.packet))
	b = le.AppendUint32(b, uint32(h.unit))
	return le.AppendUint32(b, uint32(h.unitFrames))
}

// readFakeHeader reads the header from r and returns it with its length.
func readFakeHeader(r io.Reader) (fakeHeader, int, error) {
	var h fakeHeader
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil || string(head[:4]) != "FAKE" {
		return h, 0, errors.New("fake: bad header")
	}
	id := make([]byte, head[4])
	var rest [19]byte
	if _, err := io.ReadFull(r, id); err != nil {
		return h, 0, err
	}
	if _, err := io.ReadFull(r, rest[:]); err != nil {
		return h, 0, err
	}
	h.codec = media.CodecID(id)
	h.channels = int(rest[0])
	h.rate = int(binary.LittleEndian.Uint32(rest[1:]))
	h.encoding = audio.Encoding{Kind: audio.Kind(rest[5]), Bits: int(rest[6])}
	h.packet = int(binary.LittleEndian.Uint32(rest[7:]))
	h.unit = int(binary.LittleEndian.Uint32(rest[11:]))
	h.unitFrames = int(binary.LittleEndian.Uint32(rest[15:]))
	return h, 5 + len(id) + len(rest), nil
}

// fakeFile makes a file around a payload.
func fakeFile(h fakeHeader, payload []byte) []byte {
	return append(h.bytes(), payload...)
}

type fakeContainer struct{}

var fakeOnce sync.Once

func registerFake() {
	fakeOnce.Do(func() { media.RegisterContainer(fakeContainer{}) })
}

func (fakeContainer) Name() string               { return "fake" }
func (fakeContainer) Extensions() []string       { return []string{".fake"} }
func (fakeContainer) Accepts(media.CodecID) bool { return true }

func (fakeContainer) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var magic [4]byte
	n, _ := r.ReadAt(magic[:], 0)
	return n == 4 && string(magic[:]) == "FAKE", nil
}

func (fakeContainer) NewDemuxer(_ context.Context, in media.Input, _ media.DemuxOptions) (media.Demuxer, error) {
	h, n, err := readFakeHeader(in.Reader)
	if err != nil {
		return nil, err
	}
	if in.Size < 0 {
		return nil, errors.New("fake: needs a sized input")
	}
	return &fakeDemuxer{h: h, r: in.Reader, left: int(in.Size) - n, units: (int(in.Size) - n) / h.unit}, nil
}

type fakeDemuxer struct {
	h     fakeHeader
	r     io.Reader
	left  int // Payload bytes not yet read.
	units int
	at    int // Units read.
	buf   []byte
}

func (d *fakeDemuxer) Streams() []media.Stream {
	return []media.Stream{{
		Codec: d.h.codec,
		Format: audio.Format{
			RateHz:   d.h.rate,
			Layout:   audio.LayoutFromMask(d.h.channels, 0),
			Encoding: d.h.encoding,
		},
		TimeBase: d.h.rate,
		Frames:   int64(d.units * d.h.unitFrames),
	}}
}

func (d *fakeDemuxer) ReadPacket() (media.Packet, error) {
	if d.left < d.h.unit {
		return media.Packet{}, io.EOF
	}
	n := min(d.h.packet, d.left/d.h.unit*d.h.unit)
	if cap(d.buf) < n {
		d.buf = make([]byte, n)
	}
	if _, err := io.ReadFull(d.r, d.buf[:n]); err != nil {
		return media.Packet{}, err
	}
	p := media.Packet{
		Data:     d.buf[:n],
		PTS:      int64(d.at * d.h.unitFrames),
		Duration: int64(n / d.h.unit * d.h.unitFrames),
		End:      media.NoTime,
		Sync:     true,
		Offset:   -1,
	}
	d.left -= n
	d.at += n / d.h.unit
	return p, nil
}

func (d *fakeDemuxer) Close() error { return nil }

// fakePacket is a packet the fake muxer received.
type fakePacket struct {
	data               []byte
	pts, duration      int64
	trimStart, trimEnd int64
}

// fakeMux collects what an encoder emits and writes it as a fake file.
type fakeMux struct {
	w       io.Writer
	stream  media.Stream
	packets []fakePacket
	last    media.Stream
}

var lastMux *fakeMux

func (fakeContainer) NewMuxer(_ context.Context, w io.Writer, _ media.MuxOptions) (media.Muxer, error) {
	lastMux = &fakeMux{w: w}
	return lastMux, nil
}

func (m *fakeMux) AddStream(s media.Stream) (int, error) { m.stream = s; return 0, nil }

func (m *fakeMux) WritePacket(p media.Packet) error {
	m.packets = append(m.packets, fakePacket{
		data: append([]byte(nil), p.Data...), pts: p.PTS, duration: p.Duration,
		trimStart: p.TrimStart, trimEnd: p.TrimEnd,
	})
	return nil
}

func (m *fakeMux) Finish(final []media.Stream) error {
	m.last = final[0]
	for _, p := range m.packets {
		if _, err := m.w.Write(p.data); err != nil {
			return err
		}
	}
	return nil
}

func (m *fakeMux) Abort() error { return nil }

func (m *fakeMux) payload() []byte {
	var b []byte
	for _, p := range m.packets {
		b = append(b, p.data...)
	}
	return b
}
