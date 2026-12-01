package m4a

import (
	"errors"
	"io"
)

const (
	// MetadataReadLimit bounds MP4 metadata reads before track selection.
	MetadataReadLimit = 8 << 20
	// PacketReadLimit bounds MP4 reads while fetching one packet.
	PacketReadLimit = 4 << 20
	// SampleLimit bounds indexed samples in an MP4 audio track.
	SampleLimit = 1 << 20
)

// Bound metadata and sample reads before the MP4 reader can accumulate a
// file-declared payload. The source checks cancellation on each read.
type BoundedInput struct {
	*io.SectionReader
	Remaining int64
}

func (r *BoundedInput) Read(p []byte) (int, error) {
	if r.Remaining <= 0 {
		return 0, errors.New("MP4 decoder read limit exceeded")
	}
	n, err := r.SectionReader.Read(p[:min(int64(len(p)), r.Remaining)])
	r.Remaining -= int64(n)
	return n, err
}
