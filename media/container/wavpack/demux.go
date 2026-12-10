package wavpack

import (
	"bufio"
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/wavpack"
	"github.com/BeatGlow/audio/media"
)

// NewDemuxer implements media.DemuxContainer.
func (Container) NewDemuxer(ctx context.Context, in media.Input, o media.DemuxOptions) (media.Demuxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if o.TrackSelected {
		return nil, errorf("%w", media.ErrTrackSelectionUnsupported)
	}
	var r io.Reader
	var section *io.SectionReader
	if in.RandomAccess() {
		section = io.NewSectionReader(in.At, 0, in.Size)
		r = section
	} else {
		r = bufio.NewReaderSize(in.Reader, 4096)
	}
	prefix, err := peek(r, section)
	if err != nil {
		return nil, errorf("%w", err)
	}
	switch {
	case wavpack.IsDSD(prefix):
		return newDSDDemuxer(ctx, r, o)
	case wavpack.IsPCM(prefix):
		return newPCMDemuxer(ctx, r, section != nil, o)
	}
	return nil, errorf("%w: not a supported WavPack block", media.ErrUnsupported)
}

// peek returns the first bytes of the input, leaving the position at its
// start.
func peek(r io.Reader, section *io.SectionReader) ([]byte, error) {
	if section != nil {
		prefix := make([]byte, wavpack.HeaderSize)
		_, err := section.ReadAt(prefix, 0)
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return prefix, err
	}
	prefix, err := r.(*bufio.Reader).Peek(wavpack.HeaderSize)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return prefix, err
}
