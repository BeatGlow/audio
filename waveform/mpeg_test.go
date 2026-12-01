package waveform_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac/adts"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/codec/mp3/header"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormDecodesCompressedLibraryTracks(t *testing.T) {
	m4a, err := os.ReadFile("../testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	progressive, err := os.ReadFile("../testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	rawADTS := readMediaFixture(t, "aac-48000.adts")
	first, err := adts.Parse(rawADTS)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		codec string
		rate  int
		data  []byte
	}{
		{
			"stereo MP3",
			header.Identifier,
			44_100,
			readMediaFixture(t, "mp3-left-44100.mp3"),
		},
		{
			"fragmented M4A",
			adts.Identifier,
			48_000,
			m4a,
		},
		{
			"progressive M4A",
			adts.Identifier,
			48_000,
			progressive,
		},
		{
			"raw ADTS AAC",
			adts.Identifier,
			48_000,
			rawADTS,
		},
		{
			"single ADTS frame",
			adts.Identifier,
			48_000,
			rawADTS[:first.FrameLength],
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(tc.data)
			formatCodec, formatRate := audio.ReadSourceFormat(reader)
			if formatCodec != tc.codec || formatRate != tc.rate {
				t.Fatalf("format = %q at %d Hz, want %s at %d Hz", formatCodec, formatRate, tc.codec, tc.rate)
			}
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != waveform.DefaultPoints {
				t.Fatalf("got %d stereo points, want %d", len(peaks), waveform.DefaultPoints)
			}

			var maxLeft, maxRight float32
			for _, peak := range peaks {
				maxLeft = max(maxLeft, peak[0])
				maxRight = max(maxRight, peak[1])
			}
			if tc.codec == header.Identifier {
				if maxLeft < 0.35 || maxRight > 0.05 {
					t.Fatalf("left-only MP3 decoded to peaks %g and %g", maxLeft, maxRight)
				}
			} else if maxLeft > 0.01 || maxRight > 0.01 {
				t.Fatalf("AAC silence decoded to peaks %g and %g", maxLeft, maxRight)
			}
		})
	}
}

func TestWaveFormRejectsOversizedAACSampleTable(t *testing.T) {
	for _, fixture := range []string{
		"../testdata/aac-48000-progressive.m4a",
		"../testdata/aac-48000-fragmented.m4a",
	} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			// A constant-size table can claim a huge sample count in a small box.
			table := bytes.Index(data, []byte("stsz"))
			if table < 0 || len(data)-table < 16 {
				t.Fatal("MP4 fixture is missing its sample size table")
			}
			binary.BigEndian.PutUint32(data[table+8:], 1)
			binary.BigEndian.PutUint32(data[table+12:], 1<<31)
			reader := bytes.NewReader(data)
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if !errors.Is(err, m4a.ErrSampleLimit) || peaks != nil {
				t.Fatalf(
					"WaveForm returned %d peaks and error %v for an oversized AAC sample table",
					len(peaks),
					err,
				)
			}
		})
	}
}

func TestWaveFormBudgetsOnlyTheSelectedAACFragmentTrack(t *testing.T) {
	data, err := os.ReadFile("../testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.NewReader(data)
	want, err := waveform.WaveForm(t.Context(), original, original.Size(), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// This additional fragment has a constant sample size and duration, so its
	// access units do not require a record per sample in the metadata.
	const packets = (1 << 20) + 1
	addFragment := func(trackID uint32) []byte {
		tfhdBody := []byte{0, 2, 0, 0x18}
		tfhdBody = binary.BigEndian.AppendUint32(tfhdBody, trackID)
		tfhdBody = binary.BigEndian.AppendUint32(tfhdBody, 1024)
		tfhdBody = binary.BigEndian.AppendUint32(tfhdBody, 1)
		tfhd := mp4TestBox("tfhd", tfhdBody)
		trun := make([]byte, 12)
		trun[3] = 1 // data offset is present.
		binary.BigEndian.PutUint32(trun[4:], packets)
		mfhd := mp4TestBox("mfhd", []byte{0, 0, 0, 0, 0, 0, 0, 2})
		binary.BigEndian.PutUint32(trun[8:], uint32(8+len(mfhd)+8+len(tfhd)+8+len(trun)+8))
		traf := mp4TestBox("traf", tfhd, mp4TestBox("trun", trun))
		moof := mp4TestBox("moof", mfhd, traf)
		return bytes.Join([][]byte{data, moof, mp4TestBox("mdat", make([]byte, packets))}, nil)
	}
	for _, tc := range []struct {
		name      string
		trackID   uint32
		wantLimit bool
	}{
		{
			name:    "fragment for another track",
			trackID: 2,
		},
		{
			name:      "fragment for the selected AAC track",
			trackID:   1,
			wantLimit: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(addFragment(tc.trackID))
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if tc.wantLimit {
				if !errors.Is(err, m4a.ErrSampleLimit) || peaks != nil {
					t.Fatalf(
						"WaveForm returned %d peaks and error %v after exceeding the AAC track budget",
						len(peaks),
						err,
					)
				}
			} else if err != nil || !slices.Equal(peaks, want) {
				t.Fatalf("another track changed the selected AAC waveform: %v", err)
			}
		})
	}
}

func TestWaveFormKeepsTaggedMP3Mono(t *testing.T) {
	data := readMediaFixture(t, "mp3-gapless-mono-44100.mp3")
	reader := bytes.NewReader(data)
	peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
	if err != nil || len(peaks) != waveform.DefaultPoints {
		t.Fatalf("waveform has %d points and error %v", len(peaks), err)
	}
	var peak float32
	for i, point := range peaks {
		if point[0] != point[1] {
			t.Fatalf("mono waveform differs between sides at point %d: %v", i, point)
		}
		peak = max(peak, point[0])
	}
	if peak < 0.35 {
		t.Fatalf("mono waveform peak = %g, want the recorded tone", peak)
	}
}
