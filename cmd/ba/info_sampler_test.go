package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// loopedWAV is 100 frames of silent 8 kHz mono 16-bit PCM with a smpl
// chunk: unity note 67 and one forward loop of frames 10 to 89.
func loopedWAV(t *testing.T) string {
	t.Helper()
	le := binary.LittleEndian
	var smpl []byte
	// Manufacturer, product, sample period (ns), unity note, pitch
	// fraction, SMPTE format and offset, loop count, sampler data size,
	// then the loop: cue ID, type (forward), start, end (inclusive),
	// fraction, play count.
	for _, v := range []uint32{0, 0, 125000, 67, 0, 0, 0, 1, 0, 1, 0, 10, 89, 0, 0} {
		smpl = le.AppendUint32(smpl, v)
	}
	var b []byte
	b = append(b, "RIFF\x00\x00\x00\x00WAVEfmt "...)
	b = le.AppendUint32(b, 16)
	b = le.AppendUint16(b, 1)     // PCM
	b = le.AppendUint16(b, 1)     // channels
	b = le.AppendUint32(b, 8000)  // rate
	b = le.AppendUint32(b, 16000) // bytes per second
	b = le.AppendUint16(b, 2)     // block align
	b = le.AppendUint16(b, 16)    // bits
	b = append(b, "data"...)
	b = le.AppendUint32(b, 200)
	b = append(b, make([]byte, 200)...)
	b = append(b, "smpl"...)
	b = le.AppendUint32(b, uint32(len(smpl)))
	b = append(b, smpl...)
	le.PutUint32(b[4:], uint32(len(b)-8))
	path := filepath.Join(t.TempDir(), "looped.wav")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInfoReportsSampleLoop(t *testing.T) {
	path := loopedWAV(t)
	var text bytes.Buffer
	if err := newCommand(&text, io.Discard).Run(t.Context(), []string{"ba", "info", path}); err != nil {
		t.Fatal(err)
	}
	want := "unity note 67, forward loop of frames 10 to 89\n"
	if !strings.HasSuffix(text.String(), want) {
		t.Errorf("info output:\n%s\nwant it to end with %q", text.String(), want)
	}

	var out bytes.Buffer
	if err := newCommand(&out, io.Discard).Run(t.Context(), []string{"ba", "info", "--json", path}); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Streams []struct {
			UnityNote *int `json:"unity_note"`
			Loops     []struct {
				StartFrame int64  `json:"start_frame"`
				EndFrame   int64  `json:"end_frame"`
				Mode       string `json:"mode"`
			} `json:"loops"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	s := got.Streams[0]
	if s.UnityNote == nil || *s.UnityNote != 67 || len(s.Loops) != 1 ||
		s.Loops[0].StartFrame != 10 || s.Loops[0].EndFrame != 90 || s.Loops[0].Mode != "forward" {
		t.Errorf("JSON info:\n%s", out.Bytes())
	}
}
