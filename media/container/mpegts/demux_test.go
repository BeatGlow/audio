package mpegts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

const (
	wrap33   = 1 << 33
	pesTicks = 8 * 1920 // 90 kHz ticks of 8 frames of 1024 samples at 48 kHz.
	pesUnits = 8 * 1024 // The same, in samples.
	firstPTS = 90000
)

// linearPTS gives PES packet k the PTS that continuous audio has.
func linearPTS(k int) int64 { return firstPTS + int64(k)*pesTicks }

// unitTime is the time of unit i of a stream of 8 frames to a PES packet,
// when the PES packets are contiguous.
func unitTime(i int) int64 { return int64(i/8)*pesUnits + int64(i%8)*1024 }

func seq(n int) []int {
	s := make([]int, n)
	for i := range s {
		s[i] = i
	}
	return s
}

// expect checks that the packets are the units with these indexes, with the
// times that when gives for them.
func expect(t *testing.T, got []media.Packet, units [][]byte, index []int, when func(i int) int64) {
	t.Helper()
	if len(got) != len(index) {
		t.Fatalf("%d packets, want %d", len(got), len(index))
	}
	for n, i := range index {
		p := got[n]
		if !bytes.Equal(p.Data, units[i]) || p.PTS != when(i) || p.Duration != 1024 || !p.Sync || p.Stream != 0 {
			t.Fatalf("packet %d (unit %d): %d bytes, pts %d, want %d bytes, pts %d",
				n, i, len(p.Data), p.PTS, len(units[i]), when(i))
		}
	}
}

// TestAdaptationFieldStuffing builds PES packets whose last transport packet
// is filled out by an adaptation field of stuffing bytes, the only stuffing
// clause 2.4.3.5 allows for PES data, and whose first one has a PCR and
// stuffing of its own. An adaptation-only packet of 183 bytes, which carries no
// payload and does not advance the counter (clause 2.4.3.3), sits between two
// PES packets.
func TestAdaptationFieldStuffing(t *testing.T) {
	var ccPAT, ccPMT, cc uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	pmt := psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{typ: 0x0F, pid: 0x100}))
	var packets [][]byte
	var units [][]byte
	for k := range 4 {
		var es []byte
		for i := k * 8; i < k*8+8; i++ {
			f := adtsFrame(i)
			es = append(es, f...)
			units = append(units, f[mpeg4audio.ADTSHeaderSize:])
		}
		var af []byte
		if k%2 == 0 { // PCR_flag set, 6 bytes of PCR, and 30 stuffing bytes.
			af = append([]byte{0x10, 0, 0, 0, 0, 0, 0}, bytes.Repeat([]byte{0xFF}, 30)...)
		}
		packets = append(packets, packetizeAF(0x100, &cc, pesPacket(0xC0, linearPTS(k), es), af)...)
		if k == 1 {
			only := append([]byte{0x00}, bytes.Repeat([]byte{0xFF}, 182)...)
			packets = append(packets, tsPacket(0x100, false, cc-1, only, nil))
		}
	}
	d, err := openBytes(t, join(pat, pmt, packets))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(32), unitTime)
	if d.gaps != 0 || d.jumps != 0 || d.lostSync != 0 {
		t.Errorf("gaps %d, jumps %d, lost sync %d", d.gaps, d.jumps, d.lostSync)
	}
}

// wholeFrames counts the frames that fit whole in the first transport packet
// of the PES packet that starts with frame first: 184 bytes less the 14 of the
// PES header.
func wholeFrames(first int) int {
	room, n := 184-14, 0
	for i := first; ; i++ {
		size := len(adtsFrame(i))
		if size > room {
			return n
		}
		room, n = room-size, n+1
	}
}

// without returns the indexes 0 to n-1 but those from low to high - 1.
func without(n, low, high int) []int {
	var out []int
	for i := range n {
		if i < low || i >= high {
			out = append(out, i)
		}
	}
	return out
}

