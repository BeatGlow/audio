//go:build amd64 && !purego

package flac

import "github.com/BeatGlow/audio/internal/cpu"

var vectorUnpack = cpu.HasSSSE3()
