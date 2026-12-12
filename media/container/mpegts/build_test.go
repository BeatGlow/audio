package mpegts

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// annexA is the 32-bit CRC decoder model of ITU-T H.222.0 Annex A.1, figure
// A.1, bit by bit: 32 delay elements z(0) to z(31), all set to 1 before the
// data, and adders after z(i) for i = 0, 1, 3, 4, 6, 7, 9, 10, 11, 15, 21, 22
// and 25 besides the one at the input. It returns the register, which is zero
// after a section whose CRC_32 is right.
func annexA(data []byte) uint32 {
	z := ^uint32(0)
	taps := [...]int{0, 1, 3, 4, 6, 7, 9, 10, 11, 15, 21, 22, 25}
	for _, b := range data {
		for bit := 7; bit >= 0; bit-- {
			feedback := uint32(b>>bit&1) ^ z>>31
			next := feedback // z(0).
			for i := 0; i < 31; i++ {
				v := z >> i & 1
				for _, t := range taps {
					if t == i {
						v ^= feedback
					}
				}
				next |= v << (i + 1)
			}
			z = next
		}
	}
	return z
}

// longSection builds a long-form section, Table 2-30 and Table 2-33, with its
// CRC_32 field set so that the Annex A model ends at zero.
func longSection(tableID uint8, idExt uint16, version uint8, body []byte) []byte {
	length := 5 + len(body) + 4
	s := []byte{tableID, 0xB0 | byte(length>>8), byte(length), byte(idExt >> 8), byte(idExt), 0xC1 | version<<1, 0, 0}
	s = append(s, body...)
	return binary.BigEndian.AppendUint32(s, annexA(s))
}

func patSection(programs ...program) []byte {
	var body []byte
	for _, p := range programs {
		body = append(body, byte(p.number>>8), byte(p.number), 0xE0|byte(p.pid>>8), byte(p.pid))
	}
	return longSection(tablePAT, 1, 0, body)
}

type streamSpec struct {
	typ  uint8
	pid  uint16
	desc []byte
}

func pmtSection(program, pcr uint16, streams ...streamSpec) []byte {
	body := []byte{0xE0 | byte(pcr>>8), byte(pcr), 0xF0, 0} // program_info_length 0.
	for _, s := range streams {
		body = append(body, s.typ, 0xE0|byte(s.pid>>8), byte(s.pid), 0xF0|byte(len(s.desc)>>8), byte(len(s.desc)))
		body = append(body, s.desc...)
	}
	return longSection(tablePMT, program, 0, body)
}

// tsPacket builds one 188-byte transport packet, Table 2-2. af is the content
// of the adaptation field after its length byte, or nil for none. A short
// payload is padded with 0xFF, which only suits section data.
func tsPacket(pid uint16, start bool, cc uint8, af, payload []byte) []byte {
	p := make([]byte, 0, packetSize)
	b1 := byte(pid >> 8)
	if start {
		b1 |= 0x40
	}
	control := byte(0)
	if af != nil {
		control |= 2
	}
	if payload != nil {
		control |= 1
	}
	p = append(p, syncByte, b1, byte(pid), control<<4|cc&15)
	if af != nil {
		p = append(p, byte(len(af)))
		p = append(p, af...)
	}
	p = append(p, payload...)
	for len(p) < packetSize {
		p = append(p, 0xFF)
	}
	if len(p) != packetSize {
		panic("transport packet overflow")
	}
	return p
}

