package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Fixtures by source encoding: an MP3 decodes to 32-bit float; the others
// hold the integer depth in their name.
const (
	float32Source = taggedMP3
	float64Source = "../../testdata/wave-float64-stereo.wav"
	int16Source   = "../../testdata/mono-levels-16000.flac"
	int24Source   = "../../testdata/caf-alac24-stereo-ffmpeg.caf"
	int8Source    = "../../testdata/caf-s8-mono.caf"
)

// Without --depth the output keeps the source depth where the codec holds it
// (tag C, the user's decision of 2026-12-08). A float source writes float
// PCM where the container holds float and 24-bit integers elsewhere; an
// integer depth the codec lacks becomes the narrowest that holds it. --depth
// overrides.
func TestTranscodeDepth(t *testing.T) {
	s := func(bits int) audio.Encoding { return audio.Encoding{Kind: audio.SignedPCM, Bits: bits} }
	f := func(bits int) audio.Encoding { return audio.Encoding{Kind: audio.FloatPCM, Bits: bits} }
	tests := []struct {
		name, input, ext, format, depth string
		codec                           media.CodecID
		want                            audio.Encoding
	}{
		{"float to WAVE stays float", float32Source, ".wav", "", "", "pcm-f32le", f(32)},
		{"float to AIFF-C stays float", float32Source, ".aifc", "", "", "pcm-f32be", f(32)},
		{"float to AIFF is 24-bit", float32Source, ".aiff", "", "", "pcm-s24be", s(24)},
		{"float to FLAC is 24-bit", float32Source, ".flac", "", "", "flac", s(24)},
		{"float to ALAC is 24-bit", float32Source, ".m4a", "", "", "alac", s(24)},
		{"float to TTA is 24-bit", float32Source, ".tta", "", "", "tta", s(24)},
		{"float64 to WAVE stays float64", float64Source, ".wav", "", "", "pcm-f64le", f(64)},
		{"float64 to FLAC is 24-bit", float64Source, ".flac", "", "", "flac", s(24)},
		{"16-bit to WAVE", int16Source, ".wav", "", "", "pcm-s16le", s(16)},
		{"16-bit to FLAC", int16Source, ".flac", "", "", "flac", s(16)},
		{"16-bit to ALAC", int16Source, ".m4a", "", "", "alac", s(16)},
		{"16-bit to TTA", int16Source, ".tta", "", "", "tta", s(16)},
		{"24-bit to WAVE", int24Source, ".wav", "", "", "pcm-s24le", s(24)},
		{"24-bit to TTA", int24Source, ".tta", "", "", "tta", s(24)},
		{"8-bit to WAVE is unsigned 8-bit", int8Source, ".wav", "", "", "pcm-u8", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}},
		{"8-bit to FLAC", int8Source, ".flac", "", "", "flac", s(8)},
		{"8-bit to ALAC is 16-bit", int8Source, ".m4a", "", "", "alac", s(16)},
		{"A-law keeps 16-bit input", float32Source, ".wav", "wave/alaw", "", "alaw", s(16)},
		{"named codec keeps its depth", float32Source, ".wav", "wave/pcm-s24le", "", "pcm-s24le", s(24)},
		{"named codec with its own depth", float32Source, ".wav", "wave/pcm-s24le", "24", "pcm-s24le", s(24)},
		{"--depth 16 on WAVE", float32Source, ".wav", "", "16", "pcm-s16le", s(16)},
		{"--depth 24 on WAVE", int16Source, ".wav", "", "24", "pcm-s24le", s(24)},
		{"--depth 8 on WAVE is unsigned", float32Source, ".wav", "", "8", "pcm-u8", audio.Encoding{Kind: audio.UnsignedPCM, Bits: 8}},
		{"--depth f32 on WAVE", int16Source, ".wav", "", "f32", "pcm-f32le", f(32)},
		{"--depth 24 on AIFF", float32Source, ".aiff", "", "24", "pcm-s24be", s(24)},
		{"--depth 8 on AIFF is signed", float32Source, ".aiff", "", "8", "pcm-s8", s(8)},
		{"--depth 20 on FLAC", float32Source, ".flac", "", "20", "flac", s(20)},
		{"--depth 16 on ALAC", float32Source, ".m4a", "", "16", "alac", s(16)},
		{"--depth 16 on TTA", int24Source, ".tta", "", "16", "tta", s(16)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output"+test.ext)
			args := []string{"ba", "transcode"}
			if test.format != "" {
				args = append(args, "--format", test.format)
			}
			if test.depth != "" {
				args = append(args, "--depth", test.depth)
			}
			if err := newCommand(io.Discard, io.Discard).Run(t.Context(), append(args, test.input, path)); err != nil {
				t.Fatal(err)
			}
			info := probeFile(t, path)
			if len(info.Streams) != 1 || info.Streams[0].Codec != test.codec || info.Streams[0].Format.Encoding != test.want {
				t.Fatalf("streams = %+v, want %s with %+v", info.Streams, test.codec, test.want)
			}
		})
	}
}

