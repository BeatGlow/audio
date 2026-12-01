package opus

import "github.com/BeatGlow/audio"

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "opus",
			OpenEncoder: (Ogg{}).OpenEncoder,
			Extensions:  []string{".ogg", ".oga", ".opus"},
		},
		{
			Name:        "matroska-opus",
			OpenEncoder: (Matroska{}).OpenEncoder,
			Extensions:  []string{".mka", ".mkv"},
		},
		{
			Name:        "webm-opus",
			OpenEncoder: (Matroska{WebM: true}).OpenEncoder,
			Extensions:  []string{".webm"},
		},
	} {
		audio.Register(reg)
	}
}
