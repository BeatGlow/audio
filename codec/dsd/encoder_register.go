package dsd

import "github.com/BeatGlow/audio"

func init() {
	for _, reg := range []audio.Registration{
		{
			Name:        "dsd64",
			OpenEncoder: (DSD64{}).OpenEncoder,
			Extensions:  []string{".dsf"},
		},
		{
			Name:        "dsd128",
			OpenEncoder: (DSD128{}).OpenEncoder,
			Extensions:  []string{".dsf"},
		},
		{
			Name:        "dsd256",
			OpenEncoder: (DSD256{}).OpenEncoder,
			Extensions:  []string{".dsf"},
		},
		{
			Name:        "dsd512",
			OpenEncoder: (DSD512{}).OpenEncoder,
			Extensions:  []string{".dsf"},
		},
		{
			Name:        "dsd1024",
			OpenEncoder: (DSD1024{}).OpenEncoder,
			Extensions:  []string{".dsf"},
		},
	} {
		audio.Register(reg)
	}
}
