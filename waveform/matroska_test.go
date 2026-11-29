package waveform_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gravity-zero/mkvgo/mkv"
	"github.com/gravity-zero/mkvgo/mkv/writer"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormWithMatroskaPacketLimit(t *testing.T) {
	first := bytes.Repeat([]byte{0, 64}, 64)
	second := bytes.Repeat([]byte{0, 32}, 64)
	rate, channels, depth := float64(48000), uint8(1), uint8(16)
	var buffer bytes.Buffer
	mux, err := writer.NewStreamWriter(&buffer, mkv.SegmentInfo{}, []mkv.Track{
		{
			ID:         1,
			Type:       mkv.AudioTrack,
			Codec:      "A_PCM/INT/LIT",
			IsDefault:  true,
			SampleRate: &rate,
			Channels:   &channels,
			BitDepth:   &depth,
		},
		{
			ID:    2,
			Type:  mkv.VideoTrack,
			Codec: "V_VP8",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, packet := range [][]byte{first, {1, 2, 3}, second} {
		track := uint64(1)
		if i == 1 {
			track = 2
		}
		if err := mux.WriteBlock(mkv.Block{
			TrackNumber: track,
			Timecode:    int64(i),
			Keyframe:    true,
			Data:        packet,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := mux.Close(); err != nil {
		t.Fatal(err)
	}
	data := buffer.Bytes()
	src := bytes.NewReader(data)
	opts := waveform.Options{Points: 2}
	want, err := waveform.WaveForm(t.Context(), src, src.Size(), opts)
	if err != nil || len(want) != 2 || want[0] != [2]float32{0.5, 0.5} || want[1] != [2]float32{0.25, 0.25} {
		t.Fatalf("unlimited waveform = %v, %v", want, err)
	}
	for _, tc := range []struct {
		name  string
		limit int
		err   error
	}{
		{name: "zero is unlimited"},
		{name: "exact limit ignores video", limit: 2},
		{name: "limit includes opening packet", limit: 1, err: audio.ErrMatroskaPacketLimit},
		{name: "negative limit", limit: -1, err: waveform.ErrOptions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := waveform.WaveFormWithMatroskaPacketLimit(t.Context(), src, src.Size(), opts, tc.limit)
			if !errors.Is(err, tc.err) || (tc.err != nil && got != nil) || (tc.err == nil && !slices.Equal(got, want)) {
				t.Fatalf("waveform = %v, %v, want error %v or complete peaks %v", got, err, tc.err, want)
			}
		})
	}
	t.Run("cancellation during packet scan takes precedence", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		offset := bytes.Index(data, second)
		if offset < 0 {
			t.Fatal("missing second audio payload")
		}
		input := &cancelMatroskaScan{
			Reader: src,
			cancel: cancel,
			offset: int64(offset),
		}
		got, err := waveform.WaveFormWithMatroskaPacketLimit(ctx, input, src.Size(), opts, 1)
		if got != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("waveform = %v, %v, want cancellation with no peaks", got, err)
		}
	})
}

type cancelMatroskaScan struct {
	*bytes.Reader
	cancel context.CancelFunc
	offset int64
}

func (r *cancelMatroskaScan) ReadAt(p []byte, off int64) (int, error) {
	// The selected SimpleBlock's short header is immediately before its payload.
	if off >= r.offset-6 && off < r.offset {
		r.cancel()
	}
	return r.Reader.ReadAt(p, off)
}
