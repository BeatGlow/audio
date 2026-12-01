package aac

import "github.com/BeatGlow/audio"

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "aac-adts",
			OpenEncoder: (ADTS{}).OpenEncoder,
			Extensions:  []string{".aac", ".adts"},
		},
		{
			Name:        "aac-mp4",
			OpenEncoder: (MP4{}).OpenEncoder,
			Extensions:  []string{".m4a", ".mp4"},
		},
		{
			Name:        "matroska-aac",
			OpenEncoder: (Matroska{}).OpenEncoder,
			Extensions:  []string{".mka", ".mkv"},
		},
	} {
		audio.Register(reg)
	}
}
