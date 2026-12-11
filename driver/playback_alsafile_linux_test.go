//go:build linux && !android && (amd64 || arm64)

package driver

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ebitengine/purego"

	"github.com/BeatGlow/audio"
)

// These tests drive the real ALSA backend through alsa-lib "file" PCMs over a
// "null" slave, so no sound card is needed. The PCMs come from an extra
// config that alsa-lib reads from ALSA_CONFIG_PATH.
//
// alsa-lib reads the environment of the process, and this package loads it
// through purego without cgo, where os.Setenv does not reach the C
// environment. The parent test therefore writes the config and re-executes the
// test binary with the variable set. The child runs the real cases.

const (
	alsaFileSystemConf = "/usr/share/alsa/alsa.conf"
	alsaFileEnvDir     = "BG_ALSAFILE_DIR"
	alsaFileChild      = "TestALSAFilePlaybackChild"
	alsaFileFrames     = 3000
	alsaFileRate       = 48000
	// alsaFileTail is the silence Drain writes before draining: 20 ms, which
	// is more than one period at this rate.
	alsaFileTail = alsaFileRate / 50
)

// PCMs with a 5.1 channel map. The map sits on the null slave, because the
// file plugin rejects a chmap field.
var alsaFileMapped = []string{"pass_s16", "pass_s24", "pass_f32", "pass_loop", "reorder", "pause"}

// PCMs without a channel map.
var alsaFilePlain = []string{"down", "backend"}

// ALSA channel map of the mapped PCMs; RL and RR are the back pair.
const alsaFileChmap = "FL,FR,RL,RR,FC,LFE"

var alsaFileDeviceLayout = audio.Layout{
	audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight, audio.FrontCenter, audio.Subwoofer,
}

// alsaFileSourceDevice is the 5.1 order of a source that already follows the device.
var alsaFileSourceDevice = alsaFileDeviceLayout

func alsaFileConfig(dir string) string {
	var b strings.Builder
	pcm := func(name, slaveExtra string) {
		fmt.Fprintf(&b, "pcm.bg_%s {\n\ttype file\n\tslave.pcm { type null %s }\n\tfile %q\n\tformat raw\n}\n",
			name, slaveExtra, filepath.Join(dir, name+".raw"))
	}
	chmap := fmt.Sprintf("chmap [ %q ]", alsaFileChmap)
	for _, n := range alsaFileMapped {
		pcm(n, chmap)
	}
	for _, n := range alsaFilePlain {
		pcm(n, "")
	}
	return b.String()
}

