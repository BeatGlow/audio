package flac_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/crc"
	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

// frameInfo is one frame of a file, from the demuxer.
type frameInfo struct {
	pts, offset int64
	data        []byte
}

// splitFrames lists the frames of a file with the container's demuxer.
func splitFrames(t testing.TB, file []byte) []frameInfo {
	t.Helper()
	r := bytes.NewReader(file)
	d, err := flac.Container{}.NewDemuxer(t.Context(), media.Input{Reader: r, At: r, Size: int64(len(file))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	var frames []frameInfo
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return frames
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.Duration <= 0 || !p.Sync || p.Stream != 0 || p.End != media.NoTime {
			t.Fatalf("packet = %+v", p)
		}
		frames = append(frames, frameInfo{p.PTS, p.Offset, bytes.Clone(p.Data)})
	}
}

// withSeekTable inserts a SEEKTABLE after STREAMINFO. Each point is a sample
// number and an offset from the first frame.
func withSeekTable(t testing.TB, file []byte, points [][2]uint64) []byte {
	t.Helper()
	if string(file[:4]) != "fLaC" || file[4]&0x7f != 0 {
		t.Fatal("not a FLAC file")
	}
	var body []byte
	for _, p := range points {
		body = binary.BigEndian.AppendUint64(body, p[0])
		body = binary.BigEndian.AppendUint64(body, p[1])
		body = binary.BigEndian.AppendUint16(body, 4096)
	}
	block := []byte{3, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	if file[4]&0x80 != 0 {
		block[0] |= 0x80
	}
	out := bytes.Clone(file[:42])
	out[4] &^= 0x80
	out = append(out, block...)
	out = append(out, body...)
	return append(out, file[42:]...)
}

// tablePoints lists every step-th frame as a SEEKTABLE point.
func tablePoints(frames []frameInfo, step int) [][2]uint64 {
	var points [][2]uint64
	for i := 0; i < len(frames); i += step {
		points = append(points, [2]uint64{uint64(frames[i].pts), uint64(frames[i].offset - frames[0].offset)})
	}
	return points
}

// countedFile counts the bytes read through ReadAt.
type countedFile struct {
	*bytes.Reader
	read *int64
}

func (f countedFile) ReadAt(p []byte, off int64) (int, error) {
	n, err := f.Reader.ReadAt(p, off)
	*f.read += int64(n)
	return n, err
}

func TestSeekTable(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	in := signal(f, 300_000)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, in, media.WithFrameCount(300_000)); err != nil {
		t.Fatal(err)
	}
	plain := m.buf
	frames := splitFrames(t, plain)
	if len(frames) != 74 || frames[1].pts != 4096 {
		t.Fatalf("%d frames, second at %d", len(frames), frames[1].pts)
	}
	good := tablePoints(frames, 5)

	shifted := slices.Clone(good)
	for i := range shifted {
		shifted[i][1]++
	}
	wrongSample := slices.Clone(good)
	for i := range wrongSample {
		wrongSample[i][0]++
	}
	// The first point is not at the start, the table is unsorted, has
	// duplicates and placeholders.
	messy := [][2]uint64{{^uint64(0), 0}, good[3], good[1], good[3], {^uint64(0), 0}, good[2]}
	beyond := slices.Clone(good)
	beyond[len(beyond)-1][1] = 1 << 40
	late := good[2:]

	for _, c := range []struct {
		name   string
		points [][2]uint64
		narrow bool // The table should keep the seek from scanning the file.
	}{
		{"none", nil, false},
		{"good", good, true},
		{"every frame", tablePoints(frames, 1), true},
		{"late first point", late, true},
		{"wrong offsets", shifted, false},
		{"wrong samples", wrongSample, false},
		{"messy", messy, false},
		{"offset beyond the file", beyond, false},
		{"placeholders", [][2]uint64{{^uint64(0), 0}, {^uint64(0), 0}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			file := plain
			if c.points != nil {
				file = withSeekTable(t, plain, c.points)
			}
			var read int64
			r, err := media.NewReader[int32](t.Context(), countedFile{bytes.NewReader(file), &read})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			seeker := r.(audio.FrameSeeker)
			read = 0
			if err := seeker.SeekFrame(290_000); err != nil {
				t.Fatal(err)
			}
			got, err := readSome(r, 1000)
			if err != nil && err != io.EOF {
				t.Fatal(err)
			}
			if !equalBuffers(got, slice(in, 290_000, 291_000)) {
				t.Fatal("PCM after the seek differs from the source")
			}
			narrow := read < int64(len(file))/4
			if narrow != c.narrow {
				t.Errorf("seek read %d of %d bytes; table should narrow it: %v", read, len(file), c.narrow)
			}
			checkSeeks(t, r, in)
		})
	}
}

// TestSeekExactness seeks to every frame boundary, one sample before and
// after, and checks the first sample read.
func TestSeekExactness(t *testing.T) {
	f := signedFormat(48000, audio.LayoutFromMask(3, 0), 20)
	in := signal(f, 20_000)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, in); err != nil {
		t.Fatal(err)
	}
	for _, withTable := range []bool{false, true} {
		file := m.buf
		if withTable {
			file = withSeekTable(t, file, tablePoints(splitFrames(t, file), 2))
		}
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		seeker := r.(audio.FrameSeeker)
		for at := int64(0); at <= 20_000; at += 1 + at/97 {
			if err := seeker.SeekFrame(at); err != nil {
				t.Fatalf("seek %d: %v", at, err)
			}
			got, err := readSome(r, 3)
			if err != nil && err != io.EOF {
				t.Fatal(err)
			}
			if !equalBuffers(got, slice(in, int(at), int(at)+3)) {
				t.Fatalf("table %v: after seeking to %d the samples differ", withTable, at)
			}
		}
		_ = r.Close()
	}
}

