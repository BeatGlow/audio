package vorbis

import "github.com/BeatGlow/audio"

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "vorbis",
			OpenEncoder: (Ogg{}).OpenEncoder,
			Extensions:  []string{".ogg", ".oga"},
		},
		{
			Name:        "matroska-vorbis",
			OpenEncoder: (Matroska{}).OpenEncoder,
			Extensions:  []string{".mka", ".mkv"},
		},
		{
			Name:        "webm-vorbis",
			OpenEncoder: (Matroska{WebM: true}).OpenEncoder,
			Extensions:  []string{".webm"},
		},
	} {
		audio.Register(reg)
	}
}