// nearestDepth falls back to the widest integer depth when none holds the
// source, as for 32-bit integers in TTA1 (tag C).
func TestNearestDepthWidest(t *testing.T) {
	held := []audio.Encoding{{Kind: audio.SignedPCM, Bits: 8}, {Kind: audio.SignedPCM, Bits: 16}, {Kind: audio.SignedPCM, Bits: 24}}
	got, ok := nearestDepth(audio.Encoding{Kind: audio.SignedPCM, Bits: 32}, held)
	if !ok || got != (audio.Encoding{Kind: audio.SignedPCM, Bits: 24}) {
		t.Fatalf("nearestDepth = %+v, %v, want 24-bit", got, ok)
	}
}

// Depths the target codec cannot hold fail before any output is written.
// The limits come from the formats: FLAC 4 to 32 bits (RFC 9639; the encoder
// writes 8 to 32), ALAC 16, 20, 24 and 32, TTA1 8, 16 and 24, G.711 from
// 16-bit PCM, and lossy codecs and DSD with no PCM depth.
func TestTranscodeRejectsDepths(t *testing.T) {
	tests := []struct{ name, ext, format, depth, message string }{
		{"not a depth", ".wav", "", "deep", "not a bit count"},
		{"WAVE 20", ".wav", "", "20", "wave holds no PCM codec for --depth 20"},
		{"AIFF float", ".aiff", "", "f32", "aiff holds no PCM codec for --depth f32"},
		{"named codec conflicts", ".wav", "wave/pcm-s24le", "16", "pcm-s24le holds 24-bit integer samples, not --depth 16"},
		{"FLAC float", ".flac", "", "f32", "flac holds 8- to 32-bit integer samples, not --depth f32"},
		{"FLAC 33", ".flac", "", "33", "flac holds 8- to 32-bit integer samples"},
		{"ALAC 18", ".m4a", "", "18", "alac holds 16, 20, 24, 32-bit integer samples"},
		{"TTA 32", ".tta", "", "32", "tta holds 8, 16, 24-bit integer samples"},
		{"A-law 24", ".wav", "wave/alaw", "24", "alaw holds 16-bit integer samples"},
		{"MP3", ".mp3", "", "16", "--depth applies to PCM and lossless codecs, not mp3"},
		{"DSD", ".dsf", "", "24", "--depth applies to PCM and lossless codecs, not dsd"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "output"+test.ext)
			args := []string{"ba", "transcode", "--depth", test.depth}
			if test.format != "" {
				args = append(args, "--format", test.format)
			}
			err := newCommand(io.Discard, io.Discard).Run(t.Context(), append(args, taggedMP3, path))
			if err == nil || !strings.Contains(err.Error(), test.message) {
				t.Fatalf("error = %v, want %q", err, test.message)
			}
		})
	}
}

func probeFile(t *testing.T, path string) media.Info {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	info, err := media.Probe(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	return info
}
