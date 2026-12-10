package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/internal/test/internal/demoplay"
	"github.com/BeatGlow/audio/internal/test/internal/demoqa"
	"github.com/BeatGlow/audio/media/sequencer/it"
)

func TestArchiveExcerptsRenderAtBothRates(t *testing.T) {
	expected := []struct {
		format, sha, passage string
	}{
		{
			"mod",
			"0c5cfb456c163a141bfa733792946eb7012c622ae79292c505c748a546c27e0b",
			"order 1 row 63  pitch slide down 204, channel 4",
		},
		{
			"xm",
			"68b508807265bc9c2535ca1e31ca2946788d684616b25b56deccb76098bd56a5",
			"order 0 row 22  sample offset 902, channel 2",
		},
		{
			"s3m",
			"f44d310ecc44880658362c24c058490cf5ae2ef6f1c4c9504ed74b55b44a34b7",
			"order 1 row 60  pitch slide up F0F, channel 1",
		},
		{
			"it",
			"422a824658432c1826d1f55f6cbfe607198a9c387a9ad67d802d7de01e04b9a3",
			"order 2 row 60  pitch slide down E09, channel 1",
		},
	}
	if len(expected) != len(playlist) {
		t.Fatal("archive playlist and verified sources differ")
	}
	for i, entry := range playlist {
		t.Run(entry.format, func(t *testing.T) {
			data, err := songs.ReadFile("testdata/" + entry.file)
			if err != nil {
				t.Fatal(err)
			}
			want := expected[i]
			if checksum := fmt.Sprintf("%x", sha256.Sum256(data)); entry.format != want.format || checksum != want.sha {
				t.Fatalf("archive song %s SHA-256 %s, want %s", entry.file, checksum, want.sha)
			}
			for _, rate := range []int{44100, 48000} {
				format := audio.Format{
					RateHz: rate,
					Layout: audio.Layout{
						audio.FrontLeft,
						audio.FrontRight,
					},
					Encoding: audio.Encoding{
						Kind: audio.FloatPCM,
						Bits: 32,
					},
				}
				render := func(blockSize int) ([sha256.Size]byte, string, float64, float64) {
					var trace bytes.Buffer
					player, err := entry.open(format, data, entry.gain, entry.markers, &trace)
					if err != nil {
						t.Fatal(err)
					}
					return excerptDigest(t, player, entry.seconds*rate, blockSize, &trace)
				}
				first, trace, peak, rms := render(113)
				second, again, _, _ := render(1024)
				if first != second || trace != again {
					t.Fatalf("%d Hz: PCM or native event frames changed with read size", rate)
				}
				if !strings.Contains(trace, want.passage) {
					t.Errorf("%d Hz: missing %q in %s", rate, want.passage, trace)
				}
				if rms < .045 || peak >= .93 {
					t.Errorf("%d Hz: peak %.3f, RMS %.3f", rate, peak, rms)
				}
			}
		})
	}
}

func excerptDigest(t *testing.T, source audio.Source[float32], frames, blockSize int, trace *bytes.Buffer) ([sha256.Size]byte, string, float64, float64) {
	t.Helper()
	hash := sha256.New()
	left, right := make([]float32, blockSize), make([]float32, blockSize)
	encoded := make([]byte, 8*blockSize)
	var peak, squared float64
	for remaining := frames; remaining > 0; {
		block := min(blockSize, remaining)
		n, err := source.ReadFrames(audio.Buffer[float32]{left[:block], right[:block]})
		if n != block || err != nil {
			t.Fatalf("read %d of %d frames: %v", n, block, err)
		}
		for i := range n {
			binary.LittleEndian.PutUint32(encoded[8*i:], math.Float32bits(left[i]))
			binary.LittleEndian.PutUint32(encoded[8*i+4:], math.Float32bits(right[i]))
			l, r := float64(left[i]), float64(right[i])
			peak = max(peak, math.Abs(l), math.Abs(r))
			squared += l*l + r*r
		}
		if _, err := hash.Write(encoded[:8*n]); err != nil {
			t.Fatal(err)
		}
		remaining -= n
	}
	return [sha256.Size]byte(hash.Sum(nil)), trace.String(), peak, math.Sqrt(squared / float64(2*frames))
}

func TestBaselinePlaylistWAVIncludesKorobeiniki(t *testing.T) {
	var trace, wav bytes.Buffer
	ctx := t.Context()
	if err := demoplay.RenderWAV(ctx, &wav, func(format audio.Format) (audio.Source[float32], int, error) {
		return arrange(ctx, format, "", false, "", 220, &trace)
	}); err != nil {
		t.Fatal(err)
	}
	const rate, start, frames = 48000, 84 * 48000, 84*48000 + 954240
	left, right, err := demoqa.Stereo16(wav.Bytes(), rate, frames)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(trace.String(), "opening PCM matches") {
		t.Fatal("missing authored restart verification")
	}
	band := func(ms, length int, hz float64) float64 {
		signal := make([]float64, length*48)
		offset := start + ms*48
		for i := range signal {
			signal[i] = (left[offset+i] + right[offset+i]) * .5
		}
		return demoqa.BandLevel(signal, hz, rate)
	}
	if band(1060, 32, 1320) < .085 || band(7864, 25, 392) < .1 {
		t.Fatal("missing the FM lead or pitched PCM answer")
	}
	if longer, shorter := band(1200, 60, 49), band(8000, 60, 49); longer < .025 || shorter > .017 || band(7835, 60, 59) < .055 {
		t.Fatalf("kick PCM tail levels 808 %.3f, 909 %.3f", longer, shorter)
	}
}

func TestSingleProfileStopsAtItsExcerptBoundary(t *testing.T) {
	format := audio.Format{
		RateHz: 12000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	player, frames, err := arrange(t.Context(), format, "s3m", false, "", 220, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[float32]{make([]float32, frames+1), make([]float32, frames+1)}
	if n, err := player.ReadFrames(block); n != 18*12000 || err != io.EOF {
		t.Fatalf("read %d frames and %v, expected the 18-second excerpt and EOF", n, err)
	}
}

func TestArchivedITCompressedSampleMatchesReference(t *testing.T) {
	data, err := songs.ReadFile("testdata/dmcjingl.it")
	if err != nil {
		t.Fatal(err)
	}
	module, err := it.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	sample := module.Samples[7]
	if sample.Length != 9900 || sample.LoopStart != 2000 || sample.LoopEnd != 5499 ||
		sample.Volume != 40 || sample.GlobalVolume != 64 || sample.Flags != 89 {
		t.Fatalf("unexpected archive IT sample header: length %d, loop %d:%d, volume %d/%d, flags %02X",
			sample.Length, sample.LoopStart, sample.LoopEnd, sample.Volume, sample.GlobalVolume, sample.Flags)
	}
	decoded := make([]byte, len(sample.PCM[0]))
	for i, v := range sample.PCM[0] {
		decoded[i] = byte(int8(math.Round(v * 128)))
	}
	// Signed PCM dumped from sample eight using libxmp 5c63c2f7.
	const want = "a9de5d92f5827bc7a262884cfd5bb9bf37dac75715014361284fc6f5ed0b788c"
	if got := fmt.Sprintf("%x", sha256.Sum256(decoded)); got != want {
		t.Fatalf("sample PCM SHA-256 %s, want %s", got, want)
	}
}
