package demoplay

import (
	"errors"
	"io"
	"slices"

	"github.com/BeatGlow/audio/pcm"
)

// Join reads the sources sequentially, continuing after each source's EOF.
func Join(format pcm.Format, parts ...pcm.Source[float32]) pcm.Source[float32] {
	return &playlist{format: format.Clone(), parts: slices.Clone(parts)}
}

type playlist struct {
	format pcm.Format
	parts  []pcm.Source[float32]
	view   [2][]float32
}

func (p *playlist) PCMFormat() pcm.Format { return p.format.Clone() }

func (p *playlist) ReadFrames(dst pcm.Buffer[float32]) (int, error) {
	if len(dst) != len(p.format.Layout) || len(dst) > len(p.view) {
		return 0, pcm.ErrFormat
	}
	total, written := dst.Samples(), 0
	for written < total && len(p.parts) > 0 {
		for ch, plane := range dst {
			p.view[ch] = plane[written:total:total]
		}
		n, err := p.parts[0].ReadFrames(p.view[:len(dst)])
		written += n
		switch {
		case errors.Is(err, io.EOF):
			p.parts[0] = nil
			p.parts = p.parts[1:]
		case err != nil:
			return written, err
		case n == 0:
			return written, io.ErrNoProgress
		}
	}
	if len(p.parts) == 0 {
		return written, io.EOF
	}
	return written, nil
}

// Bounded exposes at most frames from a continuous source.
func Bounded(source pcm.Source[float32], frames int) pcm.Source[float32] {
	return &bounded{source: source, remaining: frames}
}

type bounded struct {
	source    pcm.Source[float32]
	remaining int
	view      [2][]float32
}

func (s *bounded) PCMFormat() pcm.Format { return s.source.PCMFormat() }

func (s *bounded) ReadFrames(dst pcm.Buffer[float32]) (int, error) {
	if s.remaining == 0 {
		return 0, io.EOF
	}
	if len(dst) == 0 || len(dst) > len(s.view) {
		return 0, pcm.ErrFormat
	}
	size := min(s.remaining, dst.Samples())
	for i, p := range dst {
		s.view[i] = p[:size:size]
	}
	n, err := s.source.ReadFrames(s.view[:len(dst)])
	s.remaining -= n
	if err == nil && s.remaining == 0 {
		err = io.EOF
	}
	return n, err
}
