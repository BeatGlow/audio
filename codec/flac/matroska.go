package flac

import (
	"context"
	"io"

	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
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
	writer *matroskastream.Writer
	rate   int
}

func (m *matroskaOutput) writeHeaders(w io.Writer, config audio.EncodeConfig, channels, bits int, private []byte) error {
	var err error
	m.writer, err = matroskastream.NewWriter(w, matroskastream.Track{
		CodecID:      "A_FLAC",
		CodecPrivate: private,
		SampleRate:   m.rate,
		Channels:     channels,
		BitDepth:     bits,
	}, matroskastream.WriteOptions{
		Metadata:       config.Metadata(),
		StrictMetadata: config.StrictMetadata(),
	})
	return err
}

func (m *matroskaOutput) writeFrame(data []byte, startFrame, endFrame uint64) error {
	start, _ := audio.TimeAtFrame(int64(startFrame), m.rate)
	end, ok := audio.TimeAtFrame(int64(endFrame), m.rate)
	if !ok {
		return audio.ErrEncodeFrameCount
	}
	return m.writer.WritePacket(matroskastream.AudioPacket{
		Data: data, Timestamp: start, Duration: end - start,
	})
}