// psiPackets carries sections in packets, the first section starting with a
// pointer_field of zero (clause 2.4.4.1).
func psiPackets(pid uint16, cc *uint8, sections ...[]byte) [][]byte {
	var data []byte
	for _, s := range sections {
		data = append(data, s...)
	}
	var out [][]byte
	for first := true; len(data) > 0; first = false {
		payload := data[:min(len(data), 183+btoi(!first))]
		data = data[len(payload):]
		if first {
			payload = append([]byte{0}, payload...)
		}
		out = append(out, tsPacket(pid, first, *cc, nil, payload))
		*cc++
	}
	return out
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// pesPacket builds a PES packet, Table 2-21, with the PTS in the 5 bytes of
// clause 2.4.3.7 when pts >= 0.
func pesPacket(streamID byte, pts int64, payload []byte) []byte {
	header := []byte{0x80, 0, 0}
	if pts >= 0 {
		header[1], header[2] = 0x80, 5
		header = append(header, byte(0x21|pts>>30&7<<1), byte(pts>>22), byte(pts>>14&0xFE|1), byte(pts>>7), byte(pts<<1&0xFE|1))
	}
	length := len(header) + len(payload)
	p := []byte{0, 0, 1, streamID, byte(length >> 8), byte(length)}
	p = append(p, header...)
	return append(p, payload...)
}

// packetize splits a PES packet over transport packets. The last one is
// filled out with stuffing bytes in its adaptation field, clause 2.4.3.5.
func packetize(pid uint16, cc *uint8, pes []byte) [][]byte {
	return packetizeAF(pid, cc, pes, nil)
}

// packetizeAF is packetize with an adaptation field on the first packet.
func packetizeAF(pid uint16, cc *uint8, pes, firstAF []byte) [][]byte {
	var out [][]byte
	for first := true; len(pes) > 0; first = false {
		var af []byte
		room := 184
		if first && firstAF != nil {
			af, room = firstAF, 184-1-len(firstAF)
		}
		n := min(len(pes), room)
		if stuff := room - n; stuff > 0 {
			switch {
			case af != nil:
				af = append(bytes.Clone(af), bytes.Repeat([]byte{0xFF}, stuff)...)
			case stuff == 1: // An adaptation_field_length of 0 is one stuffing byte.
				af = []byte{}
			default: // Flags, then stuffing.
				af = append([]byte{0}, bytes.Repeat([]byte{0xFF}, stuff-2)...)
			}
		}
		out = append(out, tsPacket(pid, first, *cc, af, pes[:n]))
		pes = pes[n:]
		*cc++
	}
	return out
}

// adtsFrame builds an ADTS frame of AAC-LC at 48 kHz, mono, with a payload that
// tells frames apart. The demuxer does not look at the payload.
func adtsFrame(i int) []byte {
	payload := bytes.Repeat([]byte{byte(i)}, 20+i%7)
	h, err := mpeg4audio.BuildADTS(mpeg4audio.ADTSHeader{
		Profile: 1, SamplingFrequencyIndex: 3, ChannelConfiguration: 1,
		FrameLength:    mpeg4audio.ADTSHeaderSize + len(payload),
		BufferFullness: mpeg4audio.ADTSVariableBitRateBufferFullness,
	})
	if err != nil {
		panic(err)
	}
	return append(h, payload...)
}

// aacTS builds a transport stream of ADTS frames, perUnit frames to a PES
// packet. ptsAt gives the PTS of PES packet k. It returns the transport
// packets by PES, so a test can drop or change some, and the payloads.
func aacTS(frames, perUnit int, ptsAt func(k int) int64) (pat, pmt [][]byte, pes [][][]byte, units [][]byte) {
	var ccPAT, ccPMT, cc uint8
	pat = psiPackets(pidPAT, &ccPAT, patSection(program{1, 0x1000}))
	pmt = psiPackets(0x1000, &ccPMT, pmtSection(1, 0x100, streamSpec{typ: 0x0F, pid: 0x100}))
	for k := 0; k*perUnit < frames; k++ {
		var es []byte
		for i := k * perUnit; i < min(frames, (k+1)*perUnit); i++ {
			f := adtsFrame(i)
			es = append(es, f...)
			units = append(units, f[mpeg4audio.ADTSHeaderSize:])
		}
		pes = append(pes, packetize(0x100, &cc, pesPacket(0xC0, ptsAt(k), es)))
	}
	return
}

func join(parts ...[][]byte) []byte {
	var out []byte
	for _, part := range parts {
		for _, p := range part {
			out = append(out, p...)
		}
	}
	return out
}

func flatten(pes [][][]byte) [][]byte {
	var out [][]byte
	for _, p := range pes {
		out = append(out, p...)
	}
	return out
}

func openBytes(t testing.TB, data []byte) (*demuxer, error) {
	t.Helper()
	d, err := Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{})
	if err != nil {
		return nil, err
	}
	return d.(*demuxer), nil
}

func readAll(t testing.TB, d media.Demuxer) []media.Packet {
	t.Helper()
	var out []media.Packet
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("packet %d: %v", len(out), err)
		}
		p.Data = bytes.Clone(p.Data)
		out = append(out, p)
	}
}

// slicesClone copies the outer slice, so that a test can replace a PES packet
// without changing the original.
func slicesClone[T any](s []T) []T { return append([]T(nil), s...) }

func slicesConcat(parts ...[][]byte) [][]byte {
	var out [][]byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}
