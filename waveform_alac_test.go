package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"slices"
	"testing"

	"github.com/icza/bitio"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	_ "github.com/BeatGlow/audio/codec/all"
	"github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/waveform"
)

func TestALACDecoderAndWaveformPreserveTheRecordedChannels(t *testing.T) {
	for _, tc := range []struct {
		name            string
		depth, channels int
		compressed      bool
	}{
		{
			"compressed stereo 24-bit",
			24,
			2,
			true,
		},
		{
			"compressed correlated stereo 16-bit",
			16,
			2,
			true,
		},
		{
			"verbatim surround 20-bit",
			20,
			6,
			false,
		},
		{
			"verbatim stereo 32-bit",
			32,
			2,
			false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pcm := alacTestSamples(tc.channels, 4609, tc.depth)
			if tc.compressed && tc.depth == 16 {
				copy(pcm[1], pcm[0])
			}
			cookie, packets := alacTestPackets(t, pcm, tc.depth, tc.compressed)
			data := alacTestMP4(cookie, packets, true)
			decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if channels, depth := len(decoder.PCMFormat().Layout), decoder.PCMFormat().Encoding.Bits; channels != tc.channels || depth != tc.depth {
				t.Fatalf("decoded format = %d channels, %d bits", channels, depth)
			}
			first := 0
			err = decodeTestPCM(decoder, func(block [][]int32) {
				end := first + len(block[0])
				for ch := range pcm {
					if end > len(pcm[ch]) || !slices.Equal(block[ch], pcm[ch][first:end]) {
						t.Fatalf("PCM differs in channel %d at frames %d:%d", ch, first, end)
					}
				}
				first = end
			})
			if err != nil || first != len(pcm[0]) {
				t.Fatalf("decoded %d of %d frames: %v", first, len(pcm[0]), err)
			}
			got, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wav := alacTestWAV(pcm, tc.depth)
			want, err := waveform.WaveForm(t.Context(), bytes.NewReader(wav), int64(len(wav)), waveform.Options{})
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("ALAC waveform differs from the original PCM's waveform: %v", err)
			}
		})
	}
}

func TestALACPlaybackUsesTheSharedMP4MetadataReader(t *testing.T) {
	const depth = 16
	pcm := alacTestSamples(2, 4096, depth)
	cookie, packets := alacTestPackets(t, pcm, depth, false)
	data := alacTestMP4(cookie, packets, false)
	movie := bytes.LastIndex(data, []byte("moov")) - 4
	if movie < 0 {
		t.Fatal("ALAC fixture is missing its movie box")
	}
	box := func(kind string, payload []byte) []byte {
		head := binary.BigEndian.AppendUint32(nil, uint32(len(payload)+8))
		return append(append(head, kind...), payload...)
	}
	value := append(binary.BigEndian.AppendUint32(make([]byte, 0, 8), 1), 0, 0, 0, 0)
	value = append(value, "Lossless title"...)
	meta := box("meta", append(make([]byte, 4), box("ilst", box("\xa9nam", box("data", value)))...))
	data = append(data, box("udta", meta)...)
	binary.BigEndian.PutUint32(data[movie:], uint32(len(data)-movie))
	decoder, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decoder.Close() }()
	if got := decoder.Metadata().Title(); got != "Lossless title" {
		t.Fatalf("ALAC title = %q", got)
	}
	block, err := decoder.NextBlock()
	if err != nil || len(block) != 2 || !slices.Equal(block[0], pcm[0]) {
		t.Fatalf("ALAC packet was changed by metadata reading: %v", err)
	}
}

