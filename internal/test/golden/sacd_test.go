package golden_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/all"
	"github.com/BeatGlow/audio/media/container/sacd"
)

func sacdFixtureImage(t testing.TB) []byte {
	t.Helper()
	f, err := os.Open("../../../testdata/sacd-2064.iso.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func openSACDDemuxer(t testing.TB, image []byte, o media.DemuxOptions) media.Demuxer {
	t.Helper()
	r := bytes.NewReader(image)
	d, err := sacd.Container{}.NewDemuxer(t.Context(), media.Input{Reader: r, At: r, Size: int64(len(image))}, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// TestSACDRealDiscGoldenOutput pins the bytes the repository's real SACD image
// (testdata/sacd-2064.iso.gz) produces: the DST packets the demuxer yields
// for the whole area and for each track, and the PCM the public reader
// decodes from the image. The values were taken from the build whose
// `ba transcode` WAV output matched the removed byte-level reference reader
// (SHA-256 6417d0498e30f9c5..., 56570 bytes). If this test fails, a disc
// that used to rip or play correctly now yields different audio, or the
// wrong frames for a track.
// sacdPCMSums holds the SHA-256 of the decoded PCM for each build variant.
// The amd64 and arm64 decimation kernels round differently from the pure Go
// path, so each path has its own value. Every one is pinned so that a change
// to the DST decoder or the decimator on any path shows up.
var sacdPCMSums = map[string]string{
	"arm64":        "eaf8d817df6e85fbdbd250147749a798d6c3216296ed46cafae46473b2d87533",
	"amd64-avx":    "5732c9a056afc28376e09c47fa7d0ab182903773fc7bd8e9e53057b14a97b0d6",
	"arm64-purego": "b4584a122f7b0ac82275457147a117bff8dc830b7224839b95fe7cd40c0bfb13",
	"amd64-purego": "b4584a122f7b0ac82275457147a117bff8dc830b7224839b95fe7cd40c0bfb13",
}

func TestSACDRealDiscGoldenOutput(t *testing.T) {
	image := sacdFixtureImage(t)

	packetSums := []struct {
		name    string
		options media.DemuxOptions
		packets int
		bytes   int
		sha256  string // Over the concatenated packet payloads.
	}{
		{"area", media.DemuxOptions{}, 6, 21021, "d1374a8a79b369f72dbb5ec3f2e321a69e48f1dd36e0a10273e12e6d13c336c7"},
		{"track1", media.DemuxOptions{Track: 1, TrackSelected: true}, 2, 6977, "0cac2b2eb918fa32024b06d6020c580cbe2911b40f8aaed7b5f2e1ec349f6efb"},
		{"track2", media.DemuxOptions{Track: 2, TrackSelected: true}, 4, 14044, "fb8aae443f31e92c268f8d61d4b9f0ffb356ffd5036cb48db02b3bf96a2f8e9a"},
	}
	for _, want := range packetSums {
		t.Run("packets/"+want.name, func(t *testing.T) {
			d := openSACDDemuxer(t, image, want.options)
			streams := d.Streams()
			if len(streams) != 1 || streams[0].Codec != sacd.CodecDST {
				t.Fatalf("streams %+v", streams)
			}
			h := sha256.New()
			var n, size int
			for {
				p, err := d.ReadPacket()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				h.Write(p.Data)
				n++
				size += len(p.Data)
			}
			got := hex.EncodeToString(h.Sum(nil))
			if n != want.packets || size != want.bytes || got != want.sha256 {
				t.Errorf("%d packets, %d bytes, sha256 %s; want %d, %d, %s", n, size, got, want.packets, want.bytes, want.sha256)
			}
		})
	}

	t.Run("pcm", func(t *testing.T) {
		r, err := media.NewReader[int32](t.Context(), bytes.NewReader(image))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		format := r.PCMFormat()
		buf := make(audio.Buffer[int32], len(format.Layout))
		for ch := range buf {
			buf[ch] = make([]int32, 4096)
		}
		h := sha256.New()
		frames := 0
		for {
			n, err := r.ReadFrames(buf)
			// Interleave little-endian, one frame at a time.
			for i := range n {
				for ch := range buf {
					var b [4]byte
					binary.LittleEndian.PutUint32(b[:], uint32(buf[ch][i]))
					h.Write(b[:])
				}
			}
			frames += n
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		got := fmt.Sprintf("%d Hz %v %v: %d frames sha256 %s", format.RateHz, format.Layout, format.Encoding, frames, hex.EncodeToString(h.Sum(nil)))
		sum, ok := sacdPCMSums[variant]
		if !ok {
			t.Skipf("no PCM recorded for variant %s; got %s", variant, got)
		}
		if want := "88200 Hz [FL FR] {1 32}: 7056 frames sha256 " + sum; got != want {
			t.Errorf("variant %s: got %s, want %s", variant, got, want)
		}
	})
}
