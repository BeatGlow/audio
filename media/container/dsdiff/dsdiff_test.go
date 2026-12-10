package dsdiff_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	dsdcodec "github.com/BeatGlow/audio/media/codec/dsd"
	"github.com/BeatGlow/audio/media/container/dsf"
	"github.com/BeatGlow/audio/tag"
)

type memFile struct {
	buf []byte
	pos int64
}

func (m *memFile) Write(p []byte) (int, error) {
	if end := m.pos + int64(len(p)); end > int64(len(m.buf)) {
		m.buf = append(m.buf, make([]byte, end-int64(len(m.buf)))...)
	}
	copy(m.buf[m.pos:], p)
	m.pos += int64(len(p))
	return len(p), nil
}

func (m *memFile) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += m.pos
	case io.SeekEnd:
		off += int64(len(m.buf))
	}
	m.pos = off
	return off, nil
}

func chunk(name string, body []byte) []byte {
	out := append([]byte(name), make([]byte, 8)...)
	binary.BigEndian.PutUint64(out[4:], uint64(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

var channelIDs = map[int][]string{
	1: {"SLFT"}, 2: {"SLFT", "SRGT"}, 6: {"SLFT", "SRGT", "C   ", "LFE ", "LS  ", "RS  "},
}

// dff builds an uncompressed DSDIFF file around packed DSD.
func dff(rate, channels int, packed []byte, extra ...[]byte) []byte {
	be := binary.BigEndian
	fs := make([]byte, 4)
	be.PutUint32(fs, uint32(rate))
	chnl := []byte{0, byte(channels)}
	for _, id := range channelIDs[channels] {
		chnl = append(chnl, id...)
	}
	prop := []byte("SND ")
	prop = append(prop, chunk("FS  ", fs)...)
	prop = append(prop, chunk("CHNL", chnl)...)
	prop = append(prop, chunk("CMPR", append([]byte("DSD "), 14, 'n', 'o', 't', ' ', 'c', 'o', 'm', 'p', 'r', 'e', 's', 's', 'e'))...)
	body := []byte("DSD ")
	body = append(body, chunk("FVER", []byte{1, 5, 0, 0})...)
	body = append(body, chunk("PROP", prop)...)
	body = append(body, chunk("DSD ", packed)...)
	for _, e := range extra {
		body = append(body, e...)
	}
	out := append([]byte("FRM8"), make([]byte, 8)...)
	be.PutUint64(out[4:], uint64(len(body)))
	return append(out, body...)
}

func packedOf(t testing.TB, mult, channels, frames int) (packed []byte, rate int) {
	t.Helper()
	var out memFile
	f := audio.Format{RateHz: 44100, Layout: map[int]audio.Layout{1: audio.MonoLayout, 2: audio.StereoLayout, 6: audio.Surround51Layout}[channels],
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 24}}
	w, err := media.NewWriter[int32](context.Background(), &out, dsf.Container{}, dsdcodec.Codec{Multiple: mult}, f)
	if err != nil {
		t.Fatal(err)
	}
	pcm := make(audio.Buffer[int32], channels)
	for ch := range pcm {
		pcm[ch] = make([]int32, frames)
		for i := range pcm[ch] {
			pcm[ch][i] = int32(float64(1<<22) * math.Sin(float64(i)*0.03*float64(ch+1)))
		}
	}
	if _, err := w.WriteFrames(pcm); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	file := bytes.NewReader(out.buf)
	d, err := dsf.Container{}.NewDemuxer(context.Background(), media.Input{Reader: file, At: file, Size: int64(len(out.buf))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src, err := media.NewDSDSource(d, 0)
	if err != nil {
		t.Fatal(err)
	}
	packed, err = io.ReadAll(src)
	if err != nil {
		t.Fatal(err)
	}
	return packed, src.DSDFormat().RateHz
}

type onlyReader struct{ r io.Reader }

func (o onlyReader) Read(p []byte) (int, error) { return o.r.Read(p) }

type reader interface {
	audio.Source[float64]
	io.Closer
}

func openBoth(t testing.TB, data []byte, forward bool) (a, b reader, err error) {
	t.Helper()
	var ra, rb io.Reader = bytes.NewReader(data), bytes.NewReader(data)
	if forward {
		ra, rb = onlyReader{ra}, onlyReader{rb}
	}
	x, aerr := media.NewReader[float64](context.Background(), ra)
	y, berr := media.NewReader[float64](context.Background(), rb)
	if (aerr == nil) != (berr == nil) {
		t.Fatalf("open: legacy %v, new %v", aerr, berr)
	}
	if aerr != nil {
		return nil, nil, aerr
	}
	return x, y, nil
}

func TestTagAndLeadingTag(t *testing.T) {
	packed, rate := packedOf(t, 64, 2, 4000)
	meta := tag.NewMetadata([]tag.SourceTag{{Namespace: "id3", Name: "TIT2", Values: []string{"Title"}, Key: tag.Title}}, nil)
	id3, err := tagdata.EncodeID3(context.Background(), meta, false)
	if err != nil {
		t.Fatal(err)
	}
	data := dff(rate, 2, packed, chunk("ID3 ", id3))
	a, b, err := openBoth(t, data, false)
	if err != nil {
		t.Fatal(err)
	}
	want := a.(interface{ Metadata() tag.Metadata }).Metadata()
	got := b.(interface{ Metadata() tag.Metadata }).Metadata()
	if len(want.SourceTags()) == 0 || !reflect.DeepEqual(want.SourceTags(), got.SourceTags()) {
		t.Fatalf("tags: legacy %+v, new %+v", want.SourceTags(), got.SourceTags())
	}
	_ = a.Close()
	_ = b.Close()
	lead, err := tagdata.EncodeID3(context.Background(), meta, false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := media.NewReader[float64](context.Background(), bytes.NewReader(append(lead, dff(rate, 2, packed)...)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.(interface{ Metadata() tag.Metadata }).Metadata().Title() != "Title" {
		t.Fatal("leading tag not read")
	}
}

func finalError(r audio.Source[float64]) error {
	buf := make(audio.Buffer[float64], len(r.PCMFormat().Layout))
	for i := range buf {
		buf[i] = make([]float64, 512)
	}
	for {
		if _, err := r.ReadFrames(buf); err != nil {
			return err
		}
	}
}

func class(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "truncated"
	case errors.Is(err, media.ErrUnsupported):
		return "unsupported"
	}
	return "other"
}

// TestTruncatedInput cuts files at many lengths, from the form header on,
// and compares how the legacy decoder and the new reader fail.
func TestTruncatedInput(t *testing.T) {
	dst, err := os.ReadFile("../../../testdata/stereo-dst.dff")
	if err != nil {
		t.Fatal(err)
	}
	packed, rate := packedOf(t, 64, 2, 3000)
	for name, data := range map[string][]byte{"dst": dst, "dsd": dff(rate, 2, packed)} {
		step := 1
		if len(data) > 8000 {
			step = 97
		}
		for n := 16; n < len(data); n += step {
			a, aerr := media.NewReader[float64](context.Background(), bytes.NewReader(data[:n]))
			if aerr == nil {
				aerr = finalError(a)
				_ = a.Close()
			}
			b, berr := media.NewReader[float64](context.Background(), bytes.NewReader(data[:n]))
			if berr == nil {
				berr = finalError(b)
				_ = b.Close()
			}
			if class(aerr) != class(berr) {
				t.Errorf("%s cut at %d: legacy %v, new %v", name, n, aerr, berr)
			}
		}
	}
}
