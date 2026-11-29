package audio_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/gravity-zero/mkvgo/mkv"
	"github.com/gravity-zero/mkvgo/mkv/writer"

	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormKeepsALACAndMatroskaChannelsDistinct(t *testing.T) {
	for _, test := range []struct {
		name      string
		data      func(*testing.T) []byte
		leftPeak  float32
		rightPeak float32
	}{
		{
			"Apple Lossless stereo",
			waveformALAC,
			0.5,
			0,
		},
		{
			"Matroska 5.1 with rear-right signal",
			waveformMatroskaPCM,
			0,
			0.35355338,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := bytes.NewReader(test.data(t))
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != waveform.DefaultPoints {
				t.Fatalf("got %d points, want %d", len(peaks), waveform.DefaultPoints)
			}
			var left, right float32
			for _, pair := range peaks {
				left, right = max(left, pair[0]), max(right, pair[1])
			}
			if left != test.leftPeak || right != test.rightPeak {
				t.Fatalf("left and right peaks = %g, %g, want %g, %g", left, right, test.leftPeak, test.rightPeak)
			}
		})
	}
}

func waveformMatroskaPCM(t *testing.T) []byte {
	t.Helper()
	const frames = 240
	channels, depth, rate := uint8(6), uint8(16), float64(48000)
	var file bytes.Buffer
	muxer, err := writer.NewStreamWriter(&file, mkv.SegmentInfo{}, []mkv.Track{{
		ID:         1,
		Type:       mkv.AudioTrack,
		Codec:      "A_PCM/INT/LIT",
		IsDefault:  true,
		Channels:   &channels,
		BitDepth:   &depth,
		SampleRate: &rate,
	}})
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, int(channels)*2*frames)
	for i := range frames {
		binary.LittleEndian.PutUint16(data[(i*int(channels)+5)*2:], 16_384)
	}
	if err := muxer.WriteBlock(mkv.Block{
		TrackNumber: 1,
		Data:        data,
		Keyframe:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := muxer.Close(); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func waveformALAC(t *testing.T) []byte {
	t.Helper()
	const frames = 4096
	pcm := [][]int32{make([]int32, frames), make([]int32, frames)}
	for i := range pcm[0] {
		pcm[0][i] = 16_384
	}
	cookie, packets := alacTestPackets(t, pcm, 16, false)
	binary.BigEndian.PutUint32(cookie[20:], 44_100)
	return alacTestMP4(cookie, packets, false)
}