// TestContinuityGap drops the last transport packet of a PES packet. The
// counter jumps at the next packet, clause 2.4.3.3. The frame in progress is
// dropped with the rest of the PES packet, and the stream resumes at the next
// PES packet with its own PTS.
func TestContinuityGap(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	if len(pes[2]) != 2 {
		t.Fatalf("PES packet of %d transport packets", len(pes[2]))
	}
	whole := wholeFrames(16)
	pes[2] = pes[2][:1]
	d, err := openBytes(t, join(pat, pmt, flatten(pes)))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, without(40, 16+whole, 24), unitTime)
	if d.gaps != 1 || d.jumps != 0 {
		t.Errorf("gaps %d, jumps %d, want 1 and 0", d.gaps, d.jumps)
	}
}

// TestContinuityDuplicate repeats a packet: clause 2.4.3.3 allows exactly one
// duplicate, a copy with the same counter, which the demuxer drops. A third
// copy is a gap.
func TestContinuityDuplicate(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	want := without(40, 40, 40)

	once := slicesClone(pes)
	once[2] = [][]byte{pes[2][0], pes[2][0], pes[2][1]}
	d, err := openBytes(t, join(pat, pmt, flatten(once)))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, want, unitTime)
	if d.gaps != 0 {
		t.Errorf("a duplicate counted as %d gaps", d.gaps)
	}

	thrice := slicesClone(pes)
	thrice[2] = [][]byte{pes[2][0], pes[2][0], pes[2][0], pes[2][1]}
	d, err = openBytes(t, join(pat, pmt, flatten(thrice)))
	if err != nil {
		t.Fatal(err)
	}
	readAll(t, d)
	if d.gaps != 1 {
		t.Errorf("three copies: %d gaps, want 1", d.gaps)
	}
}

// TestDiscontinuityIndicator sends an adaptation field with the
// discontinuity_indicator set, clause 2.4.3.5, and a counter that jumps. The
// counter jump is allowed, and no data is lost, but the discontinuity is
// counted.
func TestDiscontinuityIndicator(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	marker := tsPacket(0x100, false, pes[2][len(pes[2])-1][3]&15, append([]byte{0x80}, bytes.Repeat([]byte{0xFF}, 182)...), nil)
	for k := 3; k < len(pes); k++ { // Skip five counter values from PES packet 3 on.
		for _, p := range pes[k] {
			p[3] = p[3]&0xF0 | (p[3]+5)&15
		}
	}
	pes[3] = append([][]byte{marker}, pes[3]...)
	d, err := openBytes(t, join(pat, pmt, flatten(pes)))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(40), unitTime)
	if d.gaps != 1 {
		t.Errorf("%d discontinuities, want 1", d.gaps)
	}
}

func TestTransportErrorAndScrambling(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	whole := wholeFrames(16)
	flagged := slicesClone(pes)
	for i := range flagged {
		flagged[i] = slicesClone(pes[i])
	}
	flagged[2][1] = bytes.Clone(pes[2][1])
	flagged[2][1][1] |= 0x80 // transport_error_indicator.
	d, err := openBytes(t, join(pat, pmt, flatten(flagged)))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, without(40, 16+whole, 24), unitTime)

	// A scrambled PES packet is dropped, and the next one is read.
	scrambled := slicesClone(pes)
	scrambled[2] = [][]byte{bytes.Clone(pes[2][0]), bytes.Clone(pes[2][1])}
	scrambled[2][1][3] |= 0x80
	d, err = openBytes(t, join(pat, pmt, flatten(scrambled)))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, without(40, 16+whole, 24), unitTime)
}

// ptsStream builds a stream of 6 PES packets of 8 frames, 48 frames in all.
func ptsStream(ptsAt func(k int) int64) ([]byte, [][]byte) {
	pat, pmt, pes, units := aacTS(48, 8, ptsAt)
	return join(pat, pmt, flatten(pes)), units
}

