package mp3

import "github.com/BeatGlow/audio"

func init() {
	audio.Register(audio.Registration{
		Name:        "mp3",
		OpenEncoder: (CBR{}).OpenEncoder,
		Extensions:  []string{".mp3"},
	})
}
