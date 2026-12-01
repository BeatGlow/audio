package codec

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"testing"

	"github.com/BeatGlow/audio/codec/aac/adts"

	flacstream "github.com/BeatGlow/audio/codec/flac/bitstream"
)

func TestReadSourceFormatMatroskaAndWebM(t *testing.T) {
	pcm, err := os.ReadFile("../testdata/matroska-pcm-back-right.mka")
	if err != nil {
		t.Fatal(err)
	}
	baseRate := matroskaProbeSampleRate(24000)
	outputRate := matroskaPacketTestElement(matroskaOutputSamplingFrequency, binary.BigEndian.AppendUint64(nil, math.Float64bits(48000)))
	webmTracks := matroskaPacketTestElement(matroskaTracks, matroskaProbeTrack(1, matroskaOpus, true, matroskaProbeSampleRate(48000)))
	media := matroskaPacketTestElement(matroskaCluster, make([]byte, 80<<10))
	manyTracks := matroskaPacketTestElement(matroskaTracks, bytes.Join([][]byte{
		matroskaProbeTrack(1, matroskaPCMLittle, false),
		matroskaProbeTrack(2, matroskaAC3, true),
		matroskaProbeTrack(3, matroskaAAC+"/MPEG4/LC", true, baseRate, outputRate),
		matroskaProbeTrack(4, matroskaFLAC, true, outputRate),
	}, nil))
	for _, tc := range []struct {
		name       string
		data       []byte
		mediaBytes int
		want       SourceFormat
	}{
		{
			name: "Matroska PCM fixture",
			data: pcm,
			want: SourceFormat{Codec: CodecPCM, SampleRateHz: 48000},
		},
		{
			name:       "WebM Opus before large media payload",
			data:       matroskaProbeTestFile("webm", webmTracks, media),
			mediaBytes: len(media),
			want:       SourceFormat{Codec: "Opus", SampleRateHz: 48000},
		},
		{
			name: "preferred default AAC uses the encoded rate and table order",
			data: matroskaProbeTestFile("matroska", manyTracks),
			want: SourceFormat{Codec: adts.Identifier, SampleRateHz: 24000},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := []byte("leading bytes")
			file := bytes.NewReader(append(prefix, tc.data...))
			if _, err := file.Seek(int64(len(prefix)), io.SeekStart); err != nil {
				t.Fatal(err)
			}
			// Use a bare ReadSeeker so the probe must seek while reading headers.
			if got := ReadSourceFormat(struct{ io.ReadSeeker }{file}); got != tc.want {
				t.Errorf("seekable probe = %+v, want %+v", got, tc.want)
			}
			if pos, err := file.Seek(0, io.SeekCurrent); err != nil || pos != int64(len(prefix)) {
				t.Errorf("position after probe = %d, %v; want %d", pos, err, len(prefix))
			}
			stream := bytes.NewBuffer(tc.data)
			if got := ReadSourceFormat(stream); got != tc.want {
				t.Errorf("nonseekable probe = %+v, want %+v", got, tc.want)
			}
			maxConsumed := min(64<<10, len(tc.data)-tc.mediaBytes)
			if consumed := len(tc.data) - stream.Len(); consumed > maxConsumed {
				t.Errorf("nonseekable probe consumed %d bytes, want at most %d", consumed, maxConsumed)
			}
		})
	}
}

func TestReadSourceFormatRejectsUnusableMatroskaHeaders(t *testing.T) {
	rate := matroskaProbeSampleRate(44100)
	good := matroskaPacketTestElement(matroskaTracks, matroskaProbeTrack(1, matroskaFLAC, true, rate))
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
			data: matroskaProbeTestFile("matroska", matroskaPacketTestElement(matroskaTracks, matroskaProbeTrack(1, "A_UNKNOWN", true, rate))),
		},
		{
			name: "invalid rate",
			data: matroskaProbeTestFile("matroska", matroskaPacketTestElement(matroskaTracks, matroskaProbeTrack(
				1, matroskaFLAC, true, matroskaPacketTestElement(matroskaSamplingFrequency, []byte{1, 2}),
			))),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReadSourceFormat(bytes.NewReader(tc.data)); got != (SourceFormat{}) {
				t.Errorf("probe = %+v, want an empty format", got)
			}
			if got := ReadSourceFormat(bytes.NewBuffer(tc.data)); got != (SourceFormat{}) {
				t.Errorf("nonseekable probe = %+v, want an empty format", got)
			}
		})
	}

	t.Run("tracks beyond the nonseekable prefix", func(t *testing.T) {
		data := matroskaProbeTestFile("matroska", matroskaPacketTestElement(0xec, make([]byte, 64<<10)), good)
		if got, want := ReadSourceFormat(bytes.NewReader(data)), (SourceFormat{Codec: flacstream.Identifier, SampleRateHz: 44100}); got != want {
			t.Errorf("seekable probe = %+v, want %+v", got, want)
		}
		stream := bytes.NewBuffer(data)
		if got := ReadSourceFormat(stream); got != (SourceFormat{}) {
			t.Errorf("nonseekable probe = %+v, want an empty format", got)
		}
		if consumed := len(data) - stream.Len(); consumed > 64<<10 {
			t.Errorf("nonseekable probe consumed %d bytes, want at most 64 KiB", consumed)
		}
	})
}

func matroskaProbeSampleRate(rate float32) []byte {
	return matroskaPacketTestElement(matroskaSamplingFrequency, binary.BigEndian.AppendUint32(nil, math.Float32bits(rate)))
}

func matroskaProbeTrack(id byte, codecID string, defaultTrack bool, rates ...[]byte) []byte {
	flags := matroskaPacketTestElement(matroskaFlagDefault, []byte{0})
	if defaultTrack {
		flags[len(flags)-1] = 1
	}
	audio := matroskaPacketTestElement(matroskaAudio, bytes.Join(rates, nil))
	return matroskaPacketTestTrack(id, 2, codecID, append(flags, audio...))
}

func matroskaProbeTestFile(docType string, children ...[]byte) []byte {
	header := matroskaPacketTestElement(matroskaEBML, matroskaPacketTestElement(matroskaDocType, []byte(docType)))
	return append(header, matroskaPacketTestElement(matroskaSegment, bytes.Join(children, nil))...)
}
