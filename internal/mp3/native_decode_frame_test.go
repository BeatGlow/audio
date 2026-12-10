package mp3_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio/internal/mp3"
)

func TestMPEG1FrameParserKeepsGranulesAndAudioBitsAligned(t *testing.T) {
	// Synthetic side information for padded MPEG-1 Layer III joint stereo
	// at 44.1 kHz and 128 kb/s. An independently calculated CRC covers the
	// header and side information. The main-data bytes test slicing.
	const header = "fffa927055fb"
	const side = "00600005066158221a5a01204d58d2994c80100182200004d803006fc0100006"
	input := make([]byte, 418)
	copy(input, nativeFrameBytes(t, header+side+"123456789a"))
	var parser mp3.LayerIIIFrameParser
	frame, err := parser.ParseSized(append(input, 0xff, 0xfb), 0)
	if err != nil {
		t.Fatal(err)
	}
	if frame.Bytes != 418 || frame.SampleRate != 44_100 || frame.Bitrate != 128_000 ||
		frame.Channels != 2 || frame.ChannelMode != 1 || frame.ModeExtension != 3 {
		t.Fatalf("unexpected header: %+v", frame)
	}
	if frame.MainDataBits != 24 ||
		!bytes.Equal(frame.MainData, []byte{0x12, 0x34, 0x56}) {
		t.Fatalf("unexpected main data: %+v", frame)
	}
	normal := mp3.LayerIIIGranule{
		Part23Length:     5,
		BigValues:        12,
		GlobalGain:       194,
		ScalefacCompress: 11,
		TableSelect:      [3]uint8{1, 2, 3},
		Region0Count:     4,
		Region1Count:     5,
		Preflag:          true,
		Count1Table:      1,
	}
	mixed := mp3.LayerIIIGranule{
		Part23Length:     9,
		BigValues:        4,
		GlobalGain:       213,
		ScalefacCompress: 8,
		BlockType:        2,
		MixedBlock:       true,
		TableSelect:      [3]uint8{5, 6},
		SubblockGain:     [3]uint8{2, 4, 6},
		ScalefacScale:    true,
	}
	if frame.Granules[0] != [2]mp3.LayerIIIGranule{normal, mixed} ||
		frame.Granules[1][0].Part23Length != 4 || frame.Granules[1][1].Part23Length != 6 {
		t.Fatalf("misaligned granules: %+v", frame.Granules)
	}

	badCRC := bytes.Clone(input)
	badCRC[5] ^= 1
	for _, tc := range []struct {
		name string
		data []byte
		err  error
	}{
		{name: "short padded frame", data: input[:417], err: io.ErrUnexpectedEOF},
		{name: "mismatched CRC", data: badCRC, err: mp3.ErrCorruptStream},
		{name: "free format", data: nativeFrameBytes(t, "fffb00c0"), err: mp3.ErrLayerIIIFrameProfile},
		{name: "reserved sample rate", data: nativeFrameBytes(t, "fffb9cc0"), err: mp3.ErrCorruptStream},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parser.ParseSized(tc.data, 0); !errors.Is(err, tc.err) {
				t.Fatalf("ParseSized() error = %v, want %v", err, tc.err)
			}
		})
	}
}

func TestMPEG1FrameParserReadsReservoirAcrossFrameBoundaries(t *testing.T) {
	// At 48 kHz and 128 kb/s each unpadded mono frame contains 363
	// main-data slots. A 511-byte back-pointer must span two earlier frames.
	const sideEmpty = "0000000000000000000000000000000000"
	const sideBack511 = "ff803ffc00000000000000000000000000"
	const sideBack1 = "0080002000000000000000000000000000"
	const sideOverflow = "01003ffc00000000000000000000000000"
	makeFrame := func(side string, value byte) []byte {
		data := nativeFrameBytes(t, "fffb94c0"+side)
		return append(data, bytes.Repeat([]byte{value}, 363)...)
	}

	var parser mp3.LayerIIIFrameParser
	for _, value := range []byte{0x11, 0x22} {
		if _, err := parser.ParseSized(makeFrame(sideEmpty, value), 0); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := parser.ParseSized(makeFrame(sideOverflow, 0xff), 0); !errors.Is(err, mp3.ErrCorruptStream) {
		t.Fatalf("overlong main data error = %v, want corrupt stream", err)
	}
	frame, err := parser.ParseSized(makeFrame(sideBack511, 0x33), 0)
	if err != nil {
		t.Fatal(err)
	}
	want := append(bytes.Repeat([]byte{0x11}, 148), bytes.Repeat([]byte{0x22}, 363)...)
	want = append(want, 0x33)
	if frame.MainDataBits != 4095 || !bytes.Equal(frame.MainData, want) {
		t.Fatalf("main data has %d bits in %d bytes, want 4095 bits from all three frames",
			frame.MainDataBits, len(frame.MainData))
	}

	parser = mp3.LayerIIIFrameParser{}
	frame, err = parser.ParseSized(makeFrame(sideBack511, 0x44), 0)
	if !errors.Is(err, mp3.ErrLayerIIIReservoir) || frame.Bytes != 384 {
		t.Fatalf("reset frame = %+v, error = %v, want missing history and frame length", frame, err)
	}
	frame, err = parser.ParseSized(makeFrame(sideBack1, 0x55), 0)
	if err != nil || frame.MainDataBits != 8 || !bytes.Equal(frame.MainData, []byte{0x44}) {
		t.Fatalf("frame after unavailable reservoir = %+v, error = %v", frame, err)
	}
}

func nativeFrameBytes(t *testing.T, s string) []byte {
	t.Helper()
	data, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
