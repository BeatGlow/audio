package mp3_test

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp3"
)

// The synthetic files below are one hour long (150000 frames of 1152 samples
// at 48000 Hz) and are never held in memory: a lazy reader computes any byte
// range from the layout.
//
// Frame header, ISO/IEC 11172-3 clause 2.4.1.3: sync 0xfff, ID 1 (MPEG-1),
// layer 01 (III), protection_bit 1 (no CRC) give 0xff 0xfb. Byte 2 holds
// bitrate_index (1001 is 128 kbit/s, 1010 is 160 kbit/s), sampling_frequency 01
// (48 kHz) and padding_bit 0. Byte 3 holds mode 11 (single channel). Layer III
// frame length is 144 * bitrate / sampling_frequency (+ padding), which is 384
// bytes at 128 kbit/s and 480 bytes at 160 kbit/s. The side information of an
// MPEG-1 single-channel frame is 17 bytes (clause 2.4.1.7) and, zeroed with the
// main data, makes a silent frame (part2_3_length 0).
const (
	hourFrames = 150000 // 3600 s * 48000 Hz / 1152 samples.
	hourTicks  = hourFrames * 1152
	frame128   = 384
	frame160   = 480
)

var frameByte2 = map[int]byte{frame128: 0x94, frame160: 0xa4}

// synth is a lazily generated file: head, then frames that cycle through the
// sizes of pattern, then tail.
type synth struct {
	head    []byte
	pattern []int
	frames  int
	tail    []byte

	cycle int // Bytes in one pass of pattern.
	body  int64
}

func newSynth(head []byte, pattern []int, frames int, tail []byte) *synth {
	s := &synth{head: head, pattern: pattern, frames: frames, tail: tail}
	for _, n := range pattern {
		s.cycle += n
	}
	s.body = s.frameStart(frames)
	return s
}

func (s *synth) Size() int64 { return int64(len(s.head)) + s.body + int64(len(s.tail)) }

// frameStart is the offset of frame i relative to the first audio frame.
func (s *synth) frameStart(i int) int64 {
	n := int64(i/len(s.pattern)) * int64(s.cycle)
	for _, size := range s.pattern[:i%len(s.pattern)] {
		n += int64(size)
	}
	return n
}

// frameAt is the frame that holds the body offset o and the offset in it.
func (s *synth) frameAt(o int64) (int, int) {
	i := int(o/int64(s.cycle)) * len(s.pattern)
	r := int(o % int64(s.cycle))
	for _, size := range s.pattern {
		if r < size {
			return i, r
		}
		r -= size
		i++
	}
	panic("unreachable")
}

func (s *synth) byteAt(off int64) byte {
	if off < int64(len(s.head)) {
		return s.head[off]
	}
	off -= int64(len(s.head))
	if off >= s.body {
		return s.tail[off-s.body]
	}
	i, within := s.frameAt(off)
	size := s.pattern[i%len(s.pattern)]
	switch within {
	case 0:
		return 0xff
	case 1:
		return 0xfb
	case 2:
		return frameByte2[size]
	case 3:
		return 0xc0
	}
	return 0
}

// countingFile counts the reads of a synth file. It offers Read, Seek and
// ReadAt, so a reader can use either access path.
type countingFile struct {
	*synth
	pos        int64
	reads      int
	bytesRead  int64
	readAtCall int
	log        []string
}

func (c *countingFile) ReadAt(p []byte, off int64) (int, error) {
	c.reads++
	c.readAtCall++
	c.log = append(c.log, fmt.Sprintf("ReadAt(%d, off %d)", len(p), off))
	return c.fill(p, off)
}

func (c *countingFile) fill(p []byte, off int64) (int, error) {
	size := c.Size()
	if off >= size {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), size-off))
	for k := range n {
		p[k] = c.byteAt(off + int64(k))
	}
	c.bytesRead += int64(n)
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (c *countingFile) Read(p []byte) (int, error) {
	c.reads++
	c.log = append(c.log, fmt.Sprintf("Read(%d, pos %d)", len(p), c.pos))
	n, err := c.fill(p, c.pos)
	c.pos += int64(n)
	return n, err
}