func TestWaveFormDecodesALACBeyondTheSourceFormatBoxBudget(t *testing.T) {
	const depth = 16
	pcm := alacTestSamples(2, 4096, depth)
	cookie, packets := alacTestPackets(t, pcm, depth, false)
	data := alacTestMP4(cookie, packets, false)
	movieStart := bytes.LastIndex(data, []byte("moov")) - 4
	if movieStart < 0 {
		t.Fatal("ALAC fixture is missing its movie box")
	}
	// Keep all packet offsets intact while moving the track metadata past the
	// inexpensive source format probe's box budget.
	padding := bytes.Repeat(waveformMP4TestBox("free"), 256)
	padded := bytes.Join([][]byte{data[:movieStart], padding, data[movieStart:]}, nil)
	reader := bytes.NewReader(padded)
	if got := codec.ReadSourceFormat(reader); got != (codec.SourceFormat{}) {
		t.Fatalf("source format read beyond its box budget: %+v", got)
	}
	want, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := waveform.WaveForm(t.Context(), reader, reader.Size(), waveform.Options{})
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("metadata padding changed the ALAC waveform: %v", err)
	}
}

func TestALACWaveformKeepsCenterSpeakersInBothSides(t *testing.T) {
	for _, tc := range []struct {
		name             string
		channels, center int
	}{
		{
			"four channels with front center",
			4,
			2,
		},
		{
			"four channels with rear center",
			4,
			3,
		},
		{
			"seven channels with rear center",
			7,
			6,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const depth, frames = 16, 4096
			pcm := make([][]int32, tc.channels)
			for ch := range pcm {
				pcm[ch] = make([]int32, frames)
			}
			for i := range pcm[tc.center] {
				pcm[tc.center][i] = -1 << (depth - 2)
			}
			cookie, packets := alacTestPackets(t, pcm, depth, false)
			data := alacTestMP4(cookie, packets, false)
			points, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
			if err != nil || len(points) != waveform.DefaultPoints {
				t.Fatalf("got %d waveform points and error %v", len(points), err)
			}
			const centerPeak = float32(0.5 / math.Sqrt2)
			want := [2]float32{centerPeak, centerPeak}
			for i, point := range points {
				if point != want {
					t.Fatalf("center speaker at point %d appears as %v, want %v", i, point, want)
				}
			}
		})
	}
}

func TestALACStopsDeliveringPCMWhenCanceledOrTruncated(t *testing.T) {
	pcm := alacTestSamples(2, 8203, 16)
	cookie, packets := alacTestPackets(t, pcm, 16, false)
	t.Run("cancellation after first frame", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		decoder, err := alac.Open(ctx, bytes.NewReader(alacTestMP4(cookie, packets, false)))
		if err != nil {
			t.Fatal(err)
		}
		var received int
		err = decoder.Decode(func(block [][]int32) {
			received += len(block[0])
			cancel()
		})
		if !errors.Is(err, context.Canceled) || received != 4096 {
			t.Fatalf("decoded %d frames after cancellation, error %v", received, err)
		}
	})
	t.Run("truncated packet cannot make a partial waveform", func(t *testing.T) {
		damaged := slices.Clone(packets)
		damaged[1] = damaged[1][:len(damaged[1])/2]
		data := alacTestMP4(cookie, damaged, false)
		points, err := waveform.WaveForm(t.Context(), bytes.NewReader(data), int64(len(data)), waveform.Options{})
		if points != nil || !errors.Is(err, alac.ErrDecode) {
			t.Fatalf("got %d waveform points and error %v for truncated packet", len(points), err)
		}
	})
	t.Run("open requires seeking", func(t *testing.T) {
		data := alacTestMP4(cookie, packets, false)
		if _, err := audio.NewDecoder[int32](t.Context(), bytes.NewBuffer(data)); !errors.Is(err, audio.ErrSeekRequired) {
			t.Fatalf("open returned %v, want the seek requirement", err)
		}
	})
	t.Run("metadata box size must stay within the movie", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			limit bool
		}{
			{
				"oversized extended box",
				false,
			},
			{
				"header crossing its parent",
				true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				data := alacTestMP4(cookie, packets, false)
				table := bytes.LastIndex(data, []byte("stbl")) - 4
				entry := table + 8 // stsd is the first child box.
				binary.BigEndian.PutUint32(data[entry:], 1)
				binary.BigEndian.PutUint64(data[entry+8:], 1<<63-1)
				if tc.limit {
					binary.BigEndian.PutUint32(data[table:], 20)
				}
				if _, err := alac.Open(t.Context(), bytes.NewReader(data)); !errors.Is(err, alac.ErrNoTrack) {
					t.Fatalf("open returned %v for invalid MP4 bounds", err)
				}
			})
		}
	})
}

