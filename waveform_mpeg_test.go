package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arabian9ts/aac-go/adts"
	waxaudio "github.com/colespringer/waxflow/audio"
	"github.com/colespringer/waxflow/codec"
	"github.com/colespringer/waxflow/codec/mp3"
	"github.com/colespringer/waxflow/container"
	"github.com/colespringer/waxflow/container/mpa"

	"github.com/BeatGlow/audio"
	nativecodec "github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/internal/m4a"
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
		{"stereo MP3", audio.CodecMP3, 44_100, waveformMP3(t, 2, 12*1152, false)},
		{"fragmented M4A", audio.CodecAAC, 48_000, m4a},
		{"progressive M4A", audio.CodecAAC, 48_000, progressive},
		{"raw ADTS AAC", audio.CodecAAC, 48_000, rawADTS},
		{"single ADTS frame", audio.CodecAAC, 48_000, rawADTS[:first.FrameLength]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(tc.data)
			format := audio.ReadSourceFormat(reader)
			if format.Codec != tc.codec || format.SampleRateHz != tc.rate {
				t.Fatalf("format = %+v, want %s at %d Hz", format, tc.codec, tc.rate)
			}
			peaks, err := audio.WaveForm(t.Context(), reader, reader.Size())
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != audio.WaveformPoints {
				t.Fatalf("got %d stereo points, want %d", len(peaks), audio.WaveformPoints)
			}

			var maxLeft, maxRight float32
			for _, peak := range peaks {
				maxLeft = max(maxLeft, peak[0])
				maxRight = max(maxRight, peak[1])
			}
			if tc.codec == audio.CodecMP3 {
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
		data := waveformMP3(t, 1, frames, true)
		source := struct{ io.Reader }{bytes.NewReader(data)}
		decoder, err := nativecodec.Open(t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		if channels, depth := decoder.Format(); channels != 1 || depth != 32 {
			t.Fatalf("MP3 PCM format = %d channels at %d bits, want mono at 32 bits", channels, depth)
		}
		var decoded int
		err = decoder.Decode(func(block [][]int32) {
			decoded += len(block[0])
		})
		if err != nil || decoded != frames {
			t.Fatalf("gapless decode produced %d frames with error %v, want %d frames", decoded, err, frames)
		}
		reader := bytes.NewReader(data)
		peaks, err := audio.WaveForm(t.Context(), reader, reader.Size())
		if err != nil || len(peaks) != audio.WaveformPoints {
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
		if decoder, err := nativecodec.Open(t.Context(), bytes.NewReader(data)); decoder != nil || !errors.Is(err, nativecodec.ErrUnsupportedFormat) {
			t.Fatalf("codec.Open returned %v and %v for tagged AAC", decoder, err)
		}
		if got := audio.ReadSourceFormat(bytes.NewReader(data)); got.Codec != audio.CodecAAC || got.SampleRateHz != 48_000 {
			t.Fatalf("tagged AAC source format = %+v", got)
		}
	})
}

func TestCodecOpenSkipsLargeMP3ArtworkInSeekableSources(t *testing.T) {
	const tagSize = 128 << 10
	raw := waveformMP3(t, 2, 12*1152, false)
	tag := make([]byte, 10+tagSize)
	copy(tag, "ID3\x04\x00\x00\x00\x08\x00\x00") // 128 KiB synchsafe size.
	data := append(tag, raw...)
	decode := func(t *testing.T, source io.Reader) {
		t.Helper()
		decoder, err := nativecodec.Open(t.Context(), source)
		if err != nil {
			t.Fatal(err)
		}
		var decoded int
		if err := decoder.Decode(func(block [][]int32) { decoded += len(block[0]) }); err != nil || decoded == 0 {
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
		decode(t, io.NewSectionReader(unreadableMP3Artwork{bytes.NewReader(data), int64(len(tag))}, 0, int64(len(data))))
	})
	t.Run("sequential source keeps its lookahead limit", func(t *testing.T) {
		sequential := struct{ io.Reader }{bytes.NewReader(data)}
		if _, err := nativecodec.Open(t.Context(), sequential); !errors.Is(err, nativecodec.ErrUnsupportedFormat) {
			t.Fatalf("sequential MP3 probe returned %v after exceeding its lookahead limit", err)
		}
	})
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

func TestCodecOpenRequiresAnALACTrackInMP4(t *testing.T) {
	data, err := os.ReadFile("testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	if decoder, err := nativecodec.Open(t.Context(), bytes.NewReader(data)); decoder != nil || !errors.Is(err, nativecodec.ErrUnsupportedFormat) {
		t.Fatalf("codec.Open returned %v and %v for AAC in MP4", decoder, err)
	}
}

func TestWaveFormRejectsOversizedProgressiveAACSampleTable(t *testing.T) {
	data, err := os.ReadFile("testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	// A constant-sized table can claim a huge number of samples in one small box.
	table := bytes.Index(data, []byte("stsz"))
	if table < 0 || len(data)-table < 16 {
		t.Fatal("MP4 fixture is missing its sample size table")
	}
	binary.BigEndian.PutUint32(data[table+8:], 1)
	binary.BigEndian.PutUint32(data[table+12:], 1<<31)
	reader := bytes.NewReader(data)
	if peaks, err := audio.WaveForm(t.Context(), reader, reader.Size()); !errors.Is(err, m4a.ErrSampleLimit) || peaks != nil {
		t.Fatalf("WaveForm returned %d peaks and error %v for an oversized AAC sample table", len(peaks), err)
	}
}

func TestWaveFormBudgetsOnlyTheSelectedAACFragmentTrack(t *testing.T) {
	data, err := os.ReadFile("testdata/aac-48000-fragmented.m4a")
	if err != nil {
		t.Fatal(err)
	}
	original := bytes.NewReader(data)
	want, err := audio.WaveForm(t.Context(), original, original.Size())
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
		{name: "fragment for another track", trackID: 2},
		{name: "fragment for the selected AAC track", trackID: 1, wantLimit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := bytes.NewReader(addFragment(tc.trackID))
			peaks, err := audio.WaveForm(t.Context(), reader, reader.Size())
			if tc.wantLimit {
				if !errors.Is(err, m4a.ErrSampleLimit) || peaks != nil {
					t.Fatalf("WaveForm returned %d peaks and error %v after exceeding the AAC track budget", len(peaks), err)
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

func waveformMP3(t *testing.T, channels, frames int, gapless bool) []byte {
	t.Helper()
	format := waxaudio.Format{Rate: 44_100, Channels: channels, Type: waxaudio.Float, BitDepth: 32}
	encoder, err := mp3.NewEncoder(format, nil)
	if err != nil {
		t.Fatal(err)
	}
	pcm := waxaudio.Get(encoder.InputFormat(), frames)
	defer waxaudio.Put(pcm)
	pcm.N = frames
	left := pcm.ChanF(0)
	if channels == 2 {
		clear(pcm.ChanF(1))
	}
	for i := range left {
		left[i] = 0.5 * float32(math.Sin(2*math.Pi*440*float64(i)/44_100))
	}
	var encoded bytes.Buffer
	emit := func(packet codec.Packet) error {
		_, err := encoded.Write(packet.Data)
		return err
	}
	var muxer *mpa.Muxer
	if gapless {
		muxer = mpa.NewMuxer(&encoded, &mpa.MuxerOptions{
			Delay: encoder.Delay(),
			Tags:  []container.Tag{{Key: "TITLE", Value: "Waveform test"}},
		})
		if err := muxer.Begin([]container.Track{{Codec: codec.MP3, Fmt: format, Samples: int64(frames)}}); err != nil {
			t.Fatal(err)
		}
		emit = func(packet codec.Packet) error {
			return muxer.WritePacket(container.Packet{Data: packet.Data})
		}
	}
	if err := encoder.Encode(pcm, emit); err != nil {
		t.Fatal(err)
	}
	trailer, err := encoder.Finish(emit)
	if err != nil {
		t.Fatal(err)
	}
	if muxer != nil {
		if err := muxer.End(trailer); err != nil {
			t.Fatal(err)
		}
	}
	return encoded.Bytes()
}

func waveformADTS(t *testing.T, dataM4A []byte) []byte {
	t.Helper()
	media, err := m4a.NewReader(bytes.NewReader(dataM4A))
	if err != nil {
		t.Fatal(err)
	}
	channels := uint8(media.Info().Channels)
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
			Profile: 1, SamplingFrequencyIndex: 3, ChannelConfiguration: channels,
			FrameLength: n + adts.HeaderSize, BufferFullness: 0x7ff,
		})
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, header...)
		data = append(data, packet[:n]...)
	}
}