// TestPTSWrapAround starts the PTS two PES packets before the 33-bit limit,
// 2^33 ticks of 90 kHz (clause 2.4.3.7), so that the value wraps to zero in the
// middle of the stream. The times keep counting.
func TestPTSWrapAround(t *testing.T) {
	data, units := ptsStream(func(k int) int64 { return (wrap33 - 2*pesTicks + int64(k)*pesTicks) % wrap33 })
	d, err := openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(48), unitTime)
	if d.jumps != 0 {
		t.Errorf("%d jumps", d.jumps)
	}
}

// TestPTSWrapAroundAtStart wraps right after the first PTS, so the first value
// is the largest the field holds.
func TestPTSWrapAroundAtStart(t *testing.T) {
	data, units := ptsStream(func(k int) int64 { return (wrap33 - 1 + int64(k)*pesTicks) % wrap33 })
	d, err := openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(48), unitTime)
}

func TestPTSJump(t *testing.T) {
	const jump = 10 * 90000
	// Forward by 10 s.
	data, units := ptsStream(func(k int) int64 {
		if k >= 3 {
			return linearPTS(k) + jump
		}
		return linearPTS(k)
	})
	d, err := openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(48), func(i int) int64 {
		if i >= 24 {
			return unitTime(i) + 10*48000
		}
		return unitTime(i)
	})
	if d.jumps != 1 {
		t.Errorf("%d jumps, want 1", d.jumps)
	}

	// Back to the start, as at a restart of the encoder's clock.
	data, units = ptsStream(func(k int) int64 {
		if k >= 3 {
			return int64(k-3) * pesTicks
		}
		return linearPTS(k)
	})
	d, err = openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	got := readAll(t, d)
	expect(t, got, units, seq(48), func(i int) int64 {
		if i >= 24 {
			return int64(i/8-3)*pesUnits + int64(i%8)*1024 - firstPTS*48000/90000
		}
		return unitTime(i)
	})
	if d.jumps != 1 {
		t.Errorf("%d jumps back, want 1", d.jumps)
	}

	// 0.5 s is not a jump.
	data, _ = ptsStream(func(k int) int64 { return linearPTS(k) + int64(k)*45000 })
	d, err = openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	readAll(t, d)
	if d.jumps != 0 {
		t.Errorf("%d jumps for gaps of half a second", d.jumps)
	}
}

// TestPESWithoutPTS lets only the first PES packet carry a PTS: later units
// follow on from the earlier ones.
func TestPESWithoutPTS(t *testing.T) {
	data, units := ptsStream(func(k int) int64 {
		if k == 0 {
			return linearPTS(0)
		}
		return -1
	})
	d, err := openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(48), unitTime)
}

// TestFrameAcrossPES splits the ES at arbitrary points, not at frame
// boundaries, in the way MPEG audio PES packets often hold frames. The PTS of
// a PES packet times the first frame that starts in it.
func TestFrameAcrossPES(t *testing.T) {
	var ccPAT, ccPMT, cc uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	pmt := psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{typ: 0x0F, pid: 0x100}))
	var es []byte
	var units [][]byte
	var starts []int // Offset of each frame in es.
	for i := range 40 {
		f := adtsFrame(i)
		starts = append(starts, len(es))
		es = append(es, f...)
		units = append(units, f[mpeg4audio.ADTSHeaderSize:])
	}
	// Cut points 100, 230, ... fall inside frames. A PES packet's PTS is that
	// of the first frame that starts in it.
	var packets [][]byte
	var cuts []int
	for c := 0; c < len(es); c += 130 {
		cuts = append(cuts, c)
	}
	cuts = append(cuts, len(es))
	for n := 0; n+1 < len(cuts); n++ {
		lo, hi := cuts[n], cuts[n+1]
		first := -1
		for i, s := range starts {
			if s >= lo && s < hi {
				first = i
				break
			}
		}
		pts := int64(-1)
		if first >= 0 {
			pts = firstPTS + int64(first)*1920
		}
		packets = append(packets, packetize(0x100, &cc, pesPacket(0xC0, pts, es[lo:hi]))...)
	}
	d, err := openBytes(t, join(pat, pmt, packets))
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(40), func(i int) int64 { return int64(i) * 1024 })
}

