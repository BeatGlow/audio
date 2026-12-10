package mp4_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	ialac "github.com/BeatGlow/audio/internal/alac"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/mp4"
)

// TestALACPacketFixtures wraps the packets of the golden ALAC fixtures with
// the muxer, and decodes them with both APIs and the golden record.
func TestALACPacketFixtures(t *testing.T) {
	paths, _ := filepath.Glob(filepath.Join("..", "..", "..", "testdata", "alac-compressed-*.bin"))
	if len(paths) != 4 {
		t.Fatalf("found %d fixtures", len(paths))
	}
	for _, path := range paths {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			stem := strings.TrimSuffix(name, ".bin")
			frames, _ := strconv.ParseInt(stem[strings.LastIndexByte(stem, '-')+1:], 10, 64)
			cookie := data[:24]
			var packets [][]byte
			for rest := data[24:]; len(rest) != 0; {
				n := int(binary.BigEndian.Uint32(rest))
				packets = append(packets, rest[4:4+n])
				rest = rest[4+n:]
			}
			depth := int(cookie[5])
			s := media.Stream{
				Codec: mp4.CodecALAC, Config: cookie, TimeBase: int(binary.BigEndian.Uint32(cookie[20:])), Frames: frames,
				Format: audio.Format{RateHz: int(binary.BigEndian.Uint32(cookie[20:])), Layout: ialac.PCMLayout(int(cookie[9])),
					Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: depth}},
			}
			out := &memFile{}
			mux, err := mp4.Container{}.NewMuxer(t.Context(), out, media.MuxOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mux.AddStream(s); err != nil {
				t.Fatal(err)
			}
			for i, p := range packets {
				d := int64(4096)
				if i == len(packets)-1 {
					d = frames - int64(i)*4096
				}
				if err := mux.WritePacket(media.Packet{Data: p, Duration: d}); err != nil {
					t.Fatal(err)
				}
			}
			if err := mux.Finish([]media.Stream{s}); err != nil {
				t.Fatal(err)
			}
			cur, err := media.NewReader[int32](t.Context(), bytes.NewReader(out.buf))
			if err != nil {
				t.Fatal(err)
			}
			got := drain[int32](t, cur, 1000)
			if n, ok := any(cur).(audio.FrameCounter).FrameCount(); !ok || n != frames || int64(got.Frames()) != frames {
				t.Fatalf("frames %d/%v decoded %d, want %d", n, ok, got.Frames(), frames)
			}
			rec := goldenRecordFile(t, "testdata__"+name+".txt")
			h := sha256.New()
			var b [4]byte
			for i := 0; i < got.Frames(); i++ {
				for ch := range got {
					binary.LittleEndian.PutUint32(b[:], uint32(got[ch][i]))
					h.Write(b[:])
				}
			}
			if fmt.Sprintf("%x", h.Sum(nil)) != rec["packets.decode.sha256"] || strconv.Itoa(got.Frames()) != rec["packets.decode.frames"] {
				t.Fatalf("golden mismatch: %x", h.Sum(nil))
			}
		})
	}
}

func goldenRecordFile(t *testing.T, file string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "internal", "test", "golden", "testdata", "golden", "fixtures", file))
	if err != nil {
		t.Fatal(err)
	}
	rec := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, " = "); ok {
			rec[k] = v
		}
	}
	return rec
}
