package alac

import "github.com/BeatGlow/audio"

func init() {
	audio.Register(audio.Registration{
		Name:        "alac",
		OpenEncoder: (MP4{}).OpenEncoder,
		Extensions:  []string{".m4a", ".mp4"},
	})
}
