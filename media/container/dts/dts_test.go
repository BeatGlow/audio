package dts_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/matroska"
)

// xllRefs are the SHA-256 digests of the 32-bit little-endian PCM that
// ffmpeg's decoder writes for the fixtures, which is the signed 24-bit
// output shifted left by eight. See testdata/README.md.
var xllRefs = map[string]string{
	"xll-51":               "66e3589c88257c786294d58b910f475402849dbc38a7131135df0ebe82ec8f58",
	"xll-71-residual":      "df4df4fd68d7a44c401c6cf64114b78653affed8fc00dca974f2dfd40845e280",
	"xll-core-scalable-18": "fecb94d7d93b754000c97ad612daa018049a160dc976f355bd199f7be32ccd0c",
	"xll-xch-61":           "7789b81f65d899a94116f5cf25562053c24240b7461aba209fcaeef7c80eb438",
}

func digestShifted(pcm [][]int32) string {
	h := sha256.New()
	var b [4]byte
	for i := range pcm[0] {
		for _, plane := range pcm {
			binary.LittleEndian.PutUint32(b[:], uint32(plane[i]<<8))
			_, _ = h.Write(b[:])
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestLosslessMatchesReferenceDecoder(t *testing.T) {
	for name, want := range xllRefs {
		for _, forward := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/forward=%v", name, forward), func(t *testing.T) {
				r := decode[int32](t, readFile(t, refDir+name+".dts"), forward)
				if r.openErr != nil {
					t.Fatal(r.openErr)
				}
				if r.format.RateHz != 48000 || r.format.Encoding.Bits != 24 {
					t.Errorf("format %+v", r.format)
				}
				if got := digestShifted(r.pcm); got != want {
					t.Errorf("PCM digest %s, ffmpeg %s", got, want)
				}
				if forward && r.known {
					t.Errorf("forward-only input counted %d frames", r.count)
				}
				if !forward && (!r.known || r.count != int64(frames(r.pcm))) {
					t.Errorf("count %d/%v, decoded %d", r.count, r.known, frames(r.pcm))
				}
			})
		}
	}
}

// TestLosslessMatchesPublicReference compares the 5.1 stream with the
// public-domain per-channel reference. The reference omits the 1024 samples
// of lead-in the decoder emits while the lossless frame is delayed.
func TestLosslessMatchesPublicReference(t *testing.T) {
	r := decode[int32](t, readFile(t, refDir+"xll-51.dts"), false)
	if r.openErr != nil {
		t.Fatal(r.openErr)
	}
	for ch, name := range []string{"L", "R", "C", "LFE", "Ls", "Rs"} {
		wav := readFile(t, refDir+"xll-51-"+name+".wav")
		pcm := wav[len(wav)-(len(wav)-44)/3*3:]
		for i := 0; i < len(pcm)/3; i++ {
			want := (int32(pcm[3*i]) | int32(pcm[3*i+1])<<8 | int32(pcm[3*i+2])<<16) << 8 >> 8
			if got := r.pcm[ch][1024+i]; got != want {
				t.Fatalf("%s sample %d: got %d, want %d", name, i, got, want)
			}
		}
	}
}

// TestCoreMatchesReference checks the Core fixtures against the float
// reference PCM of the codec tests, to 100 dB, through the whole path.
func TestCoreMatchesReference(t *testing.T) {
	files, _ := filepath.Glob(refDir + "core-*.f32le")
	if len(files) == 0 {
		t.Fatal("no references")
	}
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".f32le")
		t.Run(name, func(t *testing.T) {
			r := decode[float32](t, readFile(t, refDir+name+".dts"), false)
			if r.openErr != nil {
				t.Fatal(r.openErr)
			}
			ref := readFile(t, f)
			channels := len(r.pcm)
			if len(ref) != frames(r.pcm)*channels*4 {
				t.Fatalf("decoded %d frames of %d channels, reference has %d bytes", frames(r.pcm), channels, len(ref))
			}
			for ch := range channels {
				var signal, diff float64
				for i, s := range r.pcm[ch] {
					want := float64(math.Float32frombits(binary.LittleEndian.Uint32(ref[4*(i*channels+ch):])))
					signal += want * want
					diff += (float64(s) - want) * (float64(s) - want)
				}
				if snr := 10 * math.Log10(signal/diff); snr < 100 {
					t.Errorf("channel %d: %.1f dB", ch, snr)
				}
			}
		})
	}
}

