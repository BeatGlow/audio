package cdda_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/cue"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/codec/pcm"
	"github.com/BeatGlow/audio/media/container/cdda"
)

var _ = pcm.S16LE

const sheet = `FILE "./disc side a.bin" BINARY
  TRACK 01 AUDIO
    INDEX 00 00:00:00
    INDEX 01 00:00:01
  TRACK 02 MODE1/2352
    INDEX 00 00:00:03
    INDEX 01 00:00:04
FILE "b.bin" BINARY
  TRACK 03 AUDIO
    INDEX 01 00:00:00
`

// writeBIN writes sectors whose samples are the given values, left and the
// negated value right.
func writeBIN(t testing.TB, path string, samples ...int16) {
	t.Helper()
	data := make([]byte, len(samples)*2352)
	for sector, sample := range samples {
		for frame := range 588 {
			at := sector*2352 + frame*4
			binary.LittleEndian.PutUint16(data[at:], uint16(sample+int16(frame)))
			binary.LittleEndian.PutUint16(data[at+2:], uint16(-sample))
		}
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeDisc(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	writeBIN(t, filepath.Join(dir, "disc side a.bin"), 10, 20, 21, 99, 99)
	writeBIN(t, filepath.Join(dir, "b.bin"), 30)
	path := filepath.Join(dir, "album.CUE")
	if err := os.WriteFile(path, []byte(sheet), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openFile(t testing.TB, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// discPCM returns the PCM of sectors written by writeBIN.
func discPCM(samples ...int16) [2][]int16 {
	var out [2][]int16
	for _, sample := range samples {
		for frame := range int16(588) {
			out[0] = append(out[0], sample+frame)
			out[1] = append(out[1], -sample)
		}
	}
	return out
}

// readPCM reads packets and returns the samples, starting skip frames in.
func readPCM(t testing.TB, d media.Demuxer, skip int64) [2][]int16 {
	t.Helper()
	var out [2][]int16
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Data)%4 != 0 || int64(len(p.Data)/4) != p.Duration {
			t.Fatalf("packet of %d bytes lasts %d frames", len(p.Data), p.Duration)
		}
		for at := 0; at < len(p.Data); at += 4 {
			if skip > 0 {
				skip--
				continue
			}
			out[0] = append(out[0], int16(binary.LittleEndian.Uint16(p.Data[at:])))
			out[1] = append(out[1], int16(binary.LittleEndian.Uint16(p.Data[at+2:])))
		}
	}
}

func TestBINCUE(t *testing.T) {
	path := writeDisc(t)
	for _, tc := range []struct {
		name    string
		track   int // -1 for the whole disc.
		seek    int64
		sectors []int16
		err     error
	}{
		{"whole disc", -1, 3*588 - 1, []int16{10, 20, 21, 30}, nil},
		{"hidden pregap", 0, 27, []int16{10}, nil},
		{"track one", 1, 588 + 2, []int16{20, 21}, nil},
		{"track three", 3, 0, []int16{30}, nil},
		{"data track", 2, 0, nil, audio.ErrInvalidTrack},
		{"absent track", 4, 0, nil, audio.ErrInvalidTrack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o media.DemuxOptions
			if tc.track >= 0 {
				o = media.DemuxOptions{Track: tc.track, TrackSelected: true}
			}
			for _, how := range []string{"handle", "OpenFile"} {
				in := media.Input{Reader: openFile(t, path), Size: -1}
				oo := o
				if how == "OpenFile" {
					text, _ := os.ReadFile(path)
					in = media.Input{Reader: bytes.NewReader(text), Size: -1}
					oo.OpenFile = func(name string) (io.ReadSeeker, error) { return os.Open(filepath.Join(filepath.Dir(path), name)) }
				}
				d, err := cdda.Container{}.NewDemuxer(t.Context(), in, oo)
				if tc.err != nil {
					if !errors.Is(err, tc.err) {
						t.Fatalf("%s: error %v, want %v", how, err, tc.err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", how, err)
				}
				want := discPCM(tc.sectors...)
				s := d.Streams()[0]
				if s.Codec != "pcm-s16le" || s.TimeBase != 44100 || s.Frames != int64(len(want[0])) || s.Config != nil {
					t.Fatalf("stream %+v", s)
				}
				if f := s.Format; !slices.Equal(f.Layout, audio.Layout{audio.FrontLeft, audio.FrontRight}) || f.RateHz != 44100 || f.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: 16}) {
					t.Fatalf("format %+v", f)
				}
				if n := s.Metadata.TrackCount(); n != 2 {
					t.Fatalf("track count %d", n)
				}
				got := readPCM(t, d, 0)
				if !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
					t.Fatalf("%s: PCM differs", how)
				}
				// Seek the way the reader does: land at or before the
				// target, then discard.
				landed, err := d.(media.PacketSeeker).SeekPacket(0, tc.seek)
				if err != nil || landed > tc.seek {
					t.Fatalf("seek landed at %d, %v", landed, err)
				}
				tail := readPCM(t, d, tc.seek-landed)
				if !slices.Equal(tail[0], want[0][tc.seek:]) || !slices.Equal(tail[1], want[1][tc.seek:]) {
					t.Fatalf("%s: PCM after seek to %d differs", how, tc.seek)
				}
				_ = d.Close()
			}
		})
	}
}

// The demuxer lands on the start of a sector, at most 587 frames early.
// TestBINCUEWithFS reads a CUE album whose BIN files come only from an
// fs.FS, as from a share, through media.WithFS.
func TestBINCUEWithFS(t *testing.T) {
	path := writeDisc(t)
	fsys := fstest.MapFS{}
	for _, name := range []string{"album.CUE", "disc side a.bin", "b.bin"} {
		data, err := os.ReadFile(filepath.Join(filepath.Dir(path), name))
		if err != nil {
			t.Fatal(err)
		}
		fsys["Music/"+name] = &fstest.MapFile{Data: data}
	}
	sheet, err := fsys.Open("Music/album.CUE")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sheet.Close() }()
	r, err := media.NewReader[int16](t.Context(), sheet.(io.Reader), media.WithFS(fsys, "Music/album.CUE"), media.WithTrack(3))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	buf := audio.NewBuffer[int16](2, 4096)
	var got [2][]int16
	for {
		n, err := r.ReadFrames(buf)
		got[0] = append(got[0], buf[0][:n]...)
		got[1] = append(got[1], buf[1][:n]...)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if want := discPCM(30); !slices.Equal(got[0], want[0]) || !slices.Equal(got[1], want[1]) {
		t.Fatalf("track 3 = %d frames, want %d", len(got[0]), len(want[0]))
	}
}

func TestSeekLandsOnSectors(t *testing.T) {
	d, err := cdda.Container{}.NewDemuxer(t.Context(), media.Input{Reader: openFile(t, writeDisc(t)), Size: -1}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	total := d.Streams()[0].Frames
	seeker := d.(media.PacketSeeker)
	for _, pts := range []int64{0, 1, 587, 588, 589, 1176, 2*588 + 100, total - 1, total} {
		landed, err := seeker.SeekPacket(0, pts)
		if err != nil {
			t.Fatal(err)
		}
		want := pts / 588 * 588
		if pts == total {
			want = total
		}
		if landed != want {
			t.Errorf("seek %d landed at %d, want %d", pts, landed, want)
		}
		p, err := d.ReadPacket()
		switch {
		case pts == total && !errors.Is(err, io.EOF):
			t.Errorf("read at the end = %v, %v", p.PTS, err)
		case pts < total && (err != nil || p.PTS != landed):
			t.Errorf("seek %d: packet at %d, %v", pts, p.PTS, err)
		}
	}
	for _, pts := range []int64{-1, total + 1} {
		if _, err := seeker.SeekPacket(0, pts); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("seek %d: %v", pts, err)
		}
	}
	if _, err := seeker.SeekPacket(1, 0); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("seek in a missing stream: %v", err)
	}
}