func TestM2TSAndLeadingBytes(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	packets := slicesConcat(pat, pmt, flatten(pes))

	var m2ts []byte
	for i, p := range packets {
		m2ts = append(m2ts, byte(i>>24), byte(i>>16), byte(i>>8), byte(i)) // TP_extra_header.
		m2ts = append(m2ts, p...)
	}
	for name, data := range map[string][]byte{
		"188":            join(packets),
		"192":            m2ts,
		"188 cut":        append(bytes.Repeat([]byte{0x11}, 100), join(packets)...),
		"192 cut":        append(bytes.Repeat([]byte{0x22}, 150), m2ts...),
		"188 a sync cut": append([]byte{0x47, 0x00, 0x47}, join(packets)...),
	} {
		ok, err := Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
		if err != nil || !ok {
			t.Errorf("%s: probe %v, %v", name, ok, err)
		}
		d, err := openBytes(t, data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		expect(t, readAll(t, d), units, seq(40), unitTime)
	}
}

func TestLostSync(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	head := join(pat, pmt, flatten(pes[:3]))
	tail := join(flatten(pes[3:]))
	data := bytes.Join([][]byte{head, bytes.Repeat([]byte{0x00, 0x47, 0x13}, 25), tail}, nil)
	d, err := openBytes(t, data)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, readAll(t, d), units, seq(40), unitTime)
	if d.lostSync != 1 {
		t.Errorf("lost sync %d times", d.lostSync)
	}
}

// build assembles a stream from a PAT, PMT and further packets.
func build(pat, pmt [][]byte, rest ...[][]byte) []byte {
	return join(append([][][]byte{pat, pmt}, rest...)...)
}

func TestProgramSelection(t *testing.T) {
	var ccPAT, ccA, ccB, cc uint8
	patPackets := psiPackets(pidPAT, &ccPAT, patSection(program{0, 0x10}, program{4, 0x1100}, program{5, 0x1200}))
	// The first program's audio is on 0x100, the second one's on 0x200. Only the
	// first is followed.
	pmtA := psiPackets(0x1100, &ccA, pmtSection(4, 0x100, streamSpec{0x1B, 0x101, nil}, streamSpec{0x0F, 0x100, nil}))
	pmtB := psiPackets(0x1200, &ccB, pmtSection(5, 0x200, streamSpec{0x0F, 0x200, nil}))
	var units [][]byte
	var es []byte
	for i := range 8 {
		f := adtsFrame(i)
		es = append(es, f...)
		units = append(units, f[mpeg4audio.ADTSHeaderSize:])
	}
	audioA := packetize(0x100, &cc, pesPacket(0xC0, 5000, es))
	var ccB2 uint8
	audioB := packetize(0x200, &ccB2, pesPacket(0xC0, 7000, es[:200]))
	video := tsPacket(0x101, true, 0, nil, bytes.Repeat([]byte{0x55}, 184))
	d, err := openBytes(t, build(patPackets, pmtB, pmtA, [][]byte{video}, audioB, audioA))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Streams(); len(got) != 1 || got[0].Codec != "aac" || got[0].TimeBase != 48000 || got[0].Frames != media.NoTime {
		t.Fatalf("streams %+v", got)
	}
	expect(t, readAll(t, d), units, seq(8), func(i int) int64 { return int64(i) * 1024 })
}

