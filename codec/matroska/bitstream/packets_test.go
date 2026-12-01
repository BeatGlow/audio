package bitstream

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
)

func TestMatroskaPacketCursorSelectsAudioAndPreservesLaces(t *testing.T) {
	data := matroskaPacketTestFile(
		bytes.Join([][]byte{
			matroskaPacketTestTrack(1, 1, "A_AC3", nil),
			matroskaPacketTestTrack(2, 2, "A_AC3", []byte{0xb9, 0x81, 0}),
			matroskaPacketTestTrack(3, 2, "A_EAC3", []byte{0x88, 0x81, 0}),
			matroskaPacketTestTrack(4, 2, "A_AC3", []byte{0x56, 0xaa, 0x82, 0x03, 0xe8}),
		}, nil),
		matroskaPacketTestElement(0xa3, []byte{0x83, 0, 0, 0x80, 0xff}),
		matroskaPacketTestGroup(4, []byte{1, 2, 3, 4}, 0xfb),
		matroskaPacketTestGroup(4, []byte{5, 6, 7, 8}, 0x05),
	)
	cursor := matroskaPacketTestOpenCursor(
		t,
		t.Context(),
		io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))),
		"A_EAC3",
		"A_AC3",
	)
	if cursor.Track().CodecID != "A_AC3" || cursor.Track().CodecDelayNS != 1000 {
		t.Fatalf("selected track = %+v, want default A_AC3 with 1000 ns delay", cursor.Track())
	}
	wantPadding := []int64{-5, 0, 0, 5}
	var lastBlock int64
	for i, want := range [][]byte{{1, 2}, {3, 4}, {5, 6}, {7, 8}} {
		packet, err := cursor.NextPacket()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(packet.Data, want) || packet.DiscardPaddingNS != wantPadding[i] {
			t.Fatalf(
				"packet %d = %v, padding %d ns, want %v and %d ns",
				i,
				packet.Data,
				packet.DiscardPaddingNS,
				want,
				wantPadding[i],
			)
		}
		if sameBlock := packet.BlockOffset == lastBlock; sameBlock != (i%2 == 1) {
			t.Fatalf("packet %d shares block with the previous packet = %v", i, sameBlock)
		}
		lastBlock = packet.BlockOffset
	}
	if _, err := cursor.NextPacket(); err != io.EOF {
		t.Fatalf("end of packets = %v, want EOF", err)
	}
}

func TestMatroskaPacketCursorStopsOnInvalidInput(t *testing.T) {
	track := matroskaPacketTestTrack(1, 2, "A_AC3", nil)
	for _, test := range []struct {
		name   string
		block  []byte
		cancel bool
		cut    int
		want   error
	}{
		{
			name:  "packet over the limit",
			block: append([]byte{0x81, 0, 0, 0x80}, make([]byte, ebml.MaxPacket+1)...),
			want:  ebml.ErrReadLimit,
		},
		{
			name:  "short fixed lace",
			block: []byte{0x81, 0, 0, 0x84, 1, 0x12},
		},
		{
			name:  "file ends inside a selected frame",
			block: []byte{0x81, 0, 0, 0x80, 0x12, 0x34, 0x56},
			cut:   1,
			want:  io.ErrUnexpectedEOF,
		},
		{
			name:   "read cancelled before returning a frame",
			block:  []byte{0x81, 0, 0, 0x80, 0x12},
			cancel: true,
			want:   context.Canceled,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// A valid frame follows the invalid one. A failed read must not
			// allow the caller to resume as if the damaged frame never existed.
			blocks := [][]byte{matroskaPacketTestElement(0xa3, test.block)}
			if test.cut == 0 {
				blocks = append(blocks, matroskaPacketTestElement(0xa3, []byte{0x81, 0, 0, 0x80, 0xa5}))
			}
			data := matroskaPacketTestFile(track, blocks...)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			input := &matroskaPacketTestReader{Reader: bytes.NewReader(data[:len(data)-test.cut])}
			cursor := matroskaPacketTestOpenCursor(t, ctx, io.NewSectionReader(input, 0, int64(len(data))), "A_AC3")
			if test.cancel {
				input.cancel = cancel
			}
			for range 2 {
				packet, err := cursor.NextPacket()
				if len(packet.Data) != 0 || err == nil || errors.Is(err, io.EOF) || test.want != nil && !errors.Is(err, test.want) {
					t.Fatalf("packet = %v, error = %v, want failure matching %v", packet.Data, err, test.want)
				}
			}
		})
	}
}

