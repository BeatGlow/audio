package flac

import "github.com/BeatGlow/audio"

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "flac",
			OpenEncoder: (Native{}).OpenEncoder,
			Extensions:  []string{".flac"},
		},
		{
			Name:        "ogg-flac",
			OpenEncoder: (Ogg{}).OpenEncoder,
			Extensions:  []string{".ogg", ".oga"},
		},
		{
			Name:        "matroska-flac",
			OpenEncoder: (Matroska{}).OpenEncoder,
			Extensions:  []string{".mka", ".mkv"},
		},
	} {
		audio.Register(reg)
	}
}
