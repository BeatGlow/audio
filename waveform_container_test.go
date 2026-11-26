package audio_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	waxaudio "github.com/colespringer/waxflow/audio"
	"github.com/colespringer/waxflow/codec"
	waxalac "github.com/colespringer/waxflow/codec/alac"
	"github.com/colespringer/waxflow/codec/pcm"
	"github.com/colespringer/waxflow/container"
	"github.com/colespringer/waxflow/container/mka"

	"github.com/BeatGlow/audio"
)

func TestWaveFormKeepsALACAndMatroskaChannelsDistinct(t *testing.T) {
	for _, test := range []struct {
		name      string
		data      func(*testing.T) []byte
		leftPeak  float32
		rightPeak float32
	}{
		{"Apple Lossless stereo", waveformALAC, 0.5, 0},
		{"Matroska 5.1 with rear-right signal", waveformMatroskaPCM, 0, 0.35355338},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := bytes.NewReader(test.data(t))
			peaks, err := audio.WaveForm(t.Context(), reader, reader.Size())
			if err != nil {
				t.Fatal(err)
			}
			if len(peaks) != audio.WaveformPoints {
				t.Fatalf("got %d points, want %d", len(peaks), audio.WaveformPoints)
			}
			var left, right float32
			for _, pair := range peaks {
				left, right = max(left, pair[0]), max(right, pair[1])
			}
			if left != test.leftPeak || right != test.rightPeak {
				t.Fatalf("left and right peaks = %g, %g, want %g, %g", left, right, test.leftPeak, test.rightPeak)
			}
		})
	}
}

func waveformMatroskaPCM(t *testing.T) []byte {
	t.Helper()
	const channels, frames = 6, 240
	config := pcm.Config{Encoding: pcm.SignedInt, Bits: 16}
	codecConfig, err := config.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	muxer := mka.NewMuxer(&file, nil)
	format := config.PCMFormat(48_000, channels, 0)
	if err := muxer.Begin([]container.Track{{ID: 0, Codec: codec.PCM, CodecConfig: codecConfig, Fmt: format, Samples: frames}}); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, channels*2*frames)
	for i := range frames {
		binary.LittleEndian.PutUint16(data[(i*channels+5)*2:], 16_384)
	}
	if err := muxer.WritePacket(container.Packet{Track: 0, Packet: codec.Packet{Data: data, Dur: frames, Sync: true}}); err != nil {
		t.Fatal(err)
	}
	if err := muxer.End(codec.Trailer{Samples: frames}); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func waveformALAC(t *testing.T) []byte {
	t.Helper()
	format := waxaudio.Format{Rate: 44_100, Channels: 2, Type: waxaudio.Int, BitDepth: 16}
	encoder, err := waxalac.NewEncoder(format, nil)
	if err != nil {
		t.Fatal(err)
	}
	const frames = 4096
	pcm := waxaudio.Get(encoder.InputFormat(), frames)
	defer waxaudio.Put(pcm)
	pcm.N = frames
	clear(pcm.ChanI(1))
	for i := range frames {
		pcm.ChanI(0)[i] = 16_384
	}
	var packet []byte
	emit := func(p codec.Packet) error {
		packet = append(packet, p.Data...)
		return nil
	}
	if err := encoder.Encode(pcm, emit); err != nil {
		t.Fatal(err)
	}
	if _, err := encoder.Finish(emit); err != nil {
		t.Fatal(err)
	}
	if len(packet) == 0 {
		t.Fatal("ALAC test encoder produced no packet")
	}

	// One progressive MP4 audio sample, in one chunk. The cookie, sample
	// size, and chunk offset let the decoder read that one ALAC frame.
	numbers := func(values ...uint32) []byte {
		var data []byte
		for _, value := range values {
			data = binary.BigEndian.AppendUint32(data, value)
		}
		return data
	}
	box := func(kind string, parts ...[]byte) []byte {
		payload := bytes.Join(parts, nil)
		return append(append(numbers(uint32(len(payload)+8)), kind...), payload...)
	}
	ftyp := box("ftyp", []byte("M4A "), numbers(0))
	entry := box("alac", make([]byte, 28), box("alac", numbers(0), encoder.CodecConfig()))
	stbl := box("stbl",
		box("stsd", numbers(0, 1), entry),
		box("stsz", numbers(0, uint32(len(packet)), 1)),
		box("stco", numbers(0, 1, uint32(len(ftyp)+8))),
		box("stsc", numbers(0, 1, 1, 1, 1)))
	moov := box("moov", box("trak", box("mdia", box("minf", stbl))))
	return bytes.Join([][]byte{ftyp, box("mdat", packet), moov}, nil)
}