// TestMatchesUnitDecoding decodes every fixture unit by unit with the codec
// package and expects the container to give the same PCM.
func TestMatchesUnitDecoding(t *testing.T) {
	files, _ := filepath.Glob(refDir + "*.dts")
	for _, f := range files {
		name := filepath.Base(f)
		if name == "core-auxiliary.dts" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			data := readFile(t, f)
			got := decode[int32](t, data, false)
			if got.openErr != nil {
				t.Fatal(got.openErr)
			}
			if got.end != io.EOF {
				t.Errorf("ended with %v", got.end)
			}
			if n := frames(got.pcm); n == 0 || int64(n) != got.count {
				t.Errorf("decoded %d frames, counted %d", n, got.count)
			}
			fwd := decode[int32](t, data, true)
			if !samePCM(got.pcm, fwd.pcm) {
				t.Error("forward-only decode differs")
			}
			us := units(t, data)
			want := int64(0)
			for _, u := range us {
				info, err := scan(u)
				if err != nil {
					t.Fatal(err)
				}
				want += int64(info)
			}
			if want != got.count {
				t.Errorf("units last %d samples, container counted %d", want, got.count)
			}
		})
	}
}

func TestDTSHDFile(t *testing.T) {
	stream := readFile(t, refDir+"xll-51.dts")
	raw := decode[int32](t, stream, false)
	file := dtshd(stream, audioHeader(48000, 3, 1024, 2048, 0x3f, 1024), []byte("trailing chunk data")...)
	for _, forward := range []bool{false, true} {
		t.Run(fmt.Sprintf("forward=%v", forward), func(t *testing.T) {
			r := decode[int32](t, file, forward)
			if r.openErr != nil {
				t.Fatal(r.openErr)
			}
			// The header says 2048 samples after 1024 of padding.
			if !r.known || r.count != 2048 || frames(r.pcm) != 2048 {
				t.Fatalf("count %d/%v, decoded %d", r.count, r.known, frames(r.pcm))
			}
			for ch := range r.pcm {
				for i, s := range r.pcm[ch] {
					if s != raw.pcm[ch][1024+i] {
						t.Fatalf("channel %d frame %d: %d, raw stream %d", ch, i, s, raw.pcm[ch][1024+i])
					}
				}
			}
		})
	}
	t.Run("no audio chunk", func(t *testing.T) {
		r := decode[int32](t, dtshd(stream, nil), false)
		if r.openErr != nil {
			t.Fatal(r.openErr)
		}
		if !samePCM(r.pcm, raw.pcm) || !r.known || r.count != 3072 {
			t.Errorf("decoded %d frames, count %d/%v", frames(r.pcm), r.count, r.known)
		}
	})
	t.Run("stream chunk cut short", func(t *testing.T) {
		r := decode[int32](t, dtshd(stream, nil)[:len(dtshd(stream, nil))-5000], false)
		if r.openErr != nil {
			t.Fatal(r.openErr)
		}
		if frames(r.pcm) < 1024 || r.end == nil || r.end == io.EOF {
			t.Errorf("decoded %d frames, ended with %v", frames(r.pcm), r.end)
		}
	})
	t.Run("no stream chunk", func(t *testing.T) {
		r := decode[int32](t, chunk("DTSHDHDR", make([]byte, 16)), false)
		if r.openErr == nil {
			t.Fatal("opened")
		}
	})
}