// frameNumber writes n as the UTF-8 style number of a FLAC frame header.
func frameNumber(n uint64) []byte {
	if n < 0x80 {
		return []byte{byte(n)}
	}
	size := 2
	for limit := uint64(1) << 11; n >= limit && size < 7; limit <<= 5 {
		size++
	}
	out := make([]byte, size)
	for i := size - 1; i > 0; i-- {
		out[i] = 0x80 | byte(n&0x3f)
		n >>= 6
	}
	out[0] = byte(0xff<<(8-size)) | byte(n)
	return out
}

// makeVariable rewrites a fixed block size file as a variable block size
// file: the frame headers count samples and the frames keep their audio.
func makeVariable(t testing.TB, file []byte, minBlock int) []byte {
	t.Helper()
	frames := splitFrames(t, file)
	out := bytes.Clone(file[:frames[0].offset])
	binary.BigEndian.PutUint16(out[8:], uint16(minBlock))
	for _, fr := range frames {
		d := fr.data
		numLen := 1
		if d[4] >= 0x80 {
			for b := d[4]; b&0x80 != 0; b <<= 1 {
				numLen++
			}
			numLen--
		}
		hdrEnd := 4 + numLen
		switch d[2] >> 4 { // Block size codes 6 and 7 add bytes.
		case 6:
			hdrEnd++
		case 7:
			hdrEnd += 2
		}
		switch d[2] & 15 { // Sample rate codes 12 to 14 add bytes.
		case 12:
			hdrEnd++
		case 13, 14:
			hdrEnd += 2
		}
		h := []byte{0xff, 0xf9, d[2], d[3]}
		h = append(h, frameNumber(uint64(fr.pts))...)
		h = append(h, d[4+numLen:hdrEnd]...)
		var c8 uint8
		for _, b := range h {
			c8 = core.Update8(c8, b)
		}
		h = append(h, c8)
		h = append(h, d[hdrEnd+1:len(d)-2]...)
		h = binary.BigEndian.AppendUint16(h, crc.Checksum16(h))
		out = append(out, h...)
	}
	return out
}

func TestVariableBlockSize(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	for _, frames := range []int{5000, 20_000, 300_000} {
		in := signal(f, frames)
		m := &memFile{}
		if err := newEncode(t.Context(), m, f, in, media.WithFrameCount(int64(frames))); err != nil {
			t.Fatal(err)
		}
		for _, table := range []bool{false, true} {
			for _, minBlock := range []int{16, 4096} {
				file := makeVariable(t, m.buf, minBlock)
				if table {
					file = withSeekTable(t, file, tablePoints(splitFrames(t, file), 2))
				}
				checkDecode(t, file, f, in, false)
			}
		}
	}
}

// TestFixedBlocksWithUnequalLimits has STREAMINFO block sizes that disagree
// with a fixed block size stream. A SEEKTABLE cannot be checked then, so the
// index serves.
func TestFixedBlocksWithUnequalLimits(t *testing.T) {
	f := signedFormat(44100, audio.StereoLayout, 16)
	in := signal(f, 30_000)
	m := &memFile{}
	if err := newEncode(t.Context(), m, f, in, media.WithFrameCount(30_000)); err != nil {
		t.Fatal(err)
	}
	file := bytes.Clone(m.buf)
	binary.BigEndian.PutUint16(file[8:], 16)
	file = withSeekTable(t, file, tablePoints(splitFrames(t, file), 2))
	checkDecode(t, file, f, in, false)
}
