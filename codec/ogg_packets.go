package codec

import (
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ogg"
)

const (
	oggSignature      = ogg.Signature // Used by the v1 adapter until its removal.
	oggMaxHeaderBytes = 8 << 20
)

func selectOggAudio(packets *ogg.Reader, enabled func(string) bool) (SourceFormat, error) {
	var selected SourceFormat
	err := packets.SelectStream(func(packet []byte) bool {
		format := inspectOggIdentification(packet)
		if format.Codec == "" || enabled != nil && !enabled(format.Codec) {
			return false
		}
		selected = format
		return true
	})
	if errors.Is(err, ogg.ErrNoMatchingStream) {
		err = audio.ErrUnsupportedFormat
	}
	return selected, err
}

func inspectOggIdentification(packet []byte) SourceFormat {
	switch {
	case len(packet) >= 19 && string(packet[:8]) == "OpusHead" && packet[8]&0xf0 == 0 && packet[9] != 0:
		return sourceFormat(CodecOpus, 48000)
	case len(packet) >= 5 && string(packet[:5]) == "\x7fFLAC":
		header, err := readOggFLACStreamInfo(packet)
		if err == nil && header.MinBlockSize >= 16 && header.MaxBlockSize >= 16 {
			return sourceFormat(CodecFLAC, header.SampleRate)
		}
		return SourceFormat{}
	default:
		return inspectVorbisIdentification(packet)
	}
}

func oggRequired(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
