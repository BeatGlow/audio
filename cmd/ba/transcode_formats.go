package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BeatGlow/audio"
)

type transcodeFormat struct {
	aliases     []string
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

	transcodePolicies = map[string]transcodeFormat{
		"wav":              {aliases: []string{"wave"}},
		"wav-float32":      {encoding: float32PCM},
		"wav-float64":      {encoding: float64PCM},
		"wav-alaw":         {encoding: signed16PCM},
		"wav-mulaw":        {encoding: signed16PCM},
		"aiff":             {aliases: []string{"aif"}},
		"aifc":             {aliases: []string{"aiff-c"}},
		"aifc-twos":        {encoding: signed16PCM},
		"aifc-sowt":        {encoding: signed16PCM},
		"aifc-float32":     {encoding: float32PCM},
		"aifc-float64":     {encoding: float64PCM},
		"aifc-alaw":        {encoding: signed16PCM},
		"aifc-mulaw":       {encoding: signed16PCM},
		"aifc-ima4":        {encoding: signed16PCM},
		"alac":             {aliases: []string{"m4a"}, pcmDepths: []int{16, 20, 24, 32}},
		"aac-adts":         {aliases: []string{"aac"}, encoding: float32PCM},
		"aac-mp4":          {encoding: float32PCM},
		"flac":             {minBits: 8},
		"ogg-flac":         {minBits: 8},
		"mp3":              {encoding: float32PCM},
		"opus":             {aliases: []string{"ogg-opus"}, encoding: float32PCM, defaultRate: 48000},
		"vorbis":           {aliases: []string{"ogg-vorbis"}, encoding: float32PCM},
		"matroska-pcm":     {aliases: []string{"matroska", "mka", "mkv"}, pcmDepths: []int{16, 24, 32}},
		"matroska-pcm-be":  {pcmDepths: []int{16, 24, 32}},
		"matroska-float32": {encoding: float32PCM},
		"matroska-float64": {encoding: float64PCM},
		"matroska-flac":    {minBits: 8},
		"matroska-aac":     {encoding: float32PCM},
		"matroska-opus":    {encoding: float32PCM, defaultRate: 48000},
		"matroska-vorbis":  {encoding: float32PCM},
		"webm-opus":        {aliases: []string{"webm"}, encoding: float32PCM, defaultRate: 48000},
		"webm-vorbis":      {encoding: float32PCM},
		"dsd64":            {aliases: []string{"dsf"}},
	}
)

func transcodeFormatNames() string {
	encoders := audio.RegisteredEncoders()
	names := make([]string, 0, len(encoders))
	for _, reg := range encoders {
		names = append(names, reg.Name)
	}
	slices.Sort(names)
	var lines []string
	for group := range slices.Chunk(names, 7) {
		lines = append(lines, strings.Join(group, ", "))
	}
	return strings.Join(lines, ",\n   ")
}

// extensionDefaults selects a preferred encoder for shared suffixes.
var extensionDefaults = map[string]string{
	".wav":  "wav",
	".wave": "wav",
	".aifc": "aifc",
	".m4a":  "alac",
	".mp4":  "alac",
	".ogg":  "vorbis",
	".mka":  "matroska-pcm",
	".mkv":  "matroska-pcm",
	".webm": "webm-opus",
	".dsf":  "dsd64",
}

func selectTranscodeFormat(name, output string, explicit bool) (transcodeFormat, error) {
	encoders := audio.RegisteredEncoders()
	if explicit {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "."))
		for _, reg := range encoders {
			if strings.EqualFold(reg.Name, name) {
				return transcodeTarget(reg), nil
			}
		}
		for _, reg := range encoders {
			if slices.Contains(transcodePolicies[reg.Name].aliases, name) {
				return transcodeTarget(reg), nil
			}
		}
		return transcodeFormat{}, fmt.Errorf("unsupported output format %q", name)
	}

	ext := strings.ToLower(filepath.Ext(output))
	if ext == "" {
		return transcodeFormat{}, errors.New("specify an output extension or use --format")
	}

	var selected audio.Registration
	var names []string
	for _, reg := range encoders {
		if slices.Contains(reg.Extensions, ext) {
			if reg.Name == extensionDefaults[ext] {
				return transcodeTarget(reg), nil
			}
			selected = reg
			names = append(names, reg.Name)
		}
	}
	switch len(names) {
	case 0:
		return transcodeFormat{}, fmt.Errorf("cannot infer an output format from %q. Use --format", ext)
	case 1:
		return transcodeTarget(selected), nil
	default:
		slices.Sort(names)
		return transcodeFormat{}, fmt.Errorf("choose one of %s with --format for %s", strings.Join(names, ", "), ext)
	}
}

func transcodeTarget(reg audio.Registration) transcodeFormat {
	target := transcodePolicies[reg.Name]
	target.encoder = reg.OpenEncoder
	return target
}
