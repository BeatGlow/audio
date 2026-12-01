package aiff

import "github.com/BeatGlow/audio"

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "aiff",
			OpenEncoder: (PCM{}).OpenEncoder,
			Extensions:  []string{".aif", ".aiff"},
		},
		{
			Name:        "aifc",
			OpenEncoder: (AIFC{}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-twos",
			OpenEncoder: (AIFC{Compression: Twos}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-sowt",
			OpenEncoder: (AIFC{Compression: Sowt}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-float32",
			OpenEncoder: (AIFC{Compression: Float32}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-float64",
			OpenEncoder: (AIFC{Compression: Float64}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-alaw",
			OpenEncoder: (AIFC{Compression: ALaw}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-mulaw",
			OpenEncoder: (AIFC{Compression: MuLaw}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
		{
			Name:        "aifc-ima4",
			OpenEncoder: (AIFC{Compression: IMA4}).OpenEncoder,
			Extensions:  []string{".aifc"},
		},
	} {
		audio.Register(reg)
	}
}