func (c *countingFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += c.pos
	case io.SeekEnd:
		offset += c.Size()
	}
	if offset < 0 {
		return 0, errors.New("negative seek")
	}
	c.pos = offset
	return offset, nil
}

func (c *countingFile) input() media.Input {
	return media.Input{Reader: c, At: c, Size: c.Size()}
}

// xingFrame128 builds the 384-byte Xing frame of a VBR layout. Per the Xing
// description the tag follows the 4-byte header and 17 bytes of side
// information, and holds flags, frames, bytes and the 100-byte TOC.
func xingTagFrame(frames int, total int64, toc [100]byte) []byte {
	f := make([]byte, frame128)
	copy(f, []byte{0xff, 0xfb, 0x94, 0xc0})
	copy(f[4+17:], "Xing")
	binary.BigEndian.PutUint32(f[4+17+4:], 7)
	binary.BigEndian.PutUint32(f[4+17+8:], uint32(frames))
	binary.BigEndian.PutUint32(f[4+17+12:], uint32(total))
	copy(f[4+17+16:], toc[:])
	return f
}

// vbrFile is an Xing-tagged file whose frames alternate 128 and 160 kbit/s. The
// TOC entry i is the byte position of i percent of the duration (frame
// i * frames / 100) as a fraction of the byte count over 256.
func vbrFile(frames int, tail []byte) *synth {
	pattern := []int{frame128, frame160}
	body := newSynth(nil, pattern, frames, nil)
	total := int64(frame128) + body.body
	var toc [100]byte
	for i := range toc {
		toc[i] = byte(min(256*(int64(frame128)+body.frameStart(i*frames/100))/total, 255))
	}
	return newSynth(xingTagFrame(frames, total, toc), pattern, frames, tail)
}

// ape builds an APEv2 tag (APEv2 specification): an optional 32-byte header,
// one item, and a 32-byte footer. The size field of the footer counts the items
// and the footer, and bit 31 of the flags says that a header is present.
func synthAPE(withHeader bool, valueLen int) []byte {
	block := func(size, items int, flags uint32) []byte {
		b := make([]byte, 32)
		copy(b, "APETAGEX")
		binary.LittleEndian.PutUint32(b[8:], 2000)
		binary.LittleEndian.PutUint32(b[12:], uint32(size))
		binary.LittleEndian.PutUint32(b[16:], uint32(items))
		binary.LittleEndian.PutUint32(b[20:], flags)
		return b
	}
	item := make([]byte, 8, 8+len("Title\x00")+valueLen)
	binary.LittleEndian.PutUint32(item, uint32(valueLen))
	item = append(item, "Title\x00"...)
	item = append(item, make([]byte, valueLen)...)
	var flags uint32
	if withHeader {
		flags = 1<<31 | 1<<29
	}
	var out []byte
	if withHeader {
		out = append(out, block(len(item)+32, 1, flags)...)
	}
	out = append(out, item...)
	return append(out, block(len(item)+32, 1, flags&^(1<<29))...)
}

func synthID3v1() []byte {
	b := make([]byte, 128)
	copy(b, "TAG")
	return b
}

func probeSynth(t *testing.T, f *countingFile) media.Stream {
	t.Helper()
	info, err := media.Probe(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Streams) != 1 || info.Container != "mp3" {
		t.Fatalf("container %q, streams %+v", info.Container, info.Streams)
	}
	return info.Streams[0]
}