// fakeDrive serves the sectors of an enhanced CD.
type fakeDrive struct{ toc []byte }

func (*fakeDrive) Read([]byte) (int, error) { return 0, io.EOF }

func (*fakeDrive) readSectors(dst []byte, sector int64) error {
	if sector < 0 || sector+int64(len(dst)/2352) > 4 {
		return fmt.Errorf("drive rejected a read into the data session")
	}
	for offset := 0; offset < len(dst); offset += 4 {
		binary.LittleEndian.PutUint16(dst[offset:], uint16(10+sector+int64(offset/2352)))
	}
	return nil
}

func (d *fakeDrive) Tracks() ([]cdda.Track, error) { return cdda.ParseTOC(d.toc, d.readSectors) }

var enhancedTOC = []byte{
	0, 57, 1, 2,
	1, 0x10, 0, 1, 0, 0, 0, 0, 0, 2, 1,
	1, 0x10, 0, 2, 0, 0, 0, 0, 0, 2, 3,
	1, 0x10, 0, 0xa2, 0, 0, 0, 0, 0, 2, 4,
	2, 0x14, 0, 3, 0, 0, 0, 0, 2, 32, 0,
	2, 0x14, 0, 0xa2, 0, 0, 0, 0, 2, 34, 0,
}

func TestEnhancedCDStopsAtAudioSessionLeadOut(t *testing.T) {
	// MMC full TOC with two audio tracks in session 1 and data in session 2.
	// Track 1 starts at LBA 1, so sector 0 is hidden pregap audio.
	drive := &fakeDrive{toc: enhancedTOC}
	if !(cdda.Container{}).MatchInput(drive) {
		t.Fatal("the drive is not matched")
	}
	for _, tc := range []struct {
		name    string
		track   int
		sectors []int16
	}{
		{"all recorded audio", -1, []int16{10, 11, 12, 13}},
		{"hidden audio", 0, []int16{10}},
		{"last audio track", 2, []int16{13}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := media.DemuxOptions{Track: tc.track, TrackSelected: tc.track >= 0}
			d, err := cdda.Container{}.NewDemuxer(t.Context(), media.Input{Reader: drive, Size: -1}, o)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = d.Close() }()
			if n := d.Streams()[0].Metadata.TrackCount(); n != 2 {
				t.Fatalf("track count %d", n)
			}
			if f := d.Streams()[0].Frames; f != int64(len(tc.sectors)*588) {
				t.Fatalf("frames %d", f)
			}
			got := readPCM(t, d, 0)
			for i, v := range tc.sectors {
				if got[0][i*588] != v {
					t.Errorf("sector %d starts with %d, want %d", i, got[0][i*588], v)
				}
			}
		})
	}
}

