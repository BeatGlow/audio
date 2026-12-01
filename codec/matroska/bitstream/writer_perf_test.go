package bitstream_test

import (
	"io"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
)

func BenchmarkMatroskaMuxWriter(b *testing.B) {
	opus := matroskastream.Track{
		CodecID: "A_OPUS", SampleRate: 48000, Channels: 2,
		CodecPrivate: []byte("OpusHead\x01\x02\x38\x01\x80\xbb\x00\x00\x00\x00\x00"),
		CodecDelay:   6500 * time.Microsecond,
		SeekPreRoll:  80 * time.Millisecond,
	}
	pcm := matroskastream.Track{CodecID: "A_PCM/INT/LIT", SampleRate: 48000, Channels: 2, BitDepth: 24}
	for _, workload := range []struct {
		name       string
		track      matroskastream.Track
		options    matroskastream.WriteOptions
		packets    int
		frames     int
		packetSize int
	}{
		{
			name: "WebMOpus", track: opus, options: matroskastream.WriteOptions{WebM: true},
			packets: 500, frames: 960, packetSize: 400,
		},
		{
			name: "MatroskaPCM", track: pcm,
			packets: 118, frames: 4096, packetSize: 4096 * 6,
		},
		{
			name: "ShortWebMOpus", track: opus, options: matroskastream.WriteOptions{WebM: true},
			packets: 5, frames: 960, packetSize: 400,
		},
	} {
		b.Run(workload.name, func(b *testing.B) {
			data := make([]byte, workload.packetSize)
			packets := make([]matroskastream.AudioPacket, workload.packets)
			for i := range packets {
				start, _ := audio.TimeAtFrame(int64(i*workload.frames), workload.track.SampleRate)
				end, _ := audio.TimeAtFrame(int64((i+1)*workload.frames), workload.track.SampleRate)
				packets[i] = matroskastream.AudioPacket{Data: data, Timestamp: start, Duration: end - start}
			}
			if workload.options.WebM {
				packets[len(packets)-1].DiscardPadding = time.Millisecond
			}
			b.ReportAllocs()
			b.SetBytes(int64(workload.packetSize * workload.packets))
			for b.Loop() {
				writer, err := matroskastream.NewWriter(io.Discard, workload.track, workload.options)
				if err != nil {
					b.Fatal(err)
				}
				for _, packet := range packets {
					if err := writer.WritePacket(packet); err != nil {
						b.Fatal(err)
					}
				}
				if err := writer.Finish(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
