package tta_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/tta"
	"github.com/BeatGlow/audio/tag"
)

// TestWriteMatchesFFmpeg writes every fixture again from its PCM, with both
// kinds of output, and compares the files with the ones FFmpeg wrote. FFmpeg
// ends its files with an APEv2 tag that names the encoder, which the muxer
// does not write, so the comparison stops where the tag starts.
func TestWriteMatchesFFmpeg(t *testing.T) {
	names, sums := fixtureHashes(t)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			stored := readFile(t, name+".tta")
			want := stripAPE(t, stored)
			f, p, err := planes(t, bytes.NewReader(stored))
			if err != nil {
				t.Fatal(err)
			}
			// A seekable file with a declared count streams its frames.
			path := filepath.Join(t.TempDir(), "out.tta")
			out, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, tta.Container{}, f, p, out, media.WithFrameCount(int64(len(p[0]))))
			if err := out.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("seekable file differs from FFmpeg's: %d and %d bytes", len(got), len(want))
			}
			// Any other output is buffered until the end.
			var buffered bytes.Buffer
			writeFile(t, tta.Container{}, f, p, &buffered)
			if !bytes.Equal(buffered.Bytes(), want) {
				t.Errorf("buffered output differs from FFmpeg's: %d and %d bytes", buffered.Len(), len(want))
			}
			if got := ffmpegPCM(t, got, f.Encoding.Bits); got != sums[name] {
				t.Errorf("FFmpeg decodes our file to %s, want %s", got, sums[name])
			}
		})
	}
}

// stripAPE removes the APEv2 tag, with its header, from the end of a file.
func stripAPE(t testing.TB, file []byte) []byte {
	t.Helper()
	if len(file) < 64 || string(file[len(file)-32:len(file)-24]) != "APETAGEX" {
		t.Fatal("no APEv2 tag at the end")
	}
	size := int(binary.LittleEndian.Uint32(file[len(file)-20:]))
	return file[:len(file)-size-32]
}

func title(s string) tag.Metadata {
	return tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{s}, Scope: tag.ScopeTrack}}, nil)
}

func TestWriteMetadata(t *testing.T) {
	plain := readFile(t, "stereo-16-4097.tta")
	f, p, err := planes(t, bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writeFile(t, tta.Container{}, f, p, &out, media.WithMetadata(title("Leading tag")))
	if !bytes.HasPrefix(out.Bytes(), []byte("ID3")) || !bytes.HasSuffix(out.Bytes(), stripAPE(t, plain)[22:]) {
		t.Fatalf("expected an ID3v2 tag in front of the frames")
	}
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(out.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	if got := rd.Metadata().Title(); got != "Leading tag" {
		t.Errorf("title %q", got)
	}
	// The same through a seekable file, which patches the header and the table
	// after the tag.
	file, err := os.Create(filepath.Join(t.TempDir(), "tag.tta"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	writeFile(t, tta.Container{}, f, p, file, media.WithMetadata(title("Leading tag")), media.WithFrameCount(int64(len(p[0]))))
	data, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, out.Bytes()) {
		t.Errorf("seekable output differs from buffered output")
	}
	_, p2, err := planes(t, bytes.NewReader(data))
	if err != nil || !equalPlanes(p, p2) {
		t.Errorf("round trip: %v", err)
	}
}

func TestWriteErrors(t *testing.T) {
	plain := readFile(t, "stereo-16-4097.tta")
	f, p, err := planes(t, bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	codec, _ := media.LookupCodec("tta")
	t.Run("short count", func(t *testing.T) {
		wr, err := media.NewWriter[int32](t.Context(), &bytes.Buffer{}, tta.Container{}, codec.(media.EncodeCodec), f,
			media.WithFrameCount(int64(len(p[0])+1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wr.WriteFrames(p2buf(p)); err != nil {
			t.Fatal(err)
		}
		if err := wr.Close(); !errors.Is(err, media.ErrFrameCount) {
			t.Errorf("Close = %v, want ErrFrameCount", err)
		}
	})
	t.Run("long count", func(t *testing.T) {
		wr, err := media.NewWriter[int32](t.Context(), &bytes.Buffer{}, tta.Container{}, codec.(media.EncodeCodec), f,
			media.WithFrameCount(int64(len(p[0])-1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wr.WriteFrames(p2buf(p)); !errors.Is(err, media.ErrFrameCount) {
			t.Errorf("WriteFrames = %v, want ErrFrameCount", err)
		}
		_ = wr.Abort()
	})
	t.Run("accepts", func(t *testing.T) {
		if !(tta.Container{}).Accepts("tta") || (tta.Container{}).Accepts("flac") {
			t.Error("Accepts")
		}
	})
	t.Run("two streams", func(t *testing.T) {
		m, err := tta.Container{}.NewMuxer(t.Context(), io.Discard, media.MuxOptions{})
		if err != nil {
			t.Fatal(err)
		}
		s := media.Stream{Codec: "tta", Config: plain[:22]}
		if _, err := m.AddStream(s); err != nil {
			t.Fatal(err)
		}
		if _, err := m.AddStream(s); !errors.Is(err, media.ErrUnsupported) {
			t.Errorf("second AddStream = %v", err)
		}
	})
}

func p2buf(p [][]int32) audio.Buffer[int32] {
	b := make(audio.Buffer[int32], len(p))
	for c := range b {
		b[c] = p[c]
	}
	return b
}
