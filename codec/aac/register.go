// Package aac registers AAC in ADTS and MP4 with audio.
package aac

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/aaclc"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	_ "github.com/BeatGlow/audio/tag/id3"
)

// CodecName identifies AAC audio.
const CodecName = aaclc.CodecName

func init() {
	audio.Register(audio.Registration{
		Name: CodecName,
		Probe: audio.PrefixProbe(12, func(prefix []byte) bool {
			return len(prefix) >= 7 && (prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0 || mp4.Sniff(prefix))
		}),
		OpenDecoder: codec.OpenBackend,
	})
}
