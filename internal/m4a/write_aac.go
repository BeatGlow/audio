package m4a

import (
	"encoding/binary"
	"math"
)

// AACDescription describes encoded access units and their original PCM window.
// Priming and PresentationFrames count PCM frames at Rate.
type AACDescription struct {
	Rate               uint32
	Channels           uint16
	Config             []byte // Raw AudioSpecificConfig, without descriptor headers.
	FramesPerPacket    uint32
	Priming            uint32
	PresentationFrames uint64
}

// FinishAAC appends the MPEG-4 AAC sample description and timing tables.
func (w *Writer) FinishAAC(desc AACDescription, userData []byte) error {
	if desc.Rate == 0 || desc.Channels == 0 || desc.FramesPerPacket == 0 ||
		len(desc.Config) < 2 || len(desc.Config) > maxAudioConfig {
		return errLayout
	}
	encoded := uint64(w.packets) * uint64(desc.FramesPerPacket)
	if uint64(desc.Priming) > encoded || desc.PresentationFrames > encoded-uint64(desc.Priming) {
		return errLayout
	}
	var average, peak uint32
	if encoded != 0 {
		payload := w.mdatSize - uint64(len(mediaDataHeader))
		average = aacBitrate(payload, encoded, desc.Rate)
		peak = aacBitrate(uint64(w.maxPacket), uint64(desc.FramesPerPacket), desc.Rate)
	}
	return w.finish(trackDescription{
		AudioDescription: AudioDescription{
			Rate: desc.Rate, Channels: desc.Channels, Depth: 16,
			FramesPerPacket: desc.FramesPerPacket,
		},
		esds:    aacESDescriptor(desc.Config, w.maxPacket, peak, average),
		priming: desc.Priming, presentation: desc.PresentationFrames,
	}, userData)
}

func aacBitrate(bytes, frames uint64, rate uint32) uint32 {
	bitrate := float64(bytes) * 8 * float64(rate) / float64(frames)
	return uint32(min(bitrate, math.MaxUint32))
}

func aacESDescriptor(asc []byte, buffer, peak, average uint32) []byte {
	config := []byte{mpeg4AudioObjectType, audioStreamType<<2 | 1,
		byte(buffer >> 16), byte(buffer >> 8), byte(buffer)}
	config = binary.BigEndian.AppendUint32(config, peak)
	config = binary.BigEndian.AppendUint32(config, average)
	config = appendDescriptor(config, decoderSpecificInfoTag, asc)

	es := appendDescriptor([]byte{0, 1, 0}, decoderConfigTag, config) // ES_ID 1, no optional fields.
	es = appendDescriptor(es, slConfigTag, []byte{2})                 // MP4 predefined SL settings.
	return appendDescriptor(nil, esDescriptorTag, es)
}

func appendDescriptor(dst []byte, tag byte, body []byte) []byte {
	var length [4]byte
	i, size := len(length)-1, len(body)
	length[i] = byte(size & 0x7f)
	for size >>= 7; size != 0; size >>= 7 {
		i--
		length[i] = byte(size&0x7f) | 0x80
	}
	dst = append(dst, tag)
	dst = append(dst, length[i:]...)
	return append(dst, body...)
}

func (m *movieBuilder) editList(start uint32, frames uint64) {
	edts := m.start(boxEdit)
	elst := m.start(boxEditList)
	if frames > math.MaxUint32 || start > math.MaxInt32 {
		m.words(1<<24, 1, uint32(frames>>32), uint32(frames), 0, start)
	} else {
		m.words(0, 1, uint32(frames), start)
	}
	m.words(1 << 16) // 1.0 media rate.
	m.end(elst)
	m.end(edts)
}

// Apple QuickTime File Format, "Using track structures to represent encoder
// delay explicitly": each AAC access unit depends on one previous unit.
func (m *movieBuilder) rollGroup(packets uint32) {
	sgpd := m.start(boxSampleGroupDesc)
	m.words(1 << 24) // Version 1, no flags.
	*m = append(*m, rollGroupType...)
	m.words(2, 1)               // Description length and entry count.
	*m = append(*m, 0xff, 0xff) // Roll distance -1.
	m.end(sgpd)

	sbgp := m.start(boxSampleGroup)
	m.words(0)
	*m = append(*m, rollGroupType...)
	m.words(1, packets, 1) // One run assigning all packets to the first group.
	m.end(sbgp)
}