func TestALSAFilePlayback(t *testing.T) {
	if os.Getenv(alsaFileEnvDir) != "" {
		t.Skip("running inside the child process")
	}
	if _, err := os.Stat(alsaFileSystemConf); err != nil {
		t.Skipf("ALSA config unavailable: %v", err)
	}
	lib, err := purego.Dlopen("libasound.so.2", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("libasound.so.2 unavailable: %v", err)
	}
	_ = purego.Dlclose(lib)

	dir := t.TempDir()
	conf := filepath.Join(dir, "bg.conf")
	if err := os.WriteFile(conf, []byte(alsaFileConfig(dir)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+alsaFileChild+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(),
		"ALSA_CONFIG_PATH="+alsaFileSystemConf+":"+conf,
		alsaFileEnvDir+"="+dir,
	)
	out, err := cmd.CombinedOutput()
	t.Logf("child output:\n%s", out)
	if err != nil {
		t.Fatalf("child process failed: %v", err)
	}
}

func TestALSAFilePlaybackChild(t *testing.T) {
	dir := os.Getenv(alsaFileEnvDir)
	if dir == "" {
		t.Skip("runs only as the child of TestALSAFilePlayback")
	}
	s16 := alsaFileKind[int16]{
		enc: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		val: func(c, i int) int16 { return int16((c+1)*4000 + i%1000 - 500) },
		put: func(b []byte, v int16) []byte { return binary.LittleEndian.AppendUint16(b, uint16(v)) },
	}
	s24 := alsaFileKind[int32]{
		enc: audio.Encoding{Kind: audio.SignedPCM, Bits: 24},
		val: func(c, i int) int32 { return int32((c+1)*1000000 + i%1000*100 - 50000) },
		put: func(b []byte, v int32) []byte { return binary.LittleEndian.AppendUint32(b, uint32(v)) },
	}
	f32 := alsaFileKind[float32]{
		enc: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		val: func(c, i int) float32 { return float32(c+1)*0.1 + float32(i%100)*0.001 },
		put: func(b []byte, v float32) []byte { return binary.LittleEndian.AppendUint32(b, math.Float32bits(v)) },
	}
	reordered := audio.Surround51Layout // FL FR FC LFE BL BR

	t.Run("passthrough int16", func(t *testing.T) {
		alsaFilePass(t, dir, "pass_s16", s16, alsaFileSourceDevice, true, false)
	})
	t.Run("passthrough int32 24-bit", func(t *testing.T) {
		alsaFilePass(t, dir, "pass_s24", s24, alsaFileSourceDevice, true, false)
	})
	t.Run("passthrough float32", func(t *testing.T) {
		alsaFilePass(t, dir, "pass_f32", f32, alsaFileSourceDevice, true, false)
	})
	t.Run("passthrough int16 buffer loop", func(t *testing.T) {
		alsaFilePass(t, dir, "pass_loop", s16, alsaFileSourceDevice, true, true)
	})
	t.Run("reorder", func(t *testing.T) {
		alsaFilePass(t, dir, "reorder", s16, reordered, false, false)
	})
	t.Run("downmix", func(t *testing.T) { alsaFileDownmix(t, dir, f32) })
	t.Run("mixbackend refuses", func(t *testing.T) { alsaFileBackendRefuses(t) })
	t.Run("pause, resume and drop", func(t *testing.T) { alsaFilePause(t, dir, s16) })
}

// alsaFileKind describes how one sample type is generated and serialized.
type alsaFileKind[T audio.Sample] struct {
	enc audio.Encoding
	val func(channel, frame int) T
	put func(dst []byte, v T) []byte
}

// alsaFileSource is an in-memory planar source.
type alsaFileSource[T audio.Sample] struct {
	format audio.Format
	data   audio.Buffer[T]
	pos    int
}

func newAlsaFileSource[T audio.Sample](layout audio.Layout, k alsaFileKind[T]) *alsaFileSource[T] {
	data := make(audio.Buffer[T], len(layout))
	for c := range data {
		data[c] = make([]T, alsaFileFrames)
		for i := range data[c] {
			data[c][i] = k.val(c, i)
		}
	}
	return &alsaFileSource[T]{
		format: audio.Format{RateHz: alsaFileRate, Layout: slices.Clone(layout), Encoding: k.enc},
		data:   data,
	}
}

func (s *alsaFileSource[T]) PCMFormat() audio.Format { return s.format.Clone() }

func (s *alsaFileSource[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	n := min(dst.Frames(), alsaFileFrames-s.pos)
	for c := range dst {
		copy(dst[c][:n], s.data[c][s.pos:s.pos+n])
	}
	s.pos += n
	if s.pos >= alsaFileFrames {
		return n, io.EOF
	}
	return n, nil
}

// openAlsaFile opens a PCM that has the 5.1 channel map.
func openAlsaFile(t *testing.T, dir, name string) (Playback, string) {
	t.Helper()
	pb, err := OpenPlayback(t.Context(), "bg_"+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pb.Close() })
	if got := pb.DeviceLayout(); !slices.Equal(got, alsaFileDeviceLayout) {
		t.Fatalf("device layout %v, want %v", got, alsaFileDeviceLayout)
	}
	return pb, filepath.Join(dir, name+".raw")
}

// alsaFilePass plays a 5.1 source to a mapped PCM and checks the bytes.
func alsaFilePass[T audio.Sample](t *testing.T, dir, name string, k alsaFileKind[T], layout audio.Layout, same, loop bool) {
	pb, path := openAlsaFile(t, dir, name)
	if err := pb.SetMixing(MixAuto); err != nil {
		t.Fatal(err)
	}
	src := newAlsaFileSource(layout, k)
	out, sink, err := Connect[T](pb, audio.Source[T](src))
	if err != nil {
		t.Fatal(err)
	}
	if got := any(out) == any(audio.Source[T](src)); got != same {
		t.Fatalf("source returned unchanged = %v, want %v", got, same)
	}
	format := pb.PCMFormat()
	if !slices.Equal(format.Layout, alsaFileDeviceLayout) {
		t.Fatalf("PCM layout = %v, want %v", format.Layout, alsaFileDeviceLayout)
	}
	if format.RateHz != alsaFileRate {
		t.Fatalf("PCM rate = %d, want %d", format.RateHz, alsaFileRate)
	}
	if format.Encoding != k.enc {
		t.Fatalf("PCM encoding = %+v, want %+v", format.Encoding, k.enc)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	if loop {
		err = alsaFileLoop(out, sink)
	} else {
		var mixer *audio.Mixer[T]
		if mixer, err = audio.NewMixer(sink, out); err == nil {
			err = mixer.Run(ctx)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := pb.Drain(); err != nil {
		t.Fatal(err)
	}
	if err := pb.Close(); err != nil {
		t.Fatal(err)
	}

	// Expected bytes: the source planes in device order, interleaved.
	var want []byte
	for i := range alsaFileFrames {
		for _, ch := range alsaFileDeviceLayout {
			want = k.put(want, src.data[slices.Index(layout, ch)][i])
		}
	}
	alsaFileCompare(t, path, want, len(alsaFileDeviceLayout))
}

// alsaFileLoop copies out to sink with a buffer from audio.BufferFor.
func alsaFileLoop[T audio.Sample](out audio.Source[T], sink audio.Sink[T]) error {
	buf := audio.BufferFor(sink)
	if buf == nil {
		return errors.New("BufferFor returned no buffer")
	}
	for {
		n, err := out.ReadFrames(buf)
		chunk := make(audio.Buffer[T], len(buf))
		for c := range buf {
			chunk[c] = buf[c][:n]
		}
		for chunk.Frames() > 0 {
			w, werr := sink.WriteFrames(chunk)
			if werr != nil {
				return werr
			}
			for c := range chunk {
				chunk[c] = chunk[c][w:]
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// alsaFileCompare checks that the file holds exactly the bytes of want,
// followed by the silence Drain adds.
func alsaFileCompare(t *testing.T, path string, want []byte, channels int) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	width := len(want) / alsaFileFrames / channels
	stride := width * channels
	got = alsaFileTrimTail(t, got, stride)
	if len(got) != len(want) {
		t.Fatalf("file holds %d frames before the drain silence, want %d", len(got)/stride, alsaFileFrames)
	}
	if i := firstDiff(got, want); i >= 0 {
		t.Fatalf("file differs at frame %d byte %d: got % x, want % x", i/stride, i%stride,
			got[i-i%stride:min(len(got), i-i%stride+stride)], want[i-i%stride:i-i%stride+stride])
	}
}

// alsaFileTrimTail checks that data ends in exactly alsaFileTail frames of
// zero bytes, which is silence for every encoding the tests use, and returns
// the frames before them.
func alsaFileTrimTail(t *testing.T, data []byte, stride int) []byte {
	t.Helper()
	data = data[:len(data)/stride*stride]
	tail := alsaFileTail * stride
	if len(data) < tail {
		t.Fatalf("file holds %d frames, fewer than the %d frames of drain silence", len(data)/stride, alsaFileTail)
	}
	if i := slices.IndexFunc(data[len(data)-tail:], func(b byte) bool { return b != 0 }); i >= 0 {
		t.Fatalf("drain silence has a nonzero byte at frame %d of %d", i/stride, alsaFileTail)
	}
	return data[:len(data)-tail]
}

func firstDiff(a, b []byte) int {
	for i := range a {
		if a[i] != b[i] {
			return i
		}
	}
	return -1
}

// alsaFileDownmix plays 5.1 to a PCM without a channel map under MixAuto.
func alsaFileDownmix(t *testing.T, dir string, k alsaFileKind[float32]) {
	pb, err := OpenPlayback(t.Context(), "bg_down")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pb.Close() })
	if err := pb.SetMixing(MixAuto); err != nil {
		t.Fatal(err)
	}
	src := newAlsaFileSource(audio.Surround51Layout, k)
	out, sink, err := Connect[float32](pb, audio.Source[float32](src))
	if err != nil {
		t.Fatal(err)
	}
	if got := pb.PCMFormat().Layout; !slices.Equal(got, audio.StereoLayout) {
		t.Fatalf("PCM layout = %v, want stereo", got)
	}
	if enc := pb.PCMFormat().Encoding; enc != k.enc {
		t.Fatalf("PCM encoding = %+v, want %+v", enc, k.enc)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	mixer, err := audio.NewMixer(sink, out)
	if err != nil {
		t.Fatal(err)
	}
	if err := mixer.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := pb.Drain(); err != nil {
		t.Fatal(err)
	}
	if err := pb.Close(); err != nil {
		t.Fatal(err)
	}

	gains, err := audio.LayoutGains(audio.Surround51Layout, audio.StereoLayout)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "down.raw"))
	if err != nil {
		t.Fatal(err)
	}
	raw = alsaFileTrimTail(t, raw, 8)
	frames := len(raw) / 8
	if frames != alsaFileFrames {
		t.Fatalf("file holds %d frames before the drain silence, want %d", frames, alsaFileFrames)
	}
	heard := false
	for i := range frames {
		for o := range 2 {
			var want float64
			for c, g := range gains[o] {
				want += g * float64(src.data[c][i])
			}
			got := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[(i*2+o)*4:])))
			if got != 0 {
				heard = true
			}
			if math.Abs(got-want) > 1e-5 {
				t.Fatalf("frame %d channel %d = %v, want %v", i, o, got, want)
			}
		}
	}
	if !heard {
		t.Fatal("file holds only silence")
	}
}

func alsaFileBackendRefuses(t *testing.T) {
	pb, err := OpenPlayback(t.Context(), "bg_backend")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pb.Close() })
	if err := pb.SetMixing(MixBackend); err != nil {
		t.Fatal(err)
	}
	src := newAlsaFileSource(audio.Surround51Layout, alsaFileKind[int16]{
		enc: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		val: func(c, i int) int16 { return int16(c + i) },
	})
	_, _, err = Connect[int16](pb, audio.Source[int16](src))
	if !errors.Is(err, audio.ErrFormat) {
		t.Fatalf("Connect error = %v, want audio.ErrFormat", err)
	}
}

