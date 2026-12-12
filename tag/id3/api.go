// Package id3 reads and writes ID3v2 tags.
//
// [Parse] reads the tag at the start of an input as [tag.Metadata] and reports its
// length, so a caller can skip to the audio. [Encode] builds an ID3v2.4 tag.
package id3

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// ErrNoTag means the input does not start with an ID3v2 tag.
var ErrNoTag = errors.New("id3: no ID3v2 tag")

// Parse reads the ID3v2 tag at the start of r, which holds size bytes. It
// returns the metadata and the length of the tag in bytes, including its
// header and any footer, so a caller can skip to the audio.
//
// Parse fails with ErrNoTag when the input does not start with a tag and with
// an error wrapping io.ErrUnexpectedEOF when the tag is longer than size. A
// frame that cannot be read is left out and does not fail the parse, as when
// a file is played. Artwork keeps a reference to r, which must stay readable
// for as long as the artwork is used.
func Parse(ctx context.Context, r io.ReaderAt, size int64) (tag.Metadata, int64, error) {
	if ctx == nil {
		return tag.Metadata{}, 0, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return tag.Metadata{}, 0, err
	}
	var head [tagdata.ID3HeaderSize]byte
	if size < tagdata.ID3HeaderSize {
		return tag.Metadata{}, 0, ErrNoTag
	}
	if _, err := r.ReadAt(head[:], 0); err != nil && !errors.Is(err, io.EOF) {
		return tag.Metadata{}, 0, fmt.Errorf("id3: %w", err)
	}
	if string(head[:len(tagdata.ID3Signature)]) != tagdata.ID3Signature {
		return tag.Metadata{}, 0, ErrNoTag
	}
	length, ok := tagdata.ID3LeadingSize(head[:])
	if !ok {
		return tag.Metadata{}, 0, fmt.Errorf("id3: invalid ID3v2 header: %w", ErrNoTag)
	}
	if length > size {
		return tag.Metadata{}, 0, fmt.Errorf("id3: tag of %d bytes in %d: %w", length, size, io.ErrUnexpectedEOF)
	}
	source := tagdata.WithReadContext(ctx, r)
	// A malformed optional frame can leave usable fields from earlier frames.
	result, _ := tagdata.ReadID3Tags(source, length)
	if err := ctx.Err(); err != nil {
		return tag.Metadata{}, 0, err
	}
	return result.Metadata(), length, nil
}

// Options configures Encode.
type Options struct {
	// Strict makes metadata the tag cannot store fail the call, with an error
	// that wraps media.ErrUnsupportedOption.
	Strict bool
}

// Encode builds an ID3v2.4 tag from the metadata, or returns nil when the
// metadata has nothing the tag can hold. With Options.Strict set, metadata
// the tag cannot store fails the call. TBPM holds an integer (ID3v2.4
// section 4.2.3): a fractional BPM is rounded, or fails in strict mode.
func Encode(ctx context.Context, m tag.Metadata, o Options) ([]byte, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	b, err := tagdata.EncodeID3(ctx, m, o.Strict)
	if errors.Is(err, tagdata.ErrUnsupportedID3) {
		return nil, fmt.Errorf("id3: %w: %w", media.ErrUnsupportedOption, err)
	}
	return b, err
}