func TestLeadingID3(t *testing.T) {
	tag := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x10"), make([]byte, 16)...)
	stream := readFile(t, ownDir+"stereo-core.dts")
	plain := decode[float32](t, stream, false)
	for name, data := range map[string][]byte{
		"dts":     append(bytes.Clone(tag), stream...),
		"dtshd":   append(bytes.Clone(tag), dtshd(stream, nil)...),
		"hd-only": dtshd(stream, nil),
	} {
		t.Run(name, func(t *testing.T) {
			r := decode[float32](t, data, false)
			if r.openErr != nil {
				t.Fatal(r.openErr)
			}
			if !samePCM(plain.pcm, r.pcm) {
				t.Error("PCM differs")
			}
		})
	}
}

// TestMatroskaParity decodes the same packets as a Matroska file and as a
// bare stream.
func TestMatroskaParity(t *testing.T) {
	raw := decode[float32](t, readFile(t, ownDir+"stereo-core.dts"), false)
	mka := decode[float32](t, readFile(t, ownDir+"stereo-core.mka"), false)
	if raw.openErr != nil || mka.openErr != nil {
		t.Fatal(raw.openErr, mka.openErr)
	}
	if !raw.format.Equal(mka.format) {
		t.Fatalf("format %+v, matroska %+v", raw.format, mka.format)
	}
	n := min(frames(raw.pcm), frames(mka.pcm))
	for ch := range raw.pcm {
		for i := range n {
			if raw.pcm[ch][i] != mka.pcm[ch][i] {
				t.Fatalf("channel %d frame %d differs", ch, i)
			}
		}
	}
	if frames(raw.pcm) < 24000 {
		t.Errorf("decoded %d frames", frames(raw.pcm))
	}
}

func TestSeek(t *testing.T) {
	stream := readFile(t, ownDir+"stereo-core.dts")
	for _, name := range []string{"raw", "hd"} {
		data := stream
		if name == "hd" {
			data = dtshd(stream, nil)
		}
		t.Run(name, func(t *testing.T) {
			full := decode[float32](t, data, false)
			rd, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rd.Close() }()
			seeker, ok := any(rd).(audio.FrameSeeker)
			if !ok {
				t.Fatal("not seekable")
			}
			total := frames(full.pcm)
			for _, target := range []int{0, 1, 511, 512, 9000, total / 2, total - 1, total} {
				if err := seeker.SeekFrame(int64(target)); err != nil {
					t.Fatalf("seek %d: %v", target, err)
				}
				tail := make([][]float32, len(full.pcm))
				buf := make(audio.Buffer[float32], len(tail))
				for ch := range buf {
					buf[ch] = make([]float32, 300)
				}
				for {
					n, err := rd.ReadFrames(buf)
					for ch := range tail {
						tail[ch] = append(tail[ch], buf[ch][:n]...)
					}
					if err != nil {
						break
					}
				}
				if got, want := frames(tail), total-target; got != want {
					t.Fatalf("seek %d: read %d frames, want %d", target, got, want)
				}
				// The Core predictor settles within the pre-roll, so the
				// result matches the straight decode closely.
				var worst float64
				for ch := range tail {
					for i, s := range tail[ch] {
						worst = max(worst, math.Abs(float64(s-full.pcm[ch][target+i])))
					}
				}
				if worst > 1e-3 {
					t.Errorf("seek %d: worst difference %g", target, worst)
				}
			}
		})
	}
	t.Run("forward-only", func(t *testing.T) {
		rd, err := media.NewReader[float32](t.Context(), onlyReader{bytes.NewReader(stream)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rd.Close() }()
		if s, ok := any(rd).(audio.FrameSeeker); ok && s.SeekFrame(100) == nil {
			t.Error("forward-only input seeked")
		}
	})
}

