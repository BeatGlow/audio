package dts_test

import (
	"errors"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/dts"
)

func TestDTSFrameKeepsLosslessChannelLayoutAndDependency(t *testing.T) {
	fiveOne := audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
		audio.FrontCenter,
		audio.Subwoofer,
		audio.SideLeft,
		audio.SideRight,
	}
	sevenOne := audio.Layout{
		audio.FrontLeft,
		audio.FrontRight,
		audio.FrontCenter,
		audio.Subwoofer,
		audio.BackLeft,
		audio.BackRight,
		audio.SideLeft,
		audio.SideRight,
	}
	for _, tc := range []struct {
		fixture       string
		layout        audio.Layout
		coreBytes     int
		xllBytes      []int
		frameBytes    []int
		samples       int
		coreDependent []int
	}{
		{
			"core-51.dts",
			fiveOne,
			1024,
			[]int{0, 0, 0, 0, 0, 0},
			[]int{1024, 1024, 1024, 1024, 1024, 1024},
			512,
			nil,
		},
		{
			"xll-51.dts",
			fiveOne,
			0,
			[]int{40, 17012, 17028},
			[]int{68, 17040, 17056},
			1024,
			nil,
		},
		{
			"xll-71-residual.dts",
			sevenOne,
			1024,
			[]int{84, 84, 6748, 6712, 5744, 5780},
			[]int{1140, 1140, 7804, 7768, 6800, 6836},
			512,
			[]int{0, 2, 3, 4, 5},
		},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			data := readFixture(t, tc.fixture)
			want := audio.Format{
				RateHz: 48000,
				Layout: tc.layout,
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 24,
				},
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
					t.Fatalf(
						"frame %d: %d Core bytes, %d XLL bytes, Core-dependent = %v",
						i,
						len(frame.Core),
						len(frame.XLL),
						frame.CoreDependent,
					)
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
		{
			"exss checksum",
			"xll-71-residual.dts",
			1140,
			1055,
			dts.ErrInvalid,
		},
		{
			"xll common checksum",
			"xll-51.dts",
			68,
			35,
			dts.ErrInvalid,
		},
		{
			"xll channel-set checksum",
			"xll-51.dts",
			68,
			49,
			dts.ErrInvalid,
		},
		{
			"xll navigation checksum",
			"xll-51.dts",
			68,
			57,
			dts.ErrInvalid,
		},
		{
			"truncated lossless frame",
			"xll-71-residual.dts",
			1139,
			-1,
			io.ErrUnexpectedEOF,
		},
		{
			"extra bytes after packet",
			"xll-51.dts",
			69,
			-1,
			dts.ErrInvalid,
		},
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

func TestDTSPacketAcceptsLowerPrecisionInOneLosslessChannelSet(t *testing.T) {
	packet := readFixture(t, "xll-71-residual.dts")[:1140]
	// In the 2-channel set, lower nBitResolution to 16 while keeping
	// 24-bit sample storage and the 6-channel set's 24-bit resolution.
	xllTestSetBits(packet, 8752, 5, 16-1)
	xllTestWriteCRC(packet[1092:1126])
	frame, err := dts.ParsePacket(packet)
	if err != nil {
		t.Fatalf("parse mixed-precision 7.1 packet: %v", err)
	}
	if frame.Fmt.Encoding.Bits != 24 || len(frame.Fmt.Layout) != 8 || !frame.CoreDependent {
		t.Fatalf(
			"mixed-precision source has format %+v, Core-dependent = %t",
			frame.Fmt,
			frame.CoreDependent,
		)
	}
	want := []dts.XLLChannelSetPrecision{
		{
			Channels:    6,
			PCMBits:     24,
			StorageBits: 24,
		},
		{
			Channels:    2,
			PCMBits:     16,
			StorageBits: 24,
		},
	}
	checkPrecision := func(got dts.XLLPrecision) {
		t.Helper()
		if got.AssetBits != 24 || got.ChannelSetCount != 2 || !slices.Equal(got.Sets, want) {
			t.Fatalf("precision = %+v, want 24-bit asset with channel sets %+v", got, want)
		}
	}
	checkPrecision(frame.XLLPrecision())
	_, err = dts.NewDecoder(packet)
	var diagnostic *dts.XLLPrecisionError
	if !errors.Is(err, dts.ErrUnsupported) || !errors.As(err, &diagnostic) {
		t.Fatalf("open mixed-precision source: got %v, want unsupported", err)
	}
	checkPrecision(diagnostic.Precision)
}

func TestDTSPacketRejectsInconsistentLosslessPrecisionWithNumericDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		assetBits, pcmBits, storageBits int
	}{
		{
			"precision exceeds storage width",
			24,
			24,
			20,
		},
		{
			"precision exceeds asset maximum",
			20,
			24,
			24,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			packet := readFixture(t, "xll-51.dts")[:68]
			// Patch nuBitResolution in ExSS and nBitResolution/nBitWidth
			// in its only channel set. Keep both header checksums valid.
			xllTestSetBits(packet, 121, 5, tc.assetBits-1)
			xllTestWriteCRC(packet[5:28])
			xllTestSetBits(packet, 340, 5, tc.pcmBits-1)
			xllTestSetBits(packet, 345, 5, tc.storageBits-1)
			xllTestWriteCRC(packet[40:56])
			_, err := dts.ParsePacket(packet)
			var diagnostic *dts.XLLPrecisionError
			if !errors.Is(err, dts.ErrInvalid) || !errors.As(err, &diagnostic) {
				t.Fatalf("got %v, want an invalid packet with precision diagnostics", err)
			}
			got := diagnostic.Precision
			want := []dts.XLLChannelSetPrecision{{
				Channels:    6,
				PCMBits:     tc.pcmBits,
				StorageBits: tc.storageBits,
			}}
			if got.AssetBits != tc.assetBits || got.ChannelSetCount != 1 || !slices.Equal(got.Sets, want) {
				t.Fatalf("precision = %+v, want %d-bit asset with channel set %+v", got, tc.assetBits, want)
			}
		})
	}
}

func TestDTSPacketKeepsAssetPrecisionWhenBothSetsHaveFewerBits(t *testing.T) {
	packet := readFixture(t, "xll-71-residual.dts")[1140:2280]
	// Match the 24-bit asset, 18-bit sets, and 24-bit storage of the
	// inspected 7.1 carriers while preserving this packet's silent payload.
	xllTestSetBits(packet, 8572, 5, 18-1)
	xllTestWriteCRC(packet[1069:1092])
	xllTestSetBits(packet, 8752, 5, 18-1)
	xllTestWriteCRC(packet[1092:1126])
	frame, err := dts.ParsePacket(packet)
	if err != nil {
		t.Fatalf("inspect lower-precision channel sets: %v", err)
	}
	got := frame.XLLPrecision()
	want := []dts.XLLChannelSetPrecision{{
		Channels:    6,
		PCMBits:     18,
		StorageBits: 24,
	}, {
		Channels:    2,
		PCMBits:     18,
		StorageBits: 24,
	}}
	if frame.Fmt.Encoding.Bits != 24 || len(frame.Fmt.Layout) != 8 || got.AssetBits != 24 || !slices.Equal(got.Sets, want) {
		t.Fatalf("format = %+v, precision = %+v; want 7.1 24-bit asset carrying %+v", frame.Fmt, got, want)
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
