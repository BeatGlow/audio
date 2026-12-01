package aac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
)

// Matroska writes AAC-LC as a single Matroska audio track. It accepts mono or
// stereo Float32 PCM and records the encoder delay and final padding.
type Matroska struct {
	// BitrateKbps limits the raw AAC bitrate before transport headers. Zero
	// uses up to 96 kb/s per channel, subject to the AAC-LC buffer limit.
	BitrateKbps int
}

var _ audio.EncoderSpec = Matroska{}

// OpenEncoder implements audio.EncoderSpec.
func (m Matroska) OpenEncoder(ctx context.Context, w io.Writer, cfg audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, err := newEncoder(cfg, m.BitrateKbps)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	delay, _ := audio.TimeAtFrame(packetFrames, e.rate)
	e.matroska, err = matroskastream.NewWriter(w, matroskastream.Track{
		CodecID:      "A_AAC",
		CodecPrivate: e.packet.Config(),
		SampleRate:   e.rate,
		Channels:     len(e.order),
		CodecDelay:   delay,
	}, matroskastream.WriteOptions{
		Metadata:       cfg.Metadata(),
		StrictMetadata: cfg.StrictMetadata(),
	})
	if err != nil {
		return nil, err
	}
	return e, nil
}

func (e *encoder) writeMatroskaPacket(packet []byte, discardFrames int) error {
	start, _ := audio.TimeAtFrame(e.matroskaFrame, e.rate)
	endFrame := e.matroskaFrame + packetFrames
	end, _ := audio.TimeAtFrame(endFrame, e.rate)
	playEnd, _ := audio.TimeAtFrame(endFrame-int64(discardFrames), e.rate)
	if err := e.matroska.WritePacket(matroskastream.AudioPacket{
		Data: packet, Timestamp: start, Duration: end - start, DiscardPadding: end - playEnd,
	}); err != nil {
		return err
	}
	e.matroskaFrame = endFrame
	return nil
}
