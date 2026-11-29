package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Eyevinn/mp4ff/aac"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/internal/heaac/adts"
	"github.com/BeatGlow/audio/internal/m4a"
	"github.com/BeatGlow/audio/waveform"
)

func TestWaveFormDecodesCompressedLibraryTracks(t *testing.T) {
	m4a, err := os.ReadFile("testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	progressive, err := os.ReadFile("testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	rawADTS := waveformADTS(t, m4a)
	first, err := adts.Parse(rawADTS)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		codec string
		rate  int
		data  []byte
	}{
		{
			"stereo MP3",
			codec.CodecMP3,
			44_100,
			waveformMP3Fixture(t, "mp3-left-44100.mp3"),
		},
		{
			"fragmented M4A",
			codec.CodecAAC,
			48_000,
			m4a,
		},
		{
			"progressive M4A",
			codec.CodecAAC,
			48_000,
			progressive,
		},
		{
			"raw ADTS AAC",
			codec.CodecAAC,
			48_000,
			rawADTS,
		},
		{
			"single ADTS frame",
			codec.CodecAAC,
			48_000,
			rawADTS[:first.FrameLength],
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(tc.data)
			format := codec.ReadSourceFormat(reader)
			if format.Codec != tc.codec || format.SampleRateHz != tc.rate {
				t.Fatalf("format = %+v, want %s at %d Hz", format, tc.codec, tc.rate)
			}
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != waveform.DefaultPoints {
				t.Fatalf("got %d stereo points, want %d", len(peaks), waveform.DefaultPoints)
			}

			var maxLeft, maxRight float32
			for _, peak := range peaks {
				maxLeft = max(maxLeft, peak[0])
				maxRight = max(maxRight, peak[1])
			}
			if tc.codec == codec.CodecMP3 {
				if maxLeft < 0.35 || maxRight > 0.05 {
					t.Fatalf("left-only MP3 decoded to peaks %g and %g", maxLeft, maxRight)
				}
			} else if maxLeft > 0.01 || maxRight > 0.01 {
				t.Fatalf("AAC silence decoded to peaks %g and %g", maxLeft, maxRight)
			}
		})
	}
}

func TestCodecOpenKeepsTaggedMP3GaplessAndDistinguishesTaggedAAC(t *testing.T) {
	const frames = 8193
	t.Run("tagged mono MP3", func(t *testing.T) {
		data := waveformMP3Fixture(t, "mp3-gapless-mono-44100.mp3")
		source := struct{ io.Reader }{bytes.NewReader(data)}
		decoder, err := audio.NewDecoder[float32](t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		if channels, depth := len(decoder.PCMFormat().Layout), decoder.PCMFormat().Encoding.Bits; channels != 1 || depth != 32 {
			t.Fatalf("MP3 PCM format = %d channels at %d bits, want mono at 32 bits", channels, depth)
		}
		var decoded int
		decoded, err = countTestBlocks(decoder)
		if err != nil || decoded != frames {
			t.Fatalf("gapless decode produced %d frames with error %v, want %d frames", decoded, err, frames)
		}
		reader := bytes.NewReader(data)
		peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
		if err != nil || len(peaks) != waveform.DefaultPoints {
			t.Fatalf("waveform has %d points and error %v", len(peaks), err)
		}
		var peak float32
		for i, point := range peaks {
			if point[0] != point[1] {
				t.Fatalf("mono waveform differs between sides at point %d: %v", i, point)
			}
			peak = max(peak, point[0])
		}
		if peak < 0.35 {
			t.Fatalf("mono waveform peak = %g, want the recorded tone", peak)
		}
	})
	t.Run("ID3 does not identify tagged AAC as MP3", func(t *testing.T) {
		m4a, err := os.ReadFile("testdata/aac-48000-fragmented.m4a")
		if err != nil {
			t.Fatal(err)
		}
		data := append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), waveformADTS(t, m4a)...)
		decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = decoder.Close() })
		if block, err := decoder.NextBlock(); err != nil || block.Frames() == 0 {
			t.Fatalf("tagged AAC produced %d frames with %v", block.Frames(), err)
		}
		if got := codec.ReadSourceFormat(bytes.NewReader(data)); got.Codec != codec.CodecAAC || got.SampleRateHz != 48_000 {
			t.Fatalf("tagged AAC source format = %+v", got)
		}
	})
}