// TestSeekLossless seeks within the lossless stream, where each frame is
// self-contained once its synchronization point is found.
func TestSeekLossless(t *testing.T) {
	data := readFile(t, refDir+"xll-51.dts")
	full := decode[int32](t, data, false)
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	for _, target := range []int{0, 1024, 1500, 2047, 2048, 3000} {
		if err := rd.(audio.FrameSeeker).SeekFrame(int64(target)); err != nil {
			t.Fatalf("seek %d: %v", target, err)
		}
		buf := make(audio.Buffer[int32], 6)
		for ch := range buf {
			buf[ch] = make([]int32, 64)
		}
		n, err := rd.ReadFrames(buf)
		if n == 0 {
			t.Fatalf("seek %d: %v", target, err)
		}
		for ch := range buf {
			for i := range n {
				if buf[ch][i] != full.pcm[ch][target+i] {
					t.Fatalf("seek %d: channel %d frame %d differs", target, ch, i)
				}
			}
		}
	}
}

func TestPacketsAndDemuxerDetails(t *testing.T) {
	stream := readFile(t, refDir+"xll-71-residual.dts")
	us := units(t, stream)
	dem := openDemuxer(t, stream)
	s := dem.Streams()
	if len(s) != 1 || s[0].Codec != "dts" || s[0].TimeBase != 48000 || s[0].Frames != media.NoTime || s[0].Format.RateHz != 48000 || len(s[0].Format.Layout) != 8 {
		t.Fatalf("stream %+v", s)
	}
	offset := int64(0)
	for i, u := range us {
		p, err := dem.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(p.Data, u) || p.Offset != offset || p.Duration != 512 || p.PTS != int64(i)*512 {
			t.Fatalf("packet %d: %d bytes at %d, pts %d, duration %d", i, len(p.Data), p.Offset, p.PTS, p.Duration)
		}
		offset += int64(len(u))
	}
	if _, err := dem.ReadPacket(); err != io.EOF {
		t.Fatalf("after the last packet: %v", err)
	}
}

func openDemuxer(t testing.TB, data []byte) media.Demuxer {
	t.Helper()
	var c media.DemuxContainer
	for _, x := range media.Containers() {
		if x.Name() == "dts" {
			c = x.(media.DemuxContainer)
		}
	}
	if c == nil {
		t.Fatal("not registered")
	}
	in := media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
	d, err := c.NewDemuxer(context.Background(), in, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestRejectsAndDamage(t *testing.T) {
	core := readFile(t, ownDir+"stereo-core.dts")
	t.Run("little-endian packing", func(t *testing.T) {
		swapped := bytes.Clone(core)
		for i := 0; i+1 < len(swapped); i += 2 {
			swapped[i], swapped[i+1] = swapped[i+1], swapped[i]
		}
		r := decode[float32](t, swapped, false)
		if !isUnsupported(r.openErr) {
			t.Fatalf("open: %v", r.openErr)
		}
	})
	t.Run("not DTS", func(t *testing.T) {
		if r := decode[float32](t, bytes.Repeat([]byte{1, 2, 3, 4}, 100), false); r.openErr == nil {
			t.Fatal("opened")
		}
	})
	t.Run("zero padding", func(t *testing.T) {
		r := decode[float32](t, append(bytes.Clone(core), make([]byte, 300)...), false)
		if r.openErr != nil || r.end != io.EOF {
			t.Fatalf("open %v, end %v", r.openErr, r.end)
		}
		if plain := decode[float32](t, core, false); !samePCM(plain.pcm, r.pcm) {
			t.Error("PCM differs")
		}
	})
	t.Run("garbage after units", func(t *testing.T) {
		r := decode[float32](t, append(bytes.Clone(core), bytes.Repeat([]byte{0xaa}, 300)...), false)
		if r.openErr != nil || r.end == io.EOF || r.end == nil {
			t.Fatalf("open %v, end %v", r.openErr, r.end)
		}
		if frames(r.pcm) < 20000 {
			t.Errorf("decoded %d frames before the error", frames(r.pcm))
		}
	})
	t.Run("truncated", func(t *testing.T) {
		for _, cut := range []int{0, 1, 4, 9, 100, 3000} {
			r := decode[float32](t, core[:len(core)-cut], false)
			if r.openErr != nil {
				t.Fatalf("cut %d: %v", cut, r.openErr)
			}
			if cut != 0 && (r.end == nil || r.end == io.EOF) {
				t.Errorf("cut %d: ended with %v", cut, r.end)
			}
		}
	})
	t.Run("leading junk units", func(t *testing.T) {
		// A lossless stream cut before its first synchronization point
		// starts at the first one.
		stream := readFile(t, refDir+"xll-51.dts")
		us := units(t, stream)
		r := decode[int32](t, stream[len(us[0]):], false)
		if r.openErr == nil {
			// Frame 0 held the delay. Frame 1 has a sync point or the
			// open reports it. Either is acceptable; not a panic.
			if frames(r.pcm) == 0 {
				t.Error("no PCM")
			}
		}
	})
}

func TestPacketLimitAndCancel(t *testing.T) {
	core := readFile(t, ownDir+"stereo-core.dts")
	var c media.DemuxContainer
	for _, x := range media.Containers() {
		if x.Name() == "dts" {
			c = x.(media.DemuxContainer)
		}
	}
	d, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(core), Size: -1}, media.DemuxOptions{PacketLimit: 3})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := d.ReadPacket(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.ReadPacket(); err == nil || err == io.EOF {
		t.Errorf("past the limit: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.NewDemuxer(ctx, media.Input{Reader: bytes.NewReader(core), Size: -1}, media.DemuxOptions{}); err == nil {
		t.Error("canceled context opened")
	}
	if _, err := c.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(core), Size: -1}, media.DemuxOptions{TrackSelected: true}); err == nil {
		t.Error("track selection accepted")
	}
}