func TestNoAudioErrors(t *testing.T) {
	var ccPAT, ccPMT, cc uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	// Null packets (PID 0x1FFF) bring the input to the five packets that
	// identify a transport stream.
	nulls := make([][]byte, 3)
	for i := range nulls {
		nulls[i] = tsPacket(pidNull, false, 0, nil, bytes.Repeat([]byte{0xFF}, 184))
	}
	build := func(streams ...streamSpec) []byte {
		ccPMT = 0
		return join(pat, psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streams...)), nulls)
	}
	f := adtsFrame(0)
	audio := packetize(0x100, &cc, pesPacket(0xC0, 1000, bytes.Repeat(f, 5)))
	for _, tc := range []struct {
		name    string
		data    []byte
		want    error
		unwrap  error
		message string
	}{
		{"video only", build(streamSpec{0x1B, 0x100, nil}), media.ErrNoAudio, nil, ""},
		{"an empty program", build(), media.ErrNoAudio, nil, ""},
		{"private data without a descriptor", build(streamSpec{0x06, 0x100, nil}), media.ErrNoAudio, nil, ""},
		{"audio that has not started", build(streamSpec{0x0F, 0x100, nil}), media.ErrNoAudio, nil, ""},
		{"MPEG-4 audio without transport", build(streamSpec{0x1C, 0x100, nil}), media.ErrUnsupported, nil, "0x1C"},
		{"DTS in private data", build(streamSpec{0x06, 0x100, []byte{0x7B, 0}}), media.ErrUnsupported, nil, "DTS"},
		{"PAT only", join(pat, nulls, nulls), nil, io.ErrUnexpectedEOF, ""},
		{"scrambled audio", append(build(streamSpec{0x0F, 0x100, nil}), scramble(audio)...), media.ErrNoAudio, nil, ""},
		{"nothing", nil, nil, io.ErrUnexpectedEOF, ""},
	} {
		_, err := Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(tc.data), Size: -1}, media.DemuxOptions{})
		switch {
		case err == nil:
			t.Errorf("%s: opened", tc.name)
		case tc.want != nil && !errors.Is(err, tc.want), tc.unwrap != nil && !errors.Is(err, tc.unwrap):
			t.Errorf("%s: %v", tc.name, err)
		case !strings.Contains(err.Error(), tc.message):
			t.Errorf("%s: %q lacks %q", tc.name, err, tc.message)
		}
	}
}

func scramble(packets [][]byte) []byte {
	var out []byte
	for _, p := range packets {
		p = bytes.Clone(p)
		p[3] |= 0x80 // transport_scrambling_control.
		out = append(out, p...)
	}
	return out
}

// TestBadCRCIgnored corrupts the first PMT: the demuxer takes the next copy.
// Without a good copy it does not open.
func TestBadCRCIgnored(t *testing.T) {
	var ccPAT, ccPMT, cc uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	good := pmtSection(1, 0x100, streamSpec{0x0F, 0x100, nil})
	bad := bytes.Clone(good)
	bad[len(bad)-2] ^= 0xFF
	var es []byte
	for i := range 8 {
		es = append(es, adtsFrame(i)...)
	}
	audio := packetize(0x100, &cc, pesPacket(0xC0, 1000, es))
	pmtBad := psiPackets(0x1000, &ccPMT, bad)
	pmtGood := psiPackets(0x1000, &ccPMT, good)

	d, err := openBytes(t, build(pat, pmtBad, audio, pmtGood, audio))
	if err != nil {
		t.Fatal(err)
	}
	// The audio before the good PMT is not followed, since its program was not
	// known: that PES packet is lost, and the second is read.
	if got := readAll(t, d); len(got) != 8 {
		t.Errorf("%d packets", len(got))
	}
	if _, err := openBytes(t, build(pat, pmtBad, audio)); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("only a bad PMT: %v", err)
	}
}

func TestSecondStreamJoinsLate(t *testing.T) {
	var ccPAT, ccPMT, cc1, cc2 uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	pmt := psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{0x0F, 0x100, nil}, streamSpec{0x0F, 0x101, nil}))
	var es []byte
	for i := range 20 {
		es = append(es, adtsFrame(i)...)
	}
	first := packetize(0x100, &cc1, pesPacket(0xC0, 90000, es))
	filler := make([][]byte, graceBytes/packetSize+10)
	for i := range filler {
		filler[i] = tsPacket(0x1FFF, false, 0, nil, bytes.Repeat([]byte{0xFF}, 184))
	}
	late := packetize(0x101, &cc2, pesPacket(0xC1, 90000+20*1920, es))
	d, err := openBytes(t, build(pat, pmt, first, filler, late))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Streams()) != 1 {
		t.Fatalf("%d streams at open", len(d.Streams()))
	}
	var seen [2]int
	for _, p := range readAll(t, d) {
		seen[p.Stream]++
	}
	if len(d.Streams()) != 2 || seen != [2]int{20, 20} {
		t.Errorf("%d streams, packets per stream %v", len(d.Streams()), seen)
	}
}

