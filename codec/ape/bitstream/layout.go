package bitstream

import (
	"context"
	"encoding/binary"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/ape/header"
	"github.com/BeatGlow/audio/codec/iff"
	"github.com/BeatGlow/audio/internal/aiff"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

func playbackLayout(ctx context.Context, h header.Header, file io.ReaderAt) audio.Layout {
	end := h.AudioStart
	if h.Version < header.DescriptorVersion {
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
		// The embedded WAVE header terminates at the start of its PCM
		// chunk. Open reads the layout without requiring that PCM.
		if decoder, err := iffchunks.Open(ctx, stored); err == nil {
			if channels, _ := decoder.Format(); channels == h.Channels {
				return audio.LayoutFromMask(channels, decoder.ChannelMask())
			}
		}
	}
	return audio.LayoutFromMask(h.Channels, 0)
}