func TestMatchInput(t *testing.T) {
	c := cdda.Container{}
	dir := t.TempDir()
	for name, want := range map[string]bool{"a.cue": true, "b.CUE": true, "c.Cue": true, "d.bin": false, "e.wav": false, "cue": false} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := c.MatchInput(openFile(t, path)); got != want {
			t.Errorf("%s: match = %v, want %v", name, got, want)
		}
	}
	if c.MatchInput(bytes.NewReader(nil)) || c.MatchInput((*os.File)(nil)) {
		t.Error("matched a handle that is not a disc")
	}
	if c.MatchInput(openFile(t, "/dev/null")) {
		t.Error("matched /dev/null")
	}
	if ok, err := c.Probe(t.Context(), bytes.NewReader([]byte(sheet)), int64(len(sheet))); ok || err != nil {
		t.Errorf("probe = %v, %v", ok, err)
	}
	if got := c.Extensions(); !slices.Equal(got, []string{".cue"}) {
		t.Errorf("extensions %v", got)
	}
}

func TestErrors(t *testing.T) {
	c := cdda.Container{}
	path := writeDisc(t)
	text, _ := os.ReadFile(path)
	forward := func(b []byte) media.Input { return media.Input{Reader: bytes.NewReader(b), Size: -1} }

	//lint:ignore SA1012 a nil context is the case under test
	if _, err := c.NewDemuxer(nil, media.Input{Reader: openFile(t, path)}, media.DemuxOptions{}); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	if _, err := c.NewDemuxer(t.Context(), forward(text), media.DemuxOptions{}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("sheet without a file system: %v", err)
	}
	if _, err := c.NewDemuxer(t.Context(), media.Input{}, media.DemuxOptions{}); err == nil {
		t.Error("nil input")
	}
	bad := filepath.Join(t.TempDir(), "bad.cue")
	writeBIN(t, filepath.Join(filepath.Dir(bad), "disc.bin"), 1)
	if err := os.WriteFile(bad, []byte("FILE disc.bin BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.NewDemuxer(t.Context(), media.Input{Reader: openFile(t, bad)}, media.DemuxOptions{}); !errors.Is(err, cue.ErrSheet) {
		t.Errorf("malformed geometry: %v", err)
	}
	escape := filepath.Join(t.TempDir(), "escape.cue")
	if err := os.WriteFile(escape, []byte("FILE ../x.bin BINARY\n  TRACK 01 AUDIO\n    INDEX 01 00:00:00\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.NewDemuxer(t.Context(), media.Input{Reader: openFile(t, escape)}, media.DemuxOptions{}); !errors.Is(err, cue.ErrSheet) {
		t.Errorf("path outside the sheet's directory: %v", err)
	}
	empty := &fakeDrive{toc: []byte{0, 2, 1, 1}}
	if _, err := c.NewDemuxer(t.Context(), media.Input{Reader: empty}, media.DemuxOptions{}); !errors.Is(err, media.ErrUnsupported) {
		t.Errorf("disc without audio: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	d, err := c.NewDemuxer(ctx, media.Input{Reader: openFile(t, path)}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled read: %v", err)
	}
	_ = d.Close()
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("closed: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Errorf("second close: %v", err)
	}
	d, err = c.NewDemuxer(t.Context(), media.Input{Reader: openFile(t, path)}, media.DemuxOptions{PacketLimit: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, media.ErrPacketLimit) {
		t.Errorf("packet limit: %v", err)
	}
}

func TestMetadataNone(t *testing.T) {
	d, err := cdda.Container{}.NewDemuxer(t.Context(), media.Input{Reader: openFile(t, writeDisc(t))}, media.DemuxOptions{Metadata: media.MetadataNone})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if n := d.Streams()[0].Metadata.TrackCount(); n != 0 {
		t.Errorf("track count %d", n)
	}
}

func TestMapping(t *testing.T) {
	var found bool
	for _, m := range media.Mappings(cdda.Name) {
		found = found || m.Codec() == "pcm-s16le"
		if _, _, err := m.Describe(media.Stream{}); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("describe: %v", err)
		}
	}
	if !found {
		t.Error("no mapping for pcm-s16le")
	}
}
