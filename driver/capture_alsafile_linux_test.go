//go:build linux && !android && (amd64 || arm64)

package driver

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ebitengine/purego"

	"github.com/BeatGlow/audio"
)

// These tests open the real ALSA capture backend through alsa-lib PCMs that
// need no sound card: a "file" PCM whose infile supplies the recorded frames,
// and a bare "null" PCM. Like the playback tests they re-execute the test
// binary with ALSA_CONFIG_PATH set, because alsa-lib reads the C environment,
// which os.Setenv does not reach without cgo.
//
// The PCM semantics follow the alsa-lib documentation,
// https://www.alsa-project.org/alsa-doc/alsa-lib/pcm.html and the "file" and
// "null" plugin sections of https://www.alsa-project.org/alsa-doc/alsa-lib/pcm_plugins.html.
// The deterministic cases of blocking, cancellation, Close and overrun run
// against a fake device in driver/alsa, because a file or null PCM has no
// clock and never blocks.

const (
	alsaCapDirEnv  = "BG_ALSACAP_DIR"
	alsaCapChild   = "TestALSAFileCaptureChild"
	alsaCapFrames  = 4000
	alsaCapRate    = 48000
	alsaCapMinimum = 480 // frames to read before the checks end
)

func alsaCapValue(channel, frame int) int16 {
	return int16((channel+1)*3000 + frame%1000)
}

func alsaCapConfig(dir string) string {
	return fmt.Sprintf(`pcm.bgcap_file {
	type file
	slave.pcm { type null }
	infile %q
	file %q
	format raw
	hint { show on description "BeatGlow file capture" }
}
pcm.bgcap_null {
	type null
	hint { show on description "BeatGlow null capture" }
}
`, filepath.Join(dir, "in.raw"), filepath.Join(dir, "out.raw"))
}

func TestALSAFileCapture(t *testing.T) {
	if os.Getenv(alsaCapDirEnv) != "" {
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
	var raw []byte
	for i := range alsaCapFrames {
		for c := range 2 {
			raw = binary.LittleEndian.AppendUint16(raw, uint16(alsaCapValue(c, i)))
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "in.raw"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(dir, "bg.conf")
	if err := os.WriteFile(conf, []byte(alsaCapConfig(dir)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+alsaCapChild+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(),
		"ALSA_CONFIG_PATH="+alsaFileSystemConf+":"+conf,
		alsaCapDirEnv+"="+dir,
	)
	out, err := cmd.CombinedOutput()
	t.Logf("child output:\n%s", out)
	if err != nil {
		t.Fatalf("child process failed: %v", err)
	}
}

func TestALSAFileCaptureChild(t *testing.T) {
	if os.Getenv(alsaCapDirEnv) == "" {
		t.Skip("runs only as the child of TestALSAFileCapture")
	}
	stereo := audio.Layout{audio.FrontLeft, audio.FrontRight}
	s16 := audio.Encoding{Kind: audio.SignedPCM, Bits: 16}

	t.Run("lists inputs", func(t *testing.T) {
		inputs, err := ListCaptureInputs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"bgcap_file", "bgcap_null"} {
			if !slices.ContainsFunc(inputs, func(in CaptureInput) bool { return in.ID == id }) {
				t.Errorf("input %q missing from %v", id, inputs)
			}
		}
	})

	t.Run("reads the recorded frames", func(t *testing.T) {
		c, err := OpenCapture[int16](t.Context(), "bgcap_file", audio.Format{RateHz: alsaCapRate, Layout: stereo, Encoding: s16})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		format := c.PCMFormat()
		if format.RateHz != alsaCapRate || !slices.Equal(format.Layout, stereo) || format.Encoding != s16 {
			t.Fatalf("PCMFormat = %+v, want %d Hz stereo S16", format, alsaCapRate)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		dst := audio.NewBuffer[int16](2, 256)
		var got [2][]int16
		for len(got[0]) < alsaCapMinimum {
			n, err := c.ReadFramesContext(ctx, dst)
			if err != nil {
				t.Fatalf("read after %d frames: %v", len(got[0]), err)
			}
			if n == 0 {
				t.Fatal("read returned no frames and no error")
			}
			for ch := range got {
				got[ch] = append(got[ch], dst[ch][:n]...)
			}
		}
		// The skip-ahead policy may drop frames when the PCM reports a
		// backlog, which a clockless file PCM can. Compare only when none
		// were dropped.
		if c.Dropped() != 0 {
			t.Logf("Dropped = %d: the PCM reported a backlog; the content check is skipped", c.Dropped())
			return
		}
		for ch := range got {
			for i := range min(len(got[ch]), alsaCapFrames) {
				if got[ch][i] != alsaCapValue(ch, i) {
					t.Fatalf("channel %d frame %d = %d, want %d", ch, i, got[ch][i], alsaCapValue(ch, i))
				}
			}
		}
	})

	t.Run("negotiates float32", func(t *testing.T) {
		c, err := OpenCapture[float32](t.Context(), "bgcap_null", audio.Format{RateHz: alsaCapRate, Layout: stereo, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		if got := c.PCMFormat(); got.Encoding.Kind != audio.FloatPCM || got.RateHz != alsaCapRate {
			t.Fatalf("PCMFormat = %+v, want float32 at %d Hz", got, alsaCapRate)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if n, err := c.ReadFramesContext(ctx, audio.NewBuffer[float32](2, 128)); err != nil || n == 0 {
			t.Fatalf("read = %d, %v", n, err)
		}
	})

	t.Run("reads after the reader lags", func(t *testing.T) {
		c, err := OpenCapture[int16](t.Context(), "bgcap_null", audio.Format{RateHz: alsaCapRate, Layout: stereo, Encoding: s16})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		time.Sleep(300 * time.Millisecond) // longer than the 80 ms buffer
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if n, err := c.ReadFramesContext(ctx, audio.NewBuffer[int16](2, 128)); err != nil || n == 0 {
			t.Fatalf("read after lag = %d, %v", n, err)
		}
		// A null PCM has no clock, so it may report no backlog at all. The
		// exact Dropped accounting is checked against the fake device.
		t.Logf("Dropped after a 300 ms lag: %d", c.Dropped())
	})
}
