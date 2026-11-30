package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac"
	"github.com/BeatGlow/audio/codec/aiff"
	"github.com/BeatGlow/audio/codec/alac"
	"github.com/BeatGlow/audio/codec/dsd"
	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/codec/matroska"
	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/codec/opus"
	"github.com/BeatGlow/audio/codec/vorbis"
	"github.com/BeatGlow/audio/codec/wave"
)

type transcodeFormat struct {
	name        string
	aliases     []string
	extensions  []string
	encoder     audio.EncoderSpec
	encoding    audio.Encoding // Zero keeps the decoder's signed PCM encoding.
	pcmDepths   []int          // In ascending order when the encoder defines discrete depths.
	minBits     int            // Minimum valid signed PCM depth when encoding is zero.
	defaultRate int            // Zero keeps the source rate.
}

var (
	signed16PCM = audio.Encoding{Kind: audio.SignedPCM, Bits: 16}
	float32PCM  = audio.Encoding{Kind: audio.FloatPCM, Bits: 32}
	float64PCM  = audio.Encoding{Kind: audio.FloatPCM, Bits: 64}

	transcodeFormats = []transcodeFormat{
		{name: "wav", aliases: []string{"wave"}, extensions: []string{".wav", ".wave"}, encoder: wave.PCM{}},
		{name: "riff", encoder: wave.PCM{Container: wave.RIFF}},
		{name: "rf64", extensions: []string{".rf64"}, encoder: wave.PCM{Container: wave.RF64}},
		{name: "bw64", extensions: []string{".bw64"}, encoder: wave.PCM{Container: wave.BW64}},
		{name: "wav-float32", encoder: wave.PCM{}, encoding: float32PCM},
		{name: "wav-float64", encoder: wave.PCM{}, encoding: float64PCM},
		{name: "wav-alaw", encoder: wave.ALaw{}, encoding: signed16PCM},
		{name: "wav-mulaw", encoder: wave.MuLaw{}, encoding: signed16PCM},
		{name: "aiff", aliases: []string{"aif"}, extensions: []string{".aif", ".aiff"}, encoder: aiff.PCM{}},
		{name: "aifc", aliases: []string{"aiff-c"}, extensions: []string{".aifc"}, encoder: aiff.AIFC{}},
		{name: "aifc-twos", encoder: aiff.AIFC{Compression: aiff.Twos}, encoding: signed16PCM},
		{name: "aifc-sowt", encoder: aiff.AIFC{Compression: aiff.Sowt}, encoding: signed16PCM},
		{name: "aifc-float32", encoder: aiff.AIFC{Compression: aiff.Float32}, encoding: float32PCM},
		{name: "aifc-float64", encoder: aiff.AIFC{Compression: aiff.Float64}, encoding: float64PCM},
		{name: "aifc-alaw", encoder: aiff.AIFC{Compression: aiff.ALaw}, encoding: signed16PCM},
		{name: "aifc-mulaw", encoder: aiff.AIFC{Compression: aiff.MuLaw}, encoding: signed16PCM},
		{name: "aifc-ima4", encoder: aiff.AIFC{Compression: aiff.IMA4}, encoding: signed16PCM},
		{name: "alac", aliases: []string{"m4a"}, extensions: []string{".m4a", ".mp4"}, encoder: alac.MP4{}, pcmDepths: []int{16, 20, 24, 32}},
		{name: "aac-adts", aliases: []string{"aac"}, extensions: []string{".aac", ".adts"}, encoder: aac.ADTS{}, encoding: float32PCM},
		{name: "aac-mp4", encoder: aac.MP4{}, encoding: float32PCM},
		{name: "flac", extensions: []string{".flac"}, encoder: flac.Native{}, minBits: 8},
		{name: "ogg-flac", extensions: []string{".oga"}, encoder: flac.Ogg{}, minBits: 8},
		{name: "mp3", extensions: []string{".mp3"}, encoder: mp3.CBR{}, encoding: float32PCM},
		{
			name: "opus", aliases: []string{"ogg-opus"}, extensions: []string{".opus", ".oga"},
			encoder: opus.Ogg{}, encoding: float32PCM, defaultRate: 48000,
		},
		{
			name: "vorbis", aliases: []string{"ogg-vorbis"}, extensions: []string{".ogg", ".oga"},
			encoder: vorbis.Ogg{}, encoding: float32PCM,
		},
		{
			name: "matroska-pcm", aliases: []string{"matroska", "mka", "mkv"}, extensions: []string{".mka", ".mkv"},
			encoder: matroska.PCM{}, pcmDepths: []int{16, 24, 32},
		},
		{name: "matroska-pcm-be", encoder: matroska.PCM{BigEndian: true}, pcmDepths: []int{16, 24, 32}},
		{name: "matroska-float32", encoder: matroska.PCM{}, encoding: float32PCM},
		{name: "matroska-float64", encoder: matroska.PCM{}, encoding: float64PCM},
		{name: "matroska-flac", encoder: flac.Matroska{}, minBits: 8},
		{name: "matroska-aac", encoder: aac.Matroska{}, encoding: float32PCM},
		{name: "matroska-opus", encoder: opus.Matroska{}, encoding: float32PCM, defaultRate: 48000},
		{name: "matroska-vorbis", encoder: vorbis.Matroska{}, encoding: float32PCM},
		{
			name: "webm-opus", aliases: []string{"webm"}, extensions: []string{".webm"},
			encoder: opus.Matroska{WebM: true}, encoding: float32PCM, defaultRate: 48000,
		},
		{name: "webm-vorbis", encoder: vorbis.Matroska{WebM: true}, encoding: float32PCM},
		{name: "dsd64", aliases: []string{"dsf"}, extensions: []string{".dsf"}, encoder: dsd.DSD64{}},
		{name: "dsd128", encoder: dsd.DSD128{}},
		{name: "dsd256", encoder: dsd.DSD256{}},
		{name: "dsd512", encoder: dsd.DSD512{}},
		{name: "dsd1024", encoder: dsd.DSD1024{}},
	}
)

func transcodeFormatNames() string {
	names := make([]string, 0, len(transcodeFormats))
	for _, format := range transcodeFormats {
		names = append(names, format.name)
	}
	var lines []string
	for group := range slices.Chunk(names, 7) {
		lines = append(lines, strings.Join(group, ", "))
	}
	return strings.Join(lines, ",\n   ")
}

func selectTranscodeFormat(name, output string, explicit bool) (transcodeFormat, error) {
	if explicit {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "."))
		for _, format := range transcodeFormats {
			if name == format.name || slices.Contains(format.aliases, name) {
				return format, nil
			}
		}
		return transcodeFormat{}, fmt.Errorf("unsupported output format %q", name)
	}

	ext := strings.ToLower(filepath.Ext(output))
	if ext == "" {
		return transcodeFormat{}, errors.New("specify an output extension or use --format")
	}

	var selected transcodeFormat
	var names []string
	for _, format := range transcodeFormats {
		if slices.Contains(format.extensions, ext) {
			selected = format
			names = append(names, format.name)
		}
	}
	switch len(names) {
	case 0:
		return transcodeFormat{}, fmt.Errorf("cannot infer an output format from %q. Use --format", ext)
	case 1:
		return selected, nil
	default:
		return transcodeFormat{}, fmt.Errorf("choose one of %s with --format for %s", strings.Join(names, ", "), ext)
	}
}