func TestCodecOpenSkipsLargeMP3Artwork(t *testing.T) {
	const tagSize = 128 << 10
	raw := waveformMP3Fixture(t, "mp3-left-44100.mp3")
	tag := make([]byte, 10+tagSize)
	copy(tag, "ID3\x04\x00\x00\x00\x08\x00\x00") // 128 KiB synchsafe size.
	data := append(tag, raw...)
	decode := func(t *testing.T, source io.Reader) {
		t.Helper()
		decoder, err := audio.NewDecoder[float32](t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		if decoded, err := countTestBlocks(decoder); err != nil || decoded == 0 {
			t.Fatalf("decoded %d MP3 samples after the tag with error %v", decoded, err)
		}
	}
	t.Run("file containing large artwork", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "artwork.mp3")
		const prefix = "start before MP3"
		if err := os.WriteFile(path, append([]byte(prefix), data...), 0600); err != nil {
			t.Fatal(err)
		}
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := file.Close(); err != nil {
				t.Error(err)
			}
		})
		if _, err := file.Seek(int64(len(prefix)), io.SeekStart); err != nil {
			t.Fatal(err)
		}
		decode(t, file)
	})
	t.Run("section containing unreadable artwork", func(t *testing.T) {
		decode(
			t,
			io.NewSectionReader(
				unreadableMP3Artwork{
					bytes.NewReader(data),
					int64(len(tag)),
				},
				0,
				int64(len(data)),
			),
		)
	})
	t.Run("sequential source reads the leading tag", func(t *testing.T) {
		sequential := struct{ io.Reader }{bytes.NewReader(data)}
		decode(t, sequential)
	})
}

func countTestBlocks[T audio.Sample](decoder audio.Decoder[T]) (total int, err error) {
	defer func() { err = errors.Join(err, decoder.Close()) }()
	for {
		block, err := decoder.NextBlock()
		total += block.Frames()
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}

type unreadableMP3Artwork struct {
	io.ReaderAt
	tagEnd int64
}

func (source unreadableMP3Artwork) ReadAt(p []byte, offset int64) (int, error) {
	const availableTagPrefix = 4 << 10
	if offset < source.tagEnd && offset+int64(len(p)) > availableTagPrefix {
		return 0, errors.New("artwork read")
	}
	return source.ReaderAt.ReadAt(p, offset)
}

func TestCodecOpenDecodesAACInMP4(t *testing.T) {
	data, err := os.ReadFile("testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	if block, err := decoder.NextBlock(); err != nil || block.Frames() == 0 {
		t.Fatalf("AAC in MP4 produced %d frames with %v", block.Frames(), err)
	}
}

func TestWaveFormRejectsOversizedAACSampleTable(t *testing.T) {
	for _, fixture := range []string{
		"testdata/aac-48000-progressive.m4a",
		"testdata/aac-48000-fragmented.m4a",
	} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			// A constant-size table can claim a huge sample count in a small box.
			table := bytes.Index(data, []byte("stsz"))
			if table < 0 || len(data)-table < 16 {
				t.Fatal("MP4 fixture is missing its sample size table")
			}
			binary.BigEndian.PutUint32(data[table+8:], 1)
			binary.BigEndian.PutUint32(data[table+12:], 1<<31)
			reader := bytes.NewReader(data)
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if !errors.Is(err, m4a.ErrSampleLimit) || peaks != nil {
				t.Fatalf(
					"WaveForm returned %d peaks and error %v for an oversized AAC sample table",
					len(peaks),
					err,
				)
			}
		})
	}
}

