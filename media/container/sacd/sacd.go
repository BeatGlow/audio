package sacd

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/dsd"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
)

// Name is the registered container name.
const Name = "sacd"

// Codec IDs of the streams.
const (
	CodecDSD media.CodecID = "dsd"
	CodecDST media.CodecID = "dst"
)

// Areas selects which audio areas of a disc become streams.
type Areas uint8

const (
	// Preferred opens the stereo area when the disc has one and the
	// multichannel area otherwise. The result has one stream.
	Preferred Areas = iota
	Stereo
	Multichannel
	// Both opens every area, stereo first. A reader then reads both areas,
	// so a caller that wants one area should select it instead.
	Both
)

// Container reads SACD images. The zero value opens the preferred area.
type Container struct {
	// Areas selects the areas the demuxer opens.
	Areas Areas
}

var (
	_ media.DemuxContainer = Container{}
	_ media.InputContainer = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{CodecDSD})
	media.RegisterMapping(mapping{CodecDST})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".iso"} }

// signatureOffsets are where the master TOC signature sits at logical
// sector 510 of an image with plain, 2064-byte and 2054-byte sectors.
var signatureOffsets = [...]int64{510 * 2048, 510*2064 + 12, 510*2054 + 6}

func hasSignature(r io.ReaderAt, base, size int64) bool {
	var sig [8]byte
	for _, off := range signatureOffsets {
		if off+int64(len(sig)) > size {
			continue
		}
		if n, err := r.ReadAt(sig[:], base+off); n == len(sig) && err == nil && string(sig[:]) == "SACDMTOC" {
			return true
		}
	}
	return false
}

// Probe implements media.DemuxContainer. It reads the master TOC signature
// at sector 510, which lies beyond the usual probe window.
func (Container) Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return hasSignature(r, 0, size), nil
}

// MatchInput implements media.InputContainer. It claims a Remote handle and
// a seekable input that holds an SACD image at its current position.
func (Container) MatchInput(r io.Reader) bool {
	if remote, ok := r.(*Remote); ok {
		return remote != nil
	}
	seeker, ok := r.(io.ReadSeeker)
	if !ok {
		return false
	}
	start, err := seeker.Seek(0, io.SeekCurrent)
	if err != nil || start < 0 {
		return false
	}
	end, err := seeker.Seek(0, io.SeekEnd)
	if _, restore := seeker.Seek(start, io.SeekStart); err != nil || restore != nil || end < start {
		return false
	}
	return hasSignature(tagdata.ReaderAt(seeker), start, end-start)
}

func errorf(format string, args ...any) error {
	return fmt.Errorf("sacd: "+format, args...)
}

// mapping identifies the DSD and DST streams of a disc.
type mapping struct{ codec media.CodecID }

func (m mapping) Container() string    { return Name }
func (m mapping) Codec() media.CodecID { return m.codec }

func (m mapping) nativeID() string {
	if m.codec == CodecDST {
		return "DST"
	}
	return "DSD"
}

// Identify matches the native ID "DSD" or "DST". The format carries the
// channel layout.
func (m mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != m.nativeID() || len(n.Format.Layout) == 0 {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    m.codec,
		NativeID: n.ID,
		Format:   audio.Format{Layout: n.Format.Layout},
		TimeBase: dsd.SACDRate,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe reports that discs are read only.
func (m mapping) Describe(media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{}, nil, errorf("%w: discs are read only", media.ErrUnsupported)
}