func BenchmarkALACWaveForm(b *testing.B) {
	for _, tc := range []struct {
		name            string
		channels, depth int
		compressed      bool
	}{
		{
			"stereo16",
			2,
			16,
			true,
		},
		{
			"stereo24",
			2,
			24,
			true,
		},
		{
			"verbatim16",
			2,
			16,
			false,
		},
		{
			"surround24",
			6,
			24,
			false,
		},
	} {
		b.Run(tc.name, func(b *testing.B) {
			pcm := alacTestSamples(tc.channels, 131072, tc.depth)
			cookie, packets := alacTestPackets(b, pcm, tc.depth, tc.compressed)
			data := alacTestMP4(cookie, packets, false)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				reader := bytes.NewReader(data)
				if _, err := waveform.WaveForm(b.Context(), reader, reader.Size(), waveform.Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func alacTestSamples(channels, count, depth int) [][]int32 {
	rng := rand.NewPCG(5746, 117)
	pcm := make([][]int32, channels)
	for ch := range pcm {
		samples := make([]int32, count)
		for i := range samples {
			amplitude := 512 + (i/137+ch*263)%1536
			wave := (i*(31+10*ch))%ampLimit - ampLimit/2
			noise := int(rng.Uint64()%31) - 15
			value := (wave*amplitude/2048 + noise) << (depth - 13)
			samples[i] = int32(value)
		}
		samples[0] = -1 << (depth - 1)
		samples[count-1] = 1<<(depth-1) - 1
		pcm[ch] = samples
	}
	return pcm
}

const ampLimit = 4093

func alacTestPackets(t testing.TB, pcm [][]int32, depth int, compressed bool) ([]byte, [][]byte) {
	t.Helper()
	if !compressed {
		cookie := make([]byte, 24)
		binary.BigEndian.PutUint32(cookie, 4096)
		cookie[5], cookie[6], cookie[7], cookie[8], cookie[9] = byte(depth), 40, 10, 14, byte(len(pcm))
		binary.BigEndian.PutUint32(cookie[20:], 48000)
		var packets [][]byte
		for first := 0; first < len(pcm[0]); first += 4096 {
			end := min(first+4096, len(pcm[0]))
			packets = append(packets, verbatimALACTestPacket(t, pcm, depth, first, end))
		}
		return cookie, packets
	}
	data, err := os.ReadFile(fmt.Sprintf("testdata/alac-compressed-%d-%d.bin", depth, len(pcm[0])))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 24 {
		t.Fatal("compressed ALAC fixture is missing its magic cookie")
	}
	cookie, data := data[:24], data[24:]
	var packets [][]byte
	for len(data) != 0 {
		if len(data) < 4 {
			t.Fatal("compressed ALAC fixture is missing a packet length")
		}
		size := binary.BigEndian.Uint32(data)
		data = data[4:]
		if size < 3 || uint64(size) > uint64(len(data)) {
			t.Fatal("compressed ALAC fixture has an invalid packet length")
		}
		packet := data[:size]
		// Stereo element headers carry the verbatim flag in bit 22.
		if packet[2]&0x02 != 0 {
			t.Fatal("compressed ALAC fixture has a verbatim packet")
		}
		packets = append(packets, packet)
		data = data[size:]
	}
	return cookie, packets
}

func verbatimALACTestPacket(t testing.TB, pcm [][]int32, depth, first, end int) []byte {
	t.Helper()
	var data bytes.Buffer
	writer := bitio.NewWriter(&data)
	write := func(value uint64, bits uint8) {
		t.Helper()
		if err := writer.WriteBits(value, bits); err != nil {
			t.Fatal(err)
		}
	}
	element := func(tag uint64, channels ...int) {
		write(tag, 3)
		write(0, 16) // element instance and unused header bits
		write(9, 4)  // partial frame with verbatim samples
		write(uint64(end-first), 32)
		mask := uint64(1)<<depth - 1
		for i := first; i < end; i++ {
			for _, ch := range channels {
				write(uint64(pcm[ch][i])&mask, uint8(depth))
			}
		}
	}
	switch len(pcm) {
	case 2:
		element(1, 0, 1)
	case 4:
		element(0, 2)    // center
		element(1, 0, 1) // left and right
		element(0, 3)    // rear center
	case 6:
		element(0, 2)    // center
		element(1, 0, 1) // left and right
		element(1, 4, 5) // surround pair
		element(3, 3)    // LFE
	case 7:
		element(0, 2)    // center
		element(1, 0, 1) // left and right
		element(1, 4, 5) // surround pair
		element(0, 6)    // rear center
		element(3, 3)    // LFE
	default:
		t.Fatalf("unsupported verbatim fixture layout %d", len(pcm))
	}
	write(7, 3)
	if _, err := writer.Align(); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func alacTestMP4(cookie []byte, packets [][]byte, individualRuns bool) []byte {
	be := binary.BigEndian
	numbers := func(values ...uint32) []byte {
		var data []byte
		for _, value := range values {
			data = be.AppendUint32(data, value)
		}
		return data
	}
	box := func(kind string, parts ...[]byte) []byte {
		body := bytes.Join(parts, nil)
		return append(append(numbers(uint32(len(body)+8)), kind...), body...)
	}
	ftyp := box("ftyp", []byte("M4A "), numbers(0))
	start := uint32(len(ftyp) + 8)
	count := uint32(len(packets))
	sizes := numbers(0, 0, count)
	offsets := numbers(0, count)
	runs := numbers(0, 1, 1, 1, 1)
	if individualRuns {
		runs = numbers(0, count)
	}
	for i, packet := range packets {
		offsets = be.AppendUint32(offsets, start)
		sizes = be.AppendUint32(sizes, uint32(len(packet)))
		start += uint32(len(packet))
		if individualRuns {
			runs = append(runs, numbers(uint32(i+1), 1, 1)...)
		}
	}
	entry := box("alac", make([]byte, 28), box("alac", numbers(0), cookie))
	table := box(
		"stbl",
		box("stsd", numbers(0, 1), entry),
		box("stsz", sizes),
		box("stco", offsets),
		box("stsc", runs),
	)
	moov := box("moov", box("trak", box("mdia", box("minf", table))))
	return bytes.Join([][]byte{ftyp, box("mdat", packets...), moov}, nil)
}

func alacTestWAV(pcm [][]int32, depth int) []byte {
	width := (depth + 7) / 8
	channels := len(pcm)
	stride := width * channels
	size := stride * len(pcm[0])
	wav := make([]byte, size+44)
	le := binary.LittleEndian
	copy(wav, "RIFF")
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	le.PutUint32(wav[16:], 16)
	le.PutUint16(wav[20:], 1)
	le.PutUint16(wav[22:], uint16(channels))
	le.PutUint32(wav[24:], 48000)
	le.PutUint32(wav[28:], uint32(48000*stride))
	le.PutUint16(wav[32:], uint16(stride))
	le.PutUint16(wav[34:], uint16(width*8))
	copy(wav[36:], "data")
	le.PutUint32(wav[40:], uint32(size))
	pos := 44
	for i := range pcm[0] {
		for ch := range pcm {
			sample := uint32(pcm[ch][i]) << (width*8 - depth)
			for j := range width {
				wav[pos] = byte(sample >> (j * 8))
				pos++
			}
		}
	}
	return wav
}