func TestFormatChange(t *testing.T) {
	var ccPAT, ccPMT, cc uint8
	pat := psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	pmt := psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{0x0F, 0x100, nil}))
	frame := func(index uint8) []byte {
		h, _ := mpeg4audio.BuildADTS(mpeg4audio.ADTSHeader{Profile: 1, SamplingFrequencyIndex: index, ChannelConfiguration: 1,
			FrameLength: 12, BufferFullness: mpeg4audio.ADTSVariableBitRateBufferFullness})
		return append(h, 1, 2, 3, 4, 5)
	}
	var es []byte
	for range 5 {
		es = append(es, frame(3)...)
	}
	es = append(es, frame(4)...)
	es = append(es, frame(4)...)
	d, err := openBytes(t, build(pat, pmt, packetize(0x100, &cc, pesPacket(0xC0, 90000, es))))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
	}
	for range 2 {
		if _, err := d.ReadPacket(); err == nil || err == io.EOF || !strings.Contains(err.Error(), "format changed") {
			t.Fatalf("after the change: %v", err)
		}
	}
}

func TestOptionsAndErrors(t *testing.T) {
	pat, pmt, pes, units := aacTS(40, 8, linearPTS)
	data := join(pat, pmt, flatten(pes))
	in := func() media.Input { return media.Input{Reader: bytes.NewReader(data), Size: -1} }

	d, err := Container{}.NewDemuxer(t.Context(), in(), media.DemuxOptions{PacketLimit: 3})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Fatalf("packet limit: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("after close: %v", err)
	}
	// A limit of the packet count is not an error at the end of the stream.
	d, err = Container{}.NewDemuxer(t.Context(), in(), media.DemuxOptions{PacketLimit: len(units)})
	if err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, d); len(got) != len(units) {
		t.Fatalf("%d packets", len(got))
	}

	if _, err := (Container{}).NewDemuxer(t.Context(), in(), media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (Container{}).NewDemuxer(ctx, in(), media.DemuxOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: %v", err)
	}
	if _, err := (Container{}).NewDemuxer(nil, in(), media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck // A nil context is the case under test.
		t.Errorf("nil context: %v", err)
	}
	if _, err := (Container{}).NewDemuxer(t.Context(), media.Input{}, media.DemuxOptions{}); err == nil {
		t.Error("nil reader")
	}
	// Canceling during reading ends it.
	ctx, cancel = context.WithCancel(t.Context())
	d, err = Container{}.NewDemuxer(ctx, in(), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel while reading: %v", err)
	}
	if _, ok := d.(media.PacketSeeker); ok {
		t.Error("a transport stream does not seek")
	}
	if _, ok := d.(media.StreamLengther); ok {
		t.Error("a transport stream has no length")
	}
}

func TestProbe(t *testing.T) {
	pat, pmt, pes, _ := aacTS(40, 8, linearPTS)
	data := join(pat, pmt, flatten(pes))
	c := Container{}
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"stream", data, true},
		{"five packets", data[:5*188], true},
		{"three packets, then the end", data[:3*188], true},
		{"two packets", data[:2*188], false},
		{"five packets and a cut sixth", data[:5*188+40], true},
		{"empty", nil, false},
		{"zeros", make([]byte, 5000), false},
		{"sync bytes at the wrong stride", bytes.Repeat([]byte{0x47, 0, 0, 0, 0, 0, 0}, 200), false},
		{"ADTS", bytes.Repeat(adtsFrame(1), 40), false},
		{"MP3", bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x00}, 400), false},
		{"a run deep inside other data", append(make([]byte, 1000), data...), false},
		{"a run of four, then a break", bytes.Join([][]byte{data[:4*188], {0x00}, data[4*188:]}, nil), false},
	} {
		got, err := c.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
}
