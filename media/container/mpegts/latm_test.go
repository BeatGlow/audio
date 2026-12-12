package mpegts_test

import (
	"bytes"
	"io"
	"math"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// TestLATM reads latm.ts, which ffmpeg made from the same sine with
// -mpegts_flags +latm: stream type 0x11, AAC in LATM and LOAS. ffprobe's packet
// sizes include the LOAS header, so only the count and the times are checked.
func TestLATM(t *testing.T) {
	data := readFile(t, "latm.ts")
	want := ffprobePackets["latm.ts"]
	d := open(t, data, true)
	s := d.Streams()
	if len(s) != 1 || s[0].Codec != "aac" || s[0].Format.RateHz != 48000 || s[0].TimeBase != 48000 || len(s[0].Config) == 0 {
		t.Fatalf("streams %+v", s)
	}
	for i := 0; ; i++ {
		p, err := d.ReadPacket()
		if err == io.EOF {
			if i != len(want) {
				t.Fatalf("%d packets, ffprobe finds %d", i, len(want))
			}
			break
		}
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		if i >= len(want) {
			t.Fatalf("packet %d beyond the %d ffprobe finds", i, len(want))
		}
		if ticks := float64(p.PTS) * 90000 / 48000; math.Abs(ticks-float64(want[i][0]-want[0][0])) > 2 || p.Duration != 1024 {
			t.Fatalf("packet %d: pts %d (%.1f ticks), ffprobe says %d", i, p.PTS, ticks, want[i][0]-want[0][0])
		}
	}

	r, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	var pcm []float32
	buf := audio.Buffer[float32]{make([]float32, 1000)}
	for {
		n, err := r.ReadFrames(buf)
		pcm = append(pcm, buf[0][:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if hz := frequency(pcm[4096:], 48000); math.Abs(hz-1000) > 10 {
		t.Errorf("tone of %.1f Hz, want 1000", hz)
	}
}