// A probe reads the frame region near the start in one buffered read and the
// last 512 bytes of the file, whatever the length. The exact read counts are
// pinned: the bound is what the design promises, and a change here is a change
// of the cost of a probe.
func TestProbeCostCBR(t *testing.T) {
	for _, tc := range []struct {
		name string
		tail []byte
	}{
		{"bare", nil},
		{"id3v1", id3v1()},
		{"ape header and id3v1", append(synthAPE(true, 700), id3v1()...)},
		{"ape footer only", synthAPE(false, 900)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &countingFile{synth: newSynth(nil, []int{frame128}, hourFrames, tc.tail)}
			s := probeSynth(t, f)
			// With no tag the estimate is the audio bytes over the frame size:
			// exact here, because the trailers are not counted as audio.
			if s.Frames != hourTicks || !s.FramesEstimated {
				t.Errorf("Frames %d, estimated %v, want %d, true", s.Frames, s.FramesEstimated, hourTicks)
			}
			if f.bytesRead >= 128<<10 {
				t.Errorf("read %d bytes in %d reads", f.bytesRead, f.reads)
			}
			pinReads(t, f)
		})
	}
}

func TestProbeCostVBR(t *testing.T) {
	f := &countingFile{synth: vbrFile(hourFrames, nil)}
	s := probeSynth(t, f)
	// The frame count comes from the Xing tag, so it is exact.
	if s.Frames != hourTicks || s.FramesEstimated {
		t.Errorf("Frames %d, estimated %v, want %d, false", s.Frames, s.FramesEstimated, hourTicks)
	}
	if f.bytesRead >= 128<<10 {
		t.Errorf("read %d bytes in %d reads", f.bytesRead, f.reads)
	}
	pinReads(t, f)
}

// pinReads checks the exact reads of a probe of the one-hour files. Two
// ReadAt calls and 66048 bytes make up the whole cost, in order:
//
//   - 64 KiB at offset 0: the probe read cache takes the head of the input
//     once, and serves the signature probes of every container and the MP3
//     frame reader's 16 KiB buffer, which holds the first frame and the frame
//     headers the estimate samples;
//   - 512 bytes at size-512: the one read at the end of the input, for the
//     trailers (ID3v1, Lyrics3v2, APEv2) that end the audio.
//
// SACD, whose signature lies at sector 510, probes only when no other format
// matches, so it reads nothing here.
func pinReads(t *testing.T, f *countingFile) {
	t.Helper()
	const wantReads, wantBytes = 2, 64<<10 + 512
	if f.readAtCall != wantReads || f.reads != wantReads || f.bytesRead != wantBytes {
		t.Errorf("%d ReadAt calls and %d reads, %d bytes, want %d, %d, %d: %v",
			f.readAtCall, f.reads, f.bytesRead, wantReads, wantReads, wantBytes, f.log)
	}
	last := f.log[len(f.log)-1]
	if want := fmt.Sprintf("ReadAt(512, off %d)", f.Size()-512); last != want {
		t.Errorf("last read %s, want %s", last, want)
	}
}

