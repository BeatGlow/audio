package matroska

import (
	"context"
	"encoding/binary"
	"io"
	"slices"

	"github.com/BeatGlow/audio/media"
)

// Names of the registered containers.
const (
	Name     = "matroska"
	WebMName = "webm"
)

// Container reads Matroska and WebM and writes Matroska.
type Container struct{}

// WebM writes WebM, which holds Opus and Vorbis.
type WebM struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.MuxContainer   = Container{}
	_ media.MuxContainer   = WebM{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterContainer(WebM{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".mka", ".mkv"} }

// Name implements media.Container.
func (WebM) Name() string { return WebMName }

// Extensions implements media.Container.
func (WebM) Extensions() []string { return []string{".webm"} }

// Accepts implements media.MuxContainer for every codec with a mapping.
func (Container) Accepts(id media.CodecID) bool {
	return slices.ContainsFunc(media.Mappings(Name), func(m media.Mapping) bool { return m.Codec() == id })
}

// Accepts implements media.MuxContainer.
func (WebM) Accepts(id media.CodecID) bool {
	return (id == "opus" || id == "vorbis") && Container{}.Accepts(id)
}

// probeSize bounds the bytes Probe reads: the EBML header and the segment ID.
const probeSize = 1024

// Probe implements media.DemuxContainer. It accepts an EBML header whose
// DocType is matroska or webm, followed by a segment.
func (Container) Probe(_ context.Context, r io.ReaderAt, size int64) (bool, error) {
	if media.CutShort(r, size, "\x1a\x45\xdf\xa3") && size < 4 {
		return false, io.ErrUnexpectedEOF
	}
	buf := make([]byte, min(size, probeSize))
	n, err := r.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return false, err
	}
	buf = buf[:n]
	id, hsize, unknown, hn, err := elementHeader(buf)
	if err != nil || id != idEBML || unknown || hsize > int64(len(buf)-hn) {
		return false, nil
	}
	docType, err := parseEBMLHeader(buf[hn : hn+int(hsize)])
	if err != nil || !supportedDocType(docType) {
		return false, nil
	}
	rest := buf[hn+int(hsize):]
	if len(rest) >= 4 {
		return binary.BigEndian.Uint32(rest) == idSegment, nil
	}
	return true, nil
}