func TestWaveFormBudgetsOnlyTheSelectedAACFragmentTrack(t *testing.T) {
	data, err := os.ReadFile("testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.NewReader(data)
	want, err := waveform.WaveForm(t.Context(), original, original.Size(), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	// This additional fragment has a constant sample size and duration, so its
	// access units do not require a record per sample in the metadata.
	const packets = (1 << 20) + 1
	addFragment := func(trackID uint32) []byte {
		tfhdBody := []byte{0, 2, 0, 0x18}
		tfhdBody = binary.BigEndian.AppendUint32(tfhdBody, trackID)
		tfhdBody = binary.BigEndian.AppendUint32(tfhdBody, 1024)
		tfhdBody = binary.BigEndian.AppendUint32(tfhdBody, 1)
		tfhd := waveformMP4TestBox("tfhd", tfhdBody)
		trun := make([]byte, 12)
		trun[3] = 1 // data offset is present.
		binary.BigEndian.PutUint32(trun[4:], packets)
		mfhd := waveformMP4TestBox("mfhd", []byte{0, 0, 0, 0, 0, 0, 0, 2})
		binary.BigEndian.PutUint32(trun[8:], uint32(8+len(mfhd)+8+len(tfhd)+8+len(trun)+8))
		traf := waveformMP4TestBox("traf", tfhd, waveformMP4TestBox("trun", trun))
		moof := waveformMP4TestBox("moof", mfhd, traf)
		return bytes.Join([][]byte{data, moof, waveformMP4TestBox("mdat", make([]byte, packets))}, nil)
	}
	for _, tc := range []struct {
		name      string
		trackID   uint32
		wantLimit bool
	}{
		{
			name:    "fragment for another track",
			trackID: 2,
		},
		{
			name:      "fragment for the selected AAC track",
			trackID:   1,
			wantLimit: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(addFragment(tc.trackID))
			peaks, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
			if tc.wantLimit {
				if !errors.Is(err, m4a.ErrSampleLimit) || peaks != nil {
					t.Fatalf(
						"WaveForm returned %d peaks and error %v after exceeding the AAC track budget",
						len(peaks),
						err,
					)
				}
			} else if err != nil || !slices.Equal(peaks, want) {
				t.Fatalf("another track changed the selected AAC waveform: %v", err)
			}
		})
	}
}

func TestAACDemuxerEnforcesItsSampleBudgetDuringOpen(t *testing.T) {
	for _, fixture := range []string{
		"testdata/aac-48000-progressive.m4a",
		"testdata/aac-48000-fragmented.m4a",
	} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m4a.NewReader(bytes.NewReader(data), m4a.WithMaxSamples(1))
			if !errors.Is(err, m4a.ErrSampleLimit) {
				t.Fatalf("opening a track that exceeds the sample budget returned %v", err)
			}
		})
	}
}

func waveformMP3Fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func waveformADTS(t *testing.T, dataM4A []byte) []byte {
	t.Helper()
	media, err := m4a.NewReader(bytes.NewReader(dataM4A))
	if err != nil {
		t.Fatal(err)
	}
	channels := uint8(media.Info().Channels)
	samplingFrequencyIndex, ok := aac.ReverseFrequencies[media.Info().SampleRate]
	if !ok {
		t.Fatalf("no ADTS frequency index for %d Hz", media.Info().SampleRate)
	}
	var data []byte
	var packet [(1 << 13) - 1]byte
	for {
		n, err := media.ReadFrameInto(packet[:])
		if err == io.EOF {
			return data
		}
		if err != nil {
			t.Fatal(err)
		}
		header, err := adts.Build(adts.Header{
			Profile:                1,
			SamplingFrequencyIndex: samplingFrequencyIndex,
			ChannelConfiguration:   channels,
			FrameLength:            n + adts.HeaderSize,
			BufferFullness:         0x7ff,
		})
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, header...)
		data = append(data, packet[:n]...)
	}
}