func matroskaPacketTestOpenCursor(t *testing.T, ctx context.Context, stream *io.SectionReader, codecs ...string) *ebml.PacketCursor {
	t.Helper()
	input, tracks, err := ebml.OpenPacketTracks(ctx, stream, codecs...)
	if err != nil {
		t.Fatal(err)
	}
	cursor, err := ebml.NewPacketCursor(input, tracks[0])
	if err != nil {
		t.Fatal(err)
	}
	return cursor
}

type matroskaPacketTestReader struct {
	*bytes.Reader
	cancel context.CancelFunc
}

func (r *matroskaPacketTestReader) ReadAt(p []byte, off int64) (int, error) {
	if r.cancel != nil {
		r.cancel()
		return 0, io.EOF
	}
	return r.Reader.ReadAt(p, off)
}

func matroskaPacketTestTrack(id, trackType byte, codecID string, fields []byte) []byte {
	body := []byte{0xd7, 0x81, id, 0x83, 0x81, trackType}
	body = append(body, matroskaPacketTestElement(0x86, []byte(codecID))...)
	body = append(body, fields...)
	return matroskaPacketTestElement(0xae, body)
}

func matroskaPacketTestGroup(track byte, payload []byte, padding byte) []byte {
	body := matroskaPacketTestElement(0xa1, append([]byte{0x80 | track, 0, 0, 4, 1}, payload...))
	body = append(body, matroskaPacketTestElement(0x75a2, []byte{padding})...)
	return matroskaPacketTestElement(0xa0, body)
}

func matroskaPacketTestFile(tracks []byte, blocks ...[]byte) []byte {
	cluster := append([]byte{0xe7, 0x81, 0}, bytes.Join(blocks, nil)...)
	body := matroskaPacketTestElement(ebml.IDTracks, tracks)
	body = append(body, matroskaPacketTestElement(ebml.IDCluster, cluster)...)
	header := matroskaPacketTestElement(
		ebml.IDEBML,
		[]byte{0x42, 0x82, 0x88, 'm', 'a', 't', 'r', 'o', 's', 'k', 'a'},
	)
	return append(header, matroskaPacketTestElement(ebml.IDSegment, body)...)
}

func matroskaPacketTestElement(id uint32, payload []byte) []byte {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], id)
	data := append([]byte(nil), bytes.TrimLeft(buf[:], "\x00")...)
	size := uint64(len(payload))
	width := 1
	for size >= 1<<(7*width)-1 {
		width++
	}
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], 1<<(7*width)|size)
	data = append(data, length[len(length)-width:]...)
	return append(data, payload...)
}

func TestMatroskaPCMLacingPreservesEveryFrame(t *testing.T) {
	registerMatroskaForTest()
	pcm := matroskaPacketTestTrack(1, 2, ebml.CodecPCMLittle,
		matroskaPacketTestElement(ebml.IDAudio, matroskaPacketTestElement(ebml.IDBitDepth, []byte{8})))
	for _, test := range []struct {
		name   string
		flags  byte
		sizes  []byte
		frames []int
	}{
		{name: "Xiph", flags: 2, sizes: []byte{0xff, 45, 2}, frames: []int{300, 2, 5}},
		{name: "fixed", flags: 4, frames: []int{5, 5, 5}},
		{name: "EBML signed differences", flags: 6, sizes: []byte{0xff, 0xbd, 0xff}, frames: []int{127, 125, 189, 4}},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := append([]byte{0x81, 0, 0, 0x80 | test.flags, byte(len(test.frames) - 1)}, test.sizes...)
			var want []uint8
			for i, size := range test.frames {
				want = append(want, bytes.Repeat([]byte{uint8(i + 1)}, size)...)
			}
			data := matroskaPacketTestFile(pcm, matroskaPacketTestElement(ebml.IDSimpleBlock, append(body, want...)))
			decoder, err := audio.NewDecoder[uint8](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			var got []uint8
			for {
				block, err := decoder.NextBlock()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, block[0]...)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("decoded %d samples, want %d in lace order", len(got), len(want))
			}
		})
	}
}

func registerMatroskaForTest() {
	audio.Register(audio.Registration{
		Name:        ebml.Format,
		Probe:       audio.PrefixProbe(len(ebml.Signature), ebml.MatchPrefix),
		OpenDecoder: OpenDecoder,
	})
}
