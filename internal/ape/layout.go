package ape

import (
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/iff"
)

// PlaybackLayout returns the channel layout the file's stored WAVE or AIFF
// header gives. file is the whole APE file.
func PlaybackLayout(h Header, file io.ReaderAt) audio.Layout {
	end := h.AudioStart
	if h.Version < DescriptorVersion {
		end = h.SeekTable
	}
	if size := end - h.WaveHeader; size >= 12 {
		stored := io.NewSectionReader(file, h.WaveHeader, size)
		if h.StoredAIFF() {
			var chunk [aiff.MaxChannelChunkSize]byte
			n := iff.ReadChunk(stored, stored.Size(), aiff.ChannelChunk, binary.BigEndian, chunk[:])
			if layout := aiff.DecodeLayout(chunk[:n], h.Channels); layout != nil {
				return layout
			}
			return aiff.DefaultLayout(h.Channels)
		}
		// The embedded WAVE header ends where its PCM chunk starts, so only
		// the fmt chunk is read for the channel count and speaker mask.
		var fmtChunk [40]byte
		if n := iff.ReadChunk(stored, stored.Size(), "fmt ", binary.LittleEndian, fmtChunk[:]); n >= 16 {
			channels := int(binary.LittleEndian.Uint16(fmtChunk[2:]))
			var mask uint32
			if binary.LittleEndian.Uint16(fmtChunk[0:]) == 0xfffe && n >= 24 {
				mask = binary.LittleEndian.Uint32(fmtChunk[20:])
			}
			if channels == h.Channels {
				return audio.LayoutFromMask(channels, mask)
			}
		}
	}
	return audio.LayoutFromMask(h.Channels, 0)
}
