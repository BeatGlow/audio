// Package aac registers AAC in ADTS and MP4 with audio.
package aac

import (
	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/alac/mp4"
	"github.com/BeatGlow/audio/internal/audiocodec"
)

func init() {
	audio.RegisterFormatProbe("AAC", 12, func(prefix []byte) bool {
		return len(prefix) >= 7 && (string(prefix[:3]) == "ID3" ||
			prefix[0] == 0xff && prefix[1]&0xf6 == 0xf0 || mp4.Sniff(prefix))
	}, audiocodec.OpenBackend)
	audiocodec.RegisterSourceProbe()
}
