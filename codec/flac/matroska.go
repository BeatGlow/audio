package flac

import (
	"bytes"
	"context"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
)

// Matroska encodes a single FLAC audio track in Matroska. It accepts signed
// PCM from 8 to 32 bits and the same channel layouts as Native.
type Matroska struct{}

var _ audio.EncoderSpec = Matroska{}

// OpenEncoder implements audio.EncoderSpec.
func (Matroska) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	return openEncoder(ctx, w, config, containerMatroska)
}

type matroskaOutput struct {
	writer *codec.MatroskaWriter
	packet bytes.Buffer
	rate   int
}

func (m *matroskaOutput) writeHeaders(w io.Writer, config audio.EncodeConfig, channels, bits int) error {
	var err error
	m.writer, err = codec.NewMatroskaWriter(w, codec.MatroskaTrack{
		CodecID:      "A_FLAC",
		CodecPrivate: m.packet.Bytes(),
		SampleRate:   m.rate,
		Channels:     channels,
		BitDepth:     bits,
	}, codec.MatroskaWriteOptions{
		Metadata:       config.Metadata(),
		StrictMetadata: config.StrictMetadata(),
	})
	m.packet.Reset()
	return err
}

func (m *matroskaOutput) writeFrame(startFrame, endFrame uint64) error {
	start, _ := audio.TimeAtFrame(int64(startFrame), m.rate)
	end, ok := audio.TimeAtFrame(int64(endFrame), m.rate)
	if !ok {
		return audio.ErrEncodeFrameCount
	}
	err := m.writer.WritePacket(codec.MatroskaAudioPacket{
		Data: m.packet.Bytes(), Timestamp: start, Duration: end - start,
	})
	m.packet.Reset()
	return err
}
