package dts_test

import (
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio/internal/dts"
	"github.com/BeatGlow/audio/internal/pcmformat"
)

func TestDTSFrameKeepsLosslessChannelLayoutAndDependency(t *testing.T) {
	fiveOne := pcmformat.ChannelLayout{
		pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter, pcmformat.LFE,
		pcmformat.SideLeft, pcmformat.SideRight,
	}
	sevenOne := pcmformat.ChannelLayout{
		pcmformat.FrontLeft, pcmformat.FrontRight, pcmformat.FrontCenter, pcmformat.LFE,
		pcmformat.BackLeft, pcmformat.BackRight, pcmformat.SideLeft, pcmformat.SideRight,
	}
	for _, tc := range []struct {
		fixture       string
		layout        pcmformat.ChannelLayout
		coreBytes     int
		xllBytes      []int
		frameBytes    []int
		samples       int
		coreDependent []int
	}{
		{"core-51.dts", fiveOne, 1024, []int{0, 0, 0, 0, 0, 0}, []int{1024, 1024, 1024, 1024, 1024, 1024}, 512, nil},
		{"xll-51.dts", fiveOne, 0, []int{40, 17012, 17028}, []int{68, 17040, 17056}, 1024, nil},
		{"xll-71-residual.dts", sevenOne, 1024, []int{84, 84, 6748, 6712, 5744, 5780}, []int{1140, 1140, 7804, 7768, 6800, 6836}, 512, []int{0, 2, 3, 4, 5}},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			data := readFixture(t, tc.fixture)
			want := pcmformat.Format{
				RateHz: 48000, Layout: tc.layout,
				Encoding: pcmformat.Encoding{Kind: pcmformat.SignedPCM, Bits: 24},
			}
			for i, size := range tc.frameBytes {
				frame, n, err := dts.ParseFrame(data)
				if err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				if n != size || frame.Samples != tc.samples || !frame.Fmt.Equal(want) {
					t.Fatalf("frame %d: %d bytes, %d samples, format %+v", i, n, frame.Samples, frame.Fmt)
				}
				if len(frame.Core) != tc.coreBytes || len(frame.XLL) != tc.xllBytes[i] || frame.CoreDependent != slices.Contains(tc.coreDependent, i) {
					t.Fatalf("frame %d: %d Core bytes, %d XLL bytes, Core-dependent = %v", i, len(frame.Core), len(frame.XLL), frame.CoreDependent)
				}
				if _, err := dts.ParsePacket(data[:n]); err != nil {
					t.Fatalf("packet %d: %v", i, err)
				}
				data = data[n:]
			}
			if len(data) != 0 {
				t.Fatalf("left %d bytes unparsed", len(data))
			}
		})
	}
}

func TestDTSPacketRejectsDamageWithoutFallingBackToCore(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture string
		size    int
		flip    int
		want    error
	}{
		{"exss checksum", "xll-71-residual.dts", 1140, 1055, dts.ErrInvalid},
		{"xll common checksum", "xll-51.dts", 68, 35, dts.ErrInvalid},
		{"xll channel-set checksum", "xll-51.dts", 68, 49, dts.ErrInvalid},
		{"xll navigation checksum", "xll-51.dts", 68, 57, dts.ErrInvalid},
		{"truncated lossless frame", "xll-71-residual.dts", 1139, -1, io.ErrUnexpectedEOF},
		{"extra bytes after packet", "xll-51.dts", 69, -1, dts.ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := readFixture(t, tc.fixture)[:tc.size]
			if tc.flip >= 0 {
				packet[tc.flip] ^= 1
			}
			if _, err := dts.ParsePacket(packet); !errors.Is(err, tc.want) {
				t.Fatalf("ParsePacket error = %v, want %v", err, tc.want)
			}
		})
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
