package codec

import (
	"bytes"
	"io"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

func TestMatroskaWriterRemuxesAudioWithoutAnEncoder(t *testing.T) {
	RegisterBuiltinFormat("Matroska")
	for _, fixture := range []string{
		"matroska-aac-he-v2-stereo.mka",
		"matroska-ac3.mka",
		"matroska-eac3.mka",
		"matroska-truehd-51.mka",
		"matroska-dts-core-51.mka",
		"matroska-dts-xll-51.mka",
	} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile("../testdata/" + fixture)
			if err != nil {
				t.Fatal(err)
			}
			input, tracks, err := matroskaAudioTracks(t.Context(), io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))))
			if err != nil {
				t.Fatal(err)
			}
			track := tracks[0]
			budget := maxMatroskaElements
			if err := track.readMetadata(input, &budget); err != nil {
				t.Fatal(err)
			}
			packets, err := newMatroskaPacketCursor(input, track)
			if err != nil {
				t.Fatal(err)
			}
			var dst bytes.Buffer
			out, err := NewMatroskaWriter(&dst, MatroskaTrack{
				CodecID: track.codecID, CodecPrivate: track.codecPrivate, SampleRate: track.rate,
				Channels: track.channels, BitDepth: track.bits, CodecDelay: time.Duration(track.codecDelayNs),
			}, MatroskaWriteOptions{})
			if err != nil {
				t.Fatal(err)
			}
			// Compare codec payloads and trimming. Use a fixed packet clock
			// here because the sequential PCM decoder does not use timestamps.
			const duration = 40 * time.Millisecond
			for at := time.Duration(0); ; at += duration {
				packet, err := packets.NextPacket()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := out.WritePacket(MatroskaAudioPacket{
					Data: packet.data, Timestamp: at, Duration: duration,
					DiscardPadding: time.Duration(packet.discardPaddingNs),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := out.Finish(); err != nil {
				t.Fatal(err)
			}
			inPCM := decodedMatroskaPCM(t, data)
			outPCM := decodedMatroskaPCM(t, dst.Bytes())
			if len(outPCM) != len(inPCM) || inPCM.Frames() == 0 {
				t.Fatalf("decoded channel counts %d and %d, input frames %d", len(inPCM), len(outPCM), inPCM.Frames())
			}
			for ch := range inPCM {
				if !slices.Equal(inPCM[ch], outPCM[ch]) {
					t.Fatalf("channel %d differs after remuxing", ch)
				}
			}
		})
	}
}

func decodedMatroskaPCM(t *testing.T, data []byte) audio.Buffer[float32] {
	t.Helper()
	d, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	pcm := make(audio.Buffer[float32], len(d.PCMFormat().Layout))
	for {
		block, err := d.NextBlock()
		if err == io.EOF {
			return pcm
		}
		if err != nil {
			t.Fatal(err)
		}
		for ch := range block {
			pcm[ch] = append(pcm[ch], block[ch]...)
		}
	}
}
