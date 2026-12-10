package flac

import (
	"context"
	"errors"
	"io"

	core "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/id3" // Leading ID3 tags.
)

// Name is the container name. NativeID is the stream's native codec name.
const (
	Name     = "flac"
	NativeID = "flac"
)

// Sizes and types of metadata blocks, from RFC 9639 section 8.
const (
	metadataHeaderSize = 4
	maxBlocks          = 4096
	streamInfoMetadata = 0
	vorbisMetadata     = 4
	streamInfoOffset   = 8 // Signature and STREAMINFO block header.
	streamInfoSize     = core.StreamInfoSize
)

// CodecFLAC is the ID of the codec the container holds.
const CodecFLAC media.CodecID = "flac"

// Container reads and writes native FLAC.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".flac"} }

// RewritesConfig implements media.ConfigRewriter: on a seekable destination
// the muxer writes the final STREAMINFO back at Finish.
func (Container) RewritesConfig() bool { return true }

// Accepts implements media.MuxContainer.
func (Container) Accepts(id media.CodecID) bool { return id == CodecFLAC }

// Probe implements media.DemuxContainer. It accepts the signature, and the
// STREAMINFO header when the input holds it.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	var head [headSize]byte
	n, err := r.ReadAt(head[:min(size, int64(headSize))], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if n < len(core.Signature) || string(head[:len(core.Signature)]) != core.Signature {
		return false, nil
	}
	if n < headSize {
		// A truncated header is still FLAC. Opening reports the truncation.
		return true, nil
	}
	info, err := core.ParseStreamHeader(head[:])
	return err == nil && info.SampleRate != 0 && info.BitDepth >= 4, nil
}

// headSize is the signature and the STREAMINFO block.
const headSize = len(core.Signature) + 4 + core.StreamInfoSize
