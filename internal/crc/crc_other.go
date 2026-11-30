//go:build (!amd64 && !arm64) || purego

package crc

func checksum16(p []byte) uint16 { return checksum16Go(p) }

func checksumOgg(p []byte) uint32 { return checksumOggGo(p) }