func TestProbe(t *testing.T) {
	core := readFile(t, ownDir+"stereo-core.dts")
	var c media.DemuxContainer
	for _, x := range media.Containers() {
		if x.Name() == "dts" {
			c = x.(media.DemuxContainer)
		}
	}
	probe := func(b []byte) bool {
		ok, err := c.Probe(t.Context(), bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for name, tc := range map[string]struct {
		data []byte
		want bool
	}{
		"core":       {core, true},
		"core head":  {core[:6000], true},
		"dtshd":      {dtshd(core, nil), true},
		"magic only": {[]byte("DTSHDHDR"), true},
		"exss":       {readFile(t, refDir+"xll-51.dts"), true},
		"empty":      {nil, false},
		"short":      {core[:3], false},
		"id3":        {[]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), false},
		"zeros":      {make([]byte, 4096), false},
		"bad next":   {append(bytes.Clone(core[:1024]), bytes.Repeat([]byte{9}, 100)...), false},
	} {
		if got := probe(tc.data); got != tc.want {
			t.Errorf("%s: probe %v, want %v", name, got, tc.want)
		}
	}
}

// TestDTSHDFixture opens the committed DTS-HD file, which wraps xll-51.dts
// with an AUPR-HDR that declares 2048 samples after 1024 of padding.
func TestDTSHDFixture(t *testing.T) {
	file := readFile(t, ownDir+"xll-51.dtshd")
	raw := decode[int32](t, readFile(t, refDir+"xll-51.dts"), false)
	r := decode[int32](t, file, false)
	if r.openErr != nil {
		t.Fatal(r.openErr)
	}
	if !r.known || r.count != 2048 || frames(r.pcm) != 2048 {
		t.Fatalf("count %d/%v, %d frames", r.count, r.known, frames(r.pcm))
	}
	for ch := range r.pcm {
		for i, s := range r.pcm[ch] {
			if s != raw.pcm[ch][1024+i] {
				t.Fatalf("channel %d frame %d differs", ch, i)
			}
		}
	}
	d := openDemuxer(t, file)
	s := d.Streams()[0]
	if s.Frames != 2048 || s.PreSkip != 1024 || s.TimeBase != 48000 {
		t.Errorf("stream %+v", s)
	}
	p, err := d.ReadPacket()
	if err != nil || p.Offset != int64(len(file)-34164) || !p.Sync {
		t.Errorf("first packet at %d, sync %v: %v", p.Offset, p.Sync, err)
	}
}
