package codec_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio/tag"
)

func TestOpenResamplingKeepsNativeDecoderAtMatchingRate(t *testing.T) {
	data, _ := metadataWave(8192)
	open := func(options ...audio.DecodeOption) audio.Decoder[int32] {
		t.Helper()
		d, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(data), nil, options...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		return d
	}
	native := open()
	match := open(audio.WithSampleRate(48000), audio.WithResampling())
	a, err := native.NextBlock()
	if err != nil {
		t.Fatal(err)
	}
	b, err := match.NextBlock()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a[0], b[0]) {
		t.Fatal("matching-rate open changed the native PCM block")
	}
	_, err = audio.NewDecoderContext[int32](t.Context(), bytes.NewReader(data), nil, audio.WithSampleRate(44100))
	if !errors.Is(err, audio.ErrUnsupportedSampleRate) {
		t.Fatalf("strict mismatched rate returned %v", err)
	}
}

func TestResampledSeekMatchesContinuousDecodeWithBoundedInput(t *testing.T) {
	const frames = 60_001
	mono, _ := metadataWave(frames)
	stereo := make([]byte, 44, 44+8*frames)
	copy(stereo, mono[:44])
	binary.LittleEndian.PutUint32(stereo[4:], uint32(cap(stereo)-8))
	binary.LittleEndian.PutUint16(stereo[20:], 3) // IEEE float.
	binary.LittleEndian.PutUint16(stereo[22:], 2)
	binary.LittleEndian.PutUint32(stereo[28:], 48000*8)
	binary.LittleEndian.PutUint16(stereo[32:], 8)
	binary.LittleEndian.PutUint16(stereo[34:], 32)
	binary.LittleEndian.PutUint32(stereo[40:], 8*frames)
	for i := range frames {
		stereo = binary.LittleEndian.AppendUint32(stereo, math.Float32bits(float32(i%257)/128-1))
		stereo = binary.LittleEndian.AppendUint32(stereo, math.Float32bits(float32(i%79)/16-2))
	}

	checkResampledSeek[int32](t, "signed PCM upsampling", mono, 88200, frames)
	checkResampledSeek[int32](t, "signed PCM downsampling", mono, 44100, frames)
	checkResampledSeek[float32](t, "float32 downsampling", stereo, 44100, frames)
}

func checkResampledSeek[T int32 | float32](t *testing.T, name string, data []byte, rate, frames int) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		open := func(r io.Reader) audio.Decoder[T] {
			t.Helper()
			d, err := audio.NewDecoderContext[T](t.Context(), r, nil, audio.WithSampleRate(rate), audio.WithResampling())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = d.Close() })
			return d
		}
		linear := open(bytes.NewReader(data))
		if got := linear.PCMFormat().RateHz; got != rate {
			t.Fatalf("sample rate = %d, want %d", got, rate)
		}
		var want []T
		for {
			block, err := linear.NextBlock()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			want = append(want, block[0]...)
		}
		count := (frames*rate + 47999) / 48000
		if reported, known := linear.(audio.FrameCounter).FrameCount(); !known || reported != int64(count) || len(want) != count {
			t.Fatalf(
				"frame count reported %d (known %t), decoded %d, want %d",
				reported,
				known,
				len(want),
				count,
			)
		}

		source := &countedWaveReader{Reader: bytes.NewReader(data)}
		cursor := open(source)
		seek, ok := cursor.(audio.FrameSeeker)
		if !ok {
			t.Fatal("resampling lost exact frame seeking")
		}
		for _, frame := range []int{count - 6, count / 2, 27, count / 2, 0, count} {
			source.read = 0
			if err := seek.SeekFrame(int64(frame)); err != nil {
				t.Fatalf("seek to %d: %v", frame, err)
			}
			updates := cursor.TakeMetadataUpdates()
			if len(updates) != 1 || updates[0].Frame != int64(frame) || !updates[0].Exact {
				t.Fatalf("seek to %d returned updates %+v", frame, updates)
			}
			block, err := cursor.NextBlock()
			if frame == count {
				if err != io.EOF {
					t.Fatalf("seek to the final frame followed by %v, want EOF", err)
				}
				continue
			}
			if err != nil || block.Frames() == 0 {
				t.Fatalf("read at %d returned %d frames, %v", frame, block.Frames(), err)
			}
			if got := block[0]; !slices.Equal(got, want[frame:frame+len(got)]) {
				t.Fatalf("PCM at %d differs from uninterrupted decoding", frame)
			}
			if source.read >= len(data)/3 {
				t.Fatalf("seek to %d read %d of %d input bytes", frame, source.read, len(data))
			}
		}
	})
}

type countedWaveReader struct {
	*bytes.Reader
	read int
}

func (r *countedWaveReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.read += n
	return n, err
}

func TestResamplingScalesForwardOnlyICYPositions(t *testing.T) {
	const interval = 16 << 10
	input, _ := metadataWave(30003)
	stream := interleaveICY(input, interval, map[int]string{
		0: "StreamTitle='First';",
		2: "StreamTitle='Second';",
	})
	type update struct {
		frame int64
		title string
	}
	read := func(options ...audio.DecodeOption) []update {
		t.Helper()
		options = append(options, audio.WithICY(interval, "Station"))
		d, err := audio.NewDecoderContext[int32](t.Context(), bytes.NewBuffer(stream), nil, options...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = d.Close() }()
		if _, ok := d.(audio.FrameSeeker); ok {
			t.Fatal("forward-only stream advertised seeking")
		}
		var updates []update
		var frames int64
		for {
			block, err := d.NextBlock()
			frames += int64(block.Frames())
			for _, u := range d.TakeMetadataUpdates() {
				if u.Exact || u.Frame > frames {
					t.Fatalf("invalid ICY position %d after %d frames, exact %t", u.Frame, frames, u.Exact)
				}
				updates = append(updates, update{
					u.Frame,
					u.Metadata.First(tag.NowPlaying),
				})
			}
			if err == io.EOF {
				return updates
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	want := read()
	if len(want) != 2 {
		t.Fatalf("native ICY updates = %v", want)
	}
	for i := range want {
		want[i].frame = (want[i].frame*44100 + 47999) / 48000
	}
	if got := read(audio.WithSampleRate(44100), audio.WithResampling()); !slices.Equal(got, want) {
		t.Fatalf("resampled ICY updates = %v, want %v", got, want)
	}
}
