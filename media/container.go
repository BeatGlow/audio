package media

import (
	"context"
	"io"

	"github.com/BeatGlow/audio/tag"
)

// Container identifies a file format.
type Container interface {
	Name() string
	Extensions() []string // Including the leading dot.
}

// DemuxContainer reads a container.
type DemuxContainer interface {
	Container

	// Probe validates a header. It returns false, not an error, when the
	// input is not this format. When the signature matches but the input
	// ends inside the header, it returns false and an error that wraps
	// io.ErrUnexpectedEOF, which keeps another container from matching and
	// lets the caller report the truncation. It reads at most 64 KiB unless
	// the container documents more.
	Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error)

	NewDemuxer(ctx context.Context, in Input, o DemuxOptions) (Demuxer, error)
}

// MuxContainer writes a container.
type MuxContainer interface {
	Container

	// Accepts reports whether the container can hold the codec.
	Accepts(CodecID) bool

	NewMuxer(ctx context.Context, w io.Writer, o MuxOptions) (Muxer, error)
}

// InputContainer recognizes an input by its handle, such as a disc device or
// a .cue file. Input containers run before any Probe.
type InputContainer interface {
	DemuxContainer
	MatchInput(r io.Reader) bool
}

// DeepProber is an optional DemuxContainer capability for a container whose
// signature lies far past the start of the input, such as the master TOC of an
// SACD image at sector 510. When ProbesDeep reports true, the reader tries the
// container after the other containers and the sequencers, so that an input
// they recognize costs no read that far in.
type DeepProber interface {
	ProbesDeep() bool
}

// ForwardDescriber is implemented by a container whose demuxer needs random
// access, but whose streams can be described from the start of a forward-only
// input. Probe calls it when NewDemuxer fails with ErrSeekRequired. The
// demuxer it returns reports the streams, and its ReadPacket fails with
// ErrSeekRequired.
type ForwardDescriber interface {
	DemuxContainer
	DescribeForward(ctx context.Context, in Input, o DemuxOptions) (Demuxer, error)
}

// Demuxer yields the packets of a container.
type Demuxer interface {
	// Streams is append-only and can grow during ReadPacket, as when a
	// chained Ogg file starts a new link. Stream indexes are never reused.
	Streams() []Stream

	ReadPacket() (Packet, error) // io.EOF at the end.
	Close() error                // Leaves the input open.
}

// PacketSeeker is an optional Demuxer capability. SeekPacket positions the
// next ReadPacket at a Sync packet at or before pts and returns its PTS.
type PacketSeeker interface {
	SeekPacket(stream int, pts int64) (landed int64, err error)
}

// StreamLengther is an optional Demuxer capability for a length that takes
// work to find, in ticks.
type StreamLengther interface {
	StreamLength(stream int) (int64, bool)
}

// MetadataSource is an optional Demuxer capability for file-level tags and
// changes found while reading.
type MetadataSource interface {
	Metadata() tag.Metadata
	TakeMetadataUpdates() []tag.Update
}

// Unwrapper lets a wrapping demuxer, such as one that skips a leading tag,
// expose the demuxer it wraps, so optional capabilities stay reachable.
type Unwrapper interface {
	Unwrap() Demuxer
}

// MetadataMode selects how much metadata a demuxer reads.
type MetadataMode uint8

const (
	MetadataAll      MetadataMode = iota // Text and artwork.
	MetadataTextOnly                     // Skip artwork.
	MetadataNone                         // Skip tags.
)

// DemuxOptions configures a demuxer.
type DemuxOptions struct {
	// Track selects a program, such as a disc track, when TrackSelected is
	// set. A container without programs returns
	// ErrTrackSelectionUnsupported.
	Track         int
	TrackSelected bool

	PacketLimit int // Bound on packets read, or zero for none.
	Metadata    MetadataMode

	// NoFullScan asks the demuxer not to read the whole input to count
	// frames or build a seek index. A length then comes from the header or
	// an estimate, and a seek may land near the requested time instead of
	// on it.
	NoFullScan bool

	// Open opens a nested input, such as the audio after a leading tag. The
	// reader binds it and limits the nesting depth.
	Open func(ctx context.Context, in Input) (Demuxer, error)

	// OpenFile opens a file named by the input, such as the image of a
	// .cue file or the correction file of a hybrid WavPack file. It is nil
	// when the input has no file system. A returned reader that is also an
	// io.Closer is closed by the demuxer that asked for it. A missing file
	// returns an error that matches fs.ErrNotExist.
	OpenFile func(name string) (io.ReadSeeker, error)

	// Name is the base name of the input's file, such as "album.wv", for a
	// container that looks for sibling files with OpenFile. It is empty when
	// the input has no name.
	Name string
}

// ConfigRewriter is an optional MuxContainer capability. A container that
// returns true writes each stream's final Config, from its encoder after
// Flush, back into the file at Finish when the destination can seek.
type ConfigRewriter interface {
	RewritesConfig() bool
}

// Muxer writes packets into a container.
type Muxer interface {
	AddStream(Stream) (int, error)
	WritePacket(Packet) error // Copies the data before returning.

	// Finish receives each stream's final description, with totals from its
	// encoder, and completes the file.
	Finish(final []Stream) error

	// Abort releases the muxer without completing the file.
	Abort() error
}

// MuxOptions configures a muxer.
type MuxOptions struct {
	Frames      int64 // Exact presented length in ticks, if FramesKnown.
	FramesKnown bool
	Metadata    tag.Metadata
	Strict      bool // Fail on metadata the container cannot store.
}

// CutShort reports whether the whole input, size bytes of r, is only the
// start of a file with one of the signatures. A Probe that has too few bytes
// to decide uses it to report io.ErrUnexpectedEOF for a cut-short file
// instead of false for another format.
func CutShort(r io.ReaderAt, size int64, signatures ...string) bool {
	if size <= 0 || size > 64 {
		return false
	}
	head := make([]byte, size)
	if n, err := r.ReadAt(head, 0); n != len(head) && err != nil {
		return false
	}
	for _, signature := range signatures {
		n := min(len(head), len(signature))
		if string(head[:n]) == signature[:n] {
			return true
		}
	}
	return false
}
