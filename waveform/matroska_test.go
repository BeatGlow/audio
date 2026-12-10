package waveform_test

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormPacketLimit(t *testing.T) {
	first := bytes.Repeat([]byte{0, 64}, 64)
	second := bytes.Repeat([]byte{0, 32}, 64)
	// One unknown-sized Segment, two tracks, and two clusters. The first
	// cluster is unknown-sized and carries the interleaved video block.
	data := []byte{
		0x1a, 0x45, 0xdf, 0xa3, 0x8b, 0x42, 0x82, 0x88, 'm', 'a', 't', 'r', 'o', 's', 'k', 'a',
		0x18, 0x53, 0x80, 0x67, 0xff,
		0x16, 0x54, 0xae, 0x6b, 0xb5,
		0xae, 0xa4, 0xd7, 0x81, 1, 0x83, 0x81, 2, 0x86, 0x8d,
		'A', '_', 'P', 'C', 'M', '/', 'I', 'N', 'T', '/', 'L', 'I', 'T',
		0xe1, 0x8d, 0xb5, 0x84, 0x47, 0x3b, 0x80, 0, 0x9f, 0x81, 1, 0x62, 0x64, 0x81, 16,
		0xae, 0x8d, 0xd7, 0x81, 2, 0x83, 0x81, 1, 0x86, 0x85, 'V', '_', 'V', 'P', '8',
		0x1f, 0x43, 0xb6, 0x75, 0xff, 0xe7, 0x81, 0,
		0xa3, 0x40, 0x84, 0x81, 0, 0, 0x80,
	}
	data = append(data, first...)
	data = append(data, 0xa3, 0x87, 0x82, 0, 1, 0x80, 1, 2, 3)
	data = append(data, 0x1f, 0x43, 0xb6, 0x75, 0x40, 0x8a, 0xe7, 0x81, 2)
	data = append(data, 0xa3, 0x40, 0x84, 0x81, 0, 0, 0x80)
	data = append(data, second...)
	src := bytes.NewReader(data)
	opts := waveform.Options{Points: 2}
	want, err := waveform.File(t.Context(), src, src.Size(), opts)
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
		{name: "limit includes opening packet", limit: 1, err: media.ErrPacketLimit},
		{name: "negative limit", limit: -1, err: waveform.ErrOptions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := waveform.File(t.Context(), src, src.Size(), withLimit(opts, tc.limit))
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
		got, err := waveform.File(ctx, input, src.Size(), withLimit(opts, 1))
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
	// Cancel when a read reaches the second audio payload.
	if off < r.offset && off+int64(len(p)) > r.offset {
		r.cancel()
	}
	return r.Reader.ReadAt(p, off)
}

func withLimit(o waveform.Options, limit int) waveform.Options {
	o.PacketLimit = limit
	return o
}
