package heaac

import "github.com/BeatGlow/audio/internal/bits"

type bitReader = bits.Reader

func newBitReader(data []byte) bitReader { return bits.New(data) }
