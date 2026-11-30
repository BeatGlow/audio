//go:build (!amd64 && !arm64) || purego

package crc

func update16Block(seed uint16, p []byte) uint16 { return update16Go(seed, p) }

func checksumOgg(p []byte) uint32 { return checksumOggGo(p) }