// alsaFilePause pauses and resumes between two writes, then drops and writes
// again. The file must hold every frame once, in order: a pause neither loses
// nor repeats frames and inserts no silence. Position must not go back and
// must stay fixed while paused.
func alsaFilePause(t *testing.T, dir string, k alsaFileKind[int16]) {
	pb, path := openAlsaFile(t, dir, "pause")
	src := newAlsaFileSource(alsaFileSourceDevice, k)
	_, sink, err := Connect[int16](pb, audio.Source[int16](src))
	if err != nil {
		t.Fatal(err)
	}
	var last int64
	position := func(when string) int64 {
		t.Helper()
		frames, delay, err := pb.Position()
		if err != nil {
			t.Fatalf("Position %s: %v", when, err)
		}
		if frames < last || delay < 0 {
			t.Fatalf("Position %s = %d, %v; after %d", when, frames, delay, last)
		}
		last = frames
		return frames
	}
	write := func(from, to int) {
		t.Helper()
		chunk := make(audio.Buffer[int16], len(src.data))
		for c := range chunk {
			chunk[c] = src.data[c][from:to]
		}
		if n, err := sink.WriteFrames(chunk); n != to-from || err != nil {
			t.Fatalf("WriteFrames(%d:%d) = %d, %v", from, to, n, err)
		}
	}
	half := alsaFileFrames / 2
	write(0, half)
	position("before pause")
	if err := pb.Pause(); err != nil {
		t.Fatal(err)
	}
	paused := position("at pause")
	time.Sleep(50 * time.Millisecond)
	if got := position("while paused"); got != paused {
		t.Fatalf("Position moved from %d to %d while paused", paused, got)
	}
	if err := pb.Resume(); err != nil {
		t.Fatal(err)
	}
	write(half, alsaFileFrames)
	if err := pb.Drain(); err != nil {
		t.Fatal(err)
	}
	if got := position("after drain"); got != alsaFileFrames {
		t.Fatalf("Position after drain = %d, want %d", got, alsaFileFrames)
	}

	if err := pb.Drop(); err != nil {
		t.Fatal(err)
	}
	if frames, _, err := pb.Position(); frames != 0 || err != nil {
		t.Fatalf("Position after Drop = %d, %v; want 0", frames, err)
	}
	if err := pb.Close(); err != nil {
		t.Fatal(err)
	}

	var want []byte
	for i := range alsaFileFrames {
		for c := range alsaFileDeviceLayout {
			want = k.put(want, src.data[c][i])
		}
	}
	alsaFileCompare(t, path, want, len(alsaFileDeviceLayout))
}