func openNoScan(t *testing.T, f *countingFile) media.Demuxer {
	t.Helper()
	d, err := (mp3.Container{}).NewDemuxer(t.Context(), f.input(), media.DemuxOptions{NoFullScan: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// A VBR file without a tag has no frame count, so with NoFullScan the count is
// estimated from the mean size of the sampled frames and the audio size. The
// frames alternate 128 and 160 kbit/s, so the sample of 32 frames is a whole
// number of pairs and the mean is 432 bytes.
func TestVBRWithoutTagEstimate(t *testing.T) {
	f := &countingFile{synth: newSynth(nil, []int{frame128, frame160}, hourFrames, synthID3v1())}
	d := openNoScan(t, f)
	s := d.Streams()[0]
	if !s.FramesEstimated || s.Frames == media.NoTime {
		t.Fatalf("Frames %d, estimated %v", s.Frames, s.FramesEstimated)
	}
	if diff := float64(s.Frames-hourTicks) / hourTicks; diff > 0.02 || diff < -0.02 {
		t.Errorf("Frames %d is %.2f%% off %d", s.Frames, 100*diff, hourTicks)
	}
	n, ok := d.(media.StreamLengther).StreamLength(0)
	if !ok || n != s.Frames {
		t.Errorf("StreamLength %d, %v, want the estimate %d", n, ok, s.Frames)
	}
	if f.bytesRead >= 128<<10 {
		t.Errorf("read %d bytes in %d reads", f.bytesRead, f.reads)
	}
	// Without the option the exact length needs every frame header: the
	// demuxer leaves the count unknown and StreamLength walks the file.
	g := &countingFile{synth: newSynth(nil, []int{frame128, frame160}, 2000, nil)}
	e, err := (mp3.Container{}).NewDemuxer(t.Context(), g.input(), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close() }()
	if e.Streams()[0].Frames != media.NoTime || e.Streams()[0].FramesEstimated {
		t.Errorf("without NoFullScan: %+v", e.Streams()[0])
	}
	if n, ok := e.(media.StreamLengther).StreamLength(0); !ok || n != 2000*1152 {
		t.Errorf("walked length %d, %v", n, ok)
	}
}

// With NoFullScan a seek goes to the byte position of the target, found in the
// Xing TOC or, without one, linearly, and lands on the next frame start. The
// reported tick is that of the target frame index, and the packet that follows
// carries the true byte offset.
func TestApproximateSeek(t *testing.T) {
	type layout struct {
		name string
		file *synth
		// resolution is the largest distance in frames between the target
		// and the frame landed on that the layout allows: 1 percent for the
		// linear CBR case, one TOC step (1/256 of the bytes) for Xing.
		resolution int
	}
	for _, l := range []layout{
		{"cbr", newSynth(nil, []int{frame128}, hourFrames, synthID3v1()), hourFrames / 100},
		{"vbr toc", vbrFile(hourFrames, synthID3v1()), hourFrames/256 + 1},
	} {
		t.Run(l.name, func(t *testing.T) {
			f := &countingFile{synth: l.file}
			d := openNoScan(t, f)
			before := f.bytesRead
			first := int64(len(l.file.head))
			for _, target := range []int{0, 1, 777, hourFrames / 7, hourFrames / 3, hourFrames / 2, hourFrames - 1000, hourFrames - 1} {
				got, err := d.(media.PacketSeeker).SeekPacket(0, int64(target)*1152+500)
				if err != nil {
					t.Fatalf("seek to frame %d: %v", target, err)
				}
				if got != int64(target)*1152 {
					t.Errorf("seek to frame %d reports tick %d", target, got)
				}
				p, err := d.ReadPacket()
				if err != nil {
					t.Fatalf("read after seek to %d: %v", target, err)
				}
				idx, within := l.file.frameAt(p.Offset - first)
				if within != 0 {
					t.Fatalf("seek to frame %d landed at %d, inside frame %d", target, p.Offset, idx)
				}
				if dist := idx - target; dist > l.resolution || dist < -l.resolution {
					t.Errorf("seek to frame %d landed on frame %d (%d away, allowed %d)", target, idx, dist, l.resolution)
				}
				if p.PTS != got || len(p.Data) != l.file.pattern[idx%len(l.file.pattern)] {
					t.Errorf("packet after seek to %d: PTS %d (want %d), %d bytes", target, p.PTS, got, len(p.Data))
				}
			}
			// Each seek reads one window to resync and the reader's buffer
			// of the new position: no frame is walked from the start.
			if read := f.bytesRead - before; read > 8*(10<<10+16<<10+1<<10) {
				t.Errorf("seeks read %d bytes", read)
			}
		})
	}
}

// A read limit that ends the probe is reported by itself: the container whose
// probe happened to read next did not fail, and the file is an MP3 file.
func TestProbeReadLimitNamesNoContainer(t *testing.T) {
	f := &countingFile{synth: newSynth(nil, []int{frame128}, hourFrames, nil)}
	_, err := media.Probe(t.Context(), f, media.WithReadLimit(16))
	if !errors.Is(err, media.ErrReadLimit) {
		t.Fatalf("err = %v, want ErrReadLimit", err)
	}
	if want := "media: read limit exceeded: 16 bytes"; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
	if f.bytesRead > 16 {
		t.Errorf("read %d bytes past the limit of 16", f.bytesRead)
	}
}
