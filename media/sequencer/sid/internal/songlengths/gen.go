//go:build ignore

// Gen writes songlengths_table.go from Songlengths.md5. To upgrade HVSC,
// replace Songlengths.md5 and run go generate.
package main

import (
	"bytes"
	"log"
	"os"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/songlengths"
)

func main() {
	raw, err := os.ReadFile("Songlengths.md5")
	if err != nil {
		log.Fatal(err)
	}
	src, err := songlengths.Generate(bytes.NewReader(raw))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("songlengths_table.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
}
