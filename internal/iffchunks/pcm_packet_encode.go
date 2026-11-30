package iffchunks

import (
	"io"

	"github.com/BeatGlow/audio"
)

// OpenPCMPacketEncoder packs signed PCM in fixed-size packets. The last
// packet is filled with zero PCM when the input ends between packet boundaries.
func OpenPCMPacketEncoder(
	w io.Writer, config audio.EncodeConfig, header PCMHeader,
	packetBytes, packetFrames int, encode func([]byte, audio.Buffer[int32]),
) (audio.EncodeBackend, error) {
	enc, err := openPCMContainer(w, config, header, packetBytes, packetFrames)
	if err != nil {
		return nil, err
	}
	if err := writePCMBytes(w, enc.header.Bytes); err != nil {
		return nil, err
	}
	channels := len(config.PCMFormat().Layout)
	planes := make(audio.Buffer[int32], channels)
	audio.BufferPlanes(planes, make([]int32, packetFrames*channels), packetFrames, packetFrames)
	stream := &pcmPacketStream{
		pcmStream: pcmStream[int32]{encoder: enc},
		packet:    make([]byte, packetBytes),
		input:     planes,
		encode:    encode,
	}
	stream.write = stream.writePacketFrames
	return stream, nil
}

type pcmPacketStream struct {
	pcmStream[int32]

	packet  []byte
	input   audio.Buffer[int32]
	encode  func([]byte, audio.Buffer[int32])
	pending int
}

func (s *pcmPacketStream) writePacketFrames(src audio.Buffer[int32]) (int, error) {
	accepted := 0
	packetFrames := s.input.Frames()
	for accepted < src.Frames() {
		count := min(packetFrames-s.pending, src.Frames()-accepted)
		for ch, plane := range src {
			copy(s.input[ch][s.pending:], plane[accepted:accepted+count])
		}
		s.pending += count
		if s.pending == packetFrames {
			if err := s.flush(); err != nil {
				return accepted, err
			}
		}
		accepted += count
	}
	return accepted, nil
}

func (s *pcmPacketStream) Finish() error {
	if s.pending != 0 {
		for _, plane := range s.input {
			clear(plane[s.pending:])
		}
		if err := s.flush(); err != nil {
			return err
		}
	}
	return s.pcmStream.Finish()
}

func (s *pcmPacketStream) flush() error {
	s.encode(s.packet, s.input)
	s.pending = 0
	return writePCMBytes(s.encoder.writer, s.packet)
}
