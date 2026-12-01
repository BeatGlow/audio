package bitstream

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio/codec/aac/adts"
	flacHeader "github.com/BeatGlow/audio/codec/flac/header"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
	waveHeader "github.com/BeatGlow/audio/codec/wave/header"
)

func TestInspectMatroskaAndWebM(t *testing.T) {
	pcm, err := os.ReadFile("../../../testdata/matroska-pcm-back-right.mka")
	if err != nil {
		t.Fatal(err)
	}
	baseRate := matroskaProbeSampleRate(24000)
	outputRate := matroskaPacketTestElement(ebml.IDOutputSamplingFrequency, binary.BigEndian.AppendUint64(nil, math.Float64bits(48000)))
	webmTracks := matroskaPacketTestElement(ebml.IDTracks, matroskaProbeTrack(1, ebml.CodecOpus, true, matroskaProbeSampleRate(48000)))
	media := matroskaPacketTestElement(ebml.IDCluster, make([]byte, 80<<10))
	manyTracks := matroskaPacketTestElement(ebml.IDTracks, bytes.Join([][]byte{
		matroskaProbeTrack(1, ebml.CodecPCMLittle, false),
		matroskaProbeTrack(2, ebml.CodecAC3, true),
		matroskaProbeTrack(3, ebml.CodecAAC+"/MPEG4/LC", true, baseRate, outputRate),
		matroskaProbeTrack(4, ebml.CodecFLAC, true, outputRate),
	}, nil))
	for _, tc := range []struct {
		name       string
		data       []byte
		mediaBytes int
		want       inspectedFormat
	}{
		{
			name: "Matroska PCM fixture",
			data: pcm,
			want: inspectedFormat{Codec: waveHeader.Identifier, SampleRateHz: 48000},
		},
		{
			name:       "WebM Opus before large media payload",
			data:       matroskaProbeTestFile("webm", webmTracks, media),
			mediaBytes: len(media),
			want:       inspectedFormat{Codec: "Opus", SampleRateHz: 48000},
		},
		{
			name: "preferred default AAC uses the encoded rate and table order",
			data: matroskaProbeTestFile("matroska", manyTracks),
			want: inspectedFormat{Codec: adts.Identifier, SampleRateHz: 24000},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inspectSeekable(tc.data); got != tc.want {
				t.Errorf("seekable inspection = %+v, want %+v", got, tc.want)
			}
			got, inspected := inspectPrefix(tc.data)
			if got != tc.want {
				t.Errorf("prefix inspection = %+v, want %+v", got, tc.want)
			}
			maxInspected := min(64<<10, len(tc.data)-tc.mediaBytes)
			if inspected > int64(maxInspected) {
				t.Errorf("prefix inspection reached byte %d, want at most %d", inspected, maxInspected)
			}
		})
	}
}

func TestInspectRejectsUnusableMatroskaHeaders(t *testing.T) {
	rate := matroskaProbeSampleRate(44100)
	good := matroskaPacketTestElement(ebml.IDTracks, matroskaProbeTrack(1, ebml.CodecFLAC, true, rate))
	complete := matroskaProbeTestFile("matroska", good)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{
			name: "foreign EBML document",
			data: matroskaProbeTestFile("unknown", good),
		},
		{
			name: "truncated tracks",
			data: complete[:len(complete)-1],
		},
		{
			name: "unknown codec",
			data: matroskaProbeTestFile("matroska", matroskaPacketTestElement(ebml.IDTracks, matroskaProbeTrack(1, "A_UNKNOWN", true, rate))),
		},
		{
			name: "invalid rate",
			data: matroskaProbeTestFile("matroska", matroskaPacketTestElement(ebml.IDTracks, matroskaProbeTrack(
				1, ebml.CodecFLAC, true, matroskaPacketTestElement(ebml.IDSamplingFrequency, []byte{1, 2}),
			))),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inspectSeekable(tc.data); got != (inspectedFormat{}) {
				t.Errorf("probe = %+v, want an empty format", got)
			}
			if got, _ := inspectPrefix(tc.data); got != (inspectedFormat{}) {
				t.Errorf("nonseekable probe = %+v, want an empty format", got)
			}
		})
	}

	t.Run("tracks beyond the nonseekable prefix", func(t *testing.T) {
		data := matroskaProbeTestFile("matroska", matroskaPacketTestElement(0xec, make([]byte, 64<<10)), good)
		if got, want := inspectSeekable(data), (inspectedFormat{Codec: flacHeader.Identifier, SampleRateHz: 44100}); got != want {
			t.Errorf("seekable probe = %+v, want %+v", got, want)
		}
		got, inspected := inspectPrefix(data)
		if got != (inspectedFormat{}) {
			t.Errorf("nonseekable probe = %+v, want an empty format", got)
		}
		if inspected > 64<<10 {
			t.Errorf("prefix inspection reached byte %d, want at most 64 KiB", inspected)
		}
	})
}

func matroskaProbeSampleRate(rate float32) []byte {
	return matroskaPacketTestElement(ebml.IDSamplingFrequency, binary.BigEndian.AppendUint32(nil, math.Float32bits(rate)))
}

func matroskaProbeTrack(id byte, codecID string, defaultTrack bool, rates ...[]byte) []byte {
	flags := matroskaPacketTestElement(ebml.IDFlagDefault, []byte{0})
	if defaultTrack {
		flags[len(flags)-1] = 1
	}
	audio := matroskaPacketTestElement(ebml.IDAudio, bytes.Join(rates, nil))
	return matroskaPacketTestTrack(id, 2, codecID, append(flags, audio...))
}

func matroskaProbeTestFile(docType string, children ...[]byte) []byte {
	header := matroskaPacketTestElement(ebml.IDEBML, matroskaPacketTestElement(ebml.IDDocType, []byte(docType)))
	return append(header, matroskaPacketTestElement(ebml.IDSegment, bytes.Join(children, nil))...)
}

type inspectedFormat struct {
	Codec        string
	SampleRateHz int
}

func inspectSeekable(data []byte) inspectedFormat {
	r := bytes.NewReader(data)
	codec, rate := ebml.Inspect(r, r.Size(), 0)
	return inspectedFormat{codec, rate}
}

type inspectedPrefix struct {
	io.ReaderAt
	end int64
}

func (r *inspectedPrefix) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	r.end = max(r.end, off+int64(n))
	return n, err
}

func inspectPrefix(data []byte) (inspectedFormat, int64) {
	const limit = 64 << 10
	prefix := data[:min(len(data), limit)]
	r := &inspectedPrefix{ReaderAt: bytes.NewReader(prefix)}
	codec, rate := ebml.Inspect(r, int64(len(prefix)), limit)
	return inspectedFormat{codec, rate}, r.end
}
