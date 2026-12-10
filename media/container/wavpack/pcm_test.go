package wavpack_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/wavpack"
)

type pcmFixture struct {
	Name       string `json:"name"`
	Rate       int    `json:"rate"`
	Main       []byte `json:"main"`
	Correction []byte `json:"correction"`
}

func pcmFixtures(t testing.TB) []pcmFixture {
	t.Helper()
	data, err := os.ReadFile("../../codec/wavpack/testdata/pcm.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []pcmFixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func TestPCMPackets(t *testing.T) {
	for _, fixture := range pcmFixtures(t) {
		t.Run(fixture.Name, func(t *testing.T) {
			for _, random := range []bool{true, false} {
				in := media.Input{Reader: bytes.NewReader(fixture.Main), Size: -1}
				if random {
					in = media.Input{Reader: bytes.NewReader(fixture.Main), At: bytes.NewReader(fixture.Main), Size: int64(len(fixture.Main))}
				}
				var closed bool
				o := media.DemuxOptions{Name: "x.wv", OpenFile: func(name string) (io.ReadSeeker, error) {
					if name != "x.wvc" || fixture.Correction == nil {
						return nil, os.ErrNotExist
					}
					return &closeRecorder{Reader: bytes.NewReader(fixture.Correction), closed: &closed}, nil
				}}
				d, err := wavpack.Container{}.NewDemuxer(t.Context(), in, o)
				if err != nil {
					t.Fatal(err)
				}
				s := d.Streams()
				if len(s) != 1 || s[0].Codec != wavpack.CodecWavPack || s[0].Frames != 449 || s[0].TimeBase != fixture.Rate || len(s[0].Config) < 32 {
					t.Fatalf("streams = %+v", s)
				}
				_, canSeek := d.(media.PacketSeeker)
				if canSeek != random {
					t.Fatalf("seek = %v, random access %v", canSeek, random)
				}
				var pts int64
				for {
					p, err := d.ReadPacket()
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if p.PTS != pts || !p.Sync || p.Duration <= 0 {
						t.Fatalf("packet = %+v, want PTS %d", p, pts)
					}
					pts += p.Duration
				}
				if pts != 449 {
					t.Fatalf("packets cover %d frames", pts)
				}
				if canSeek {
					landed, err := d.(media.PacketSeeker).SeekPacket(0, 300)
					if err != nil || landed > 300 || landed < 300-128 {
						t.Fatalf("seek landed at %d: %v", landed, err)
					}
					p, err := d.ReadPacket()
					if err != nil || p.PTS != landed {
						t.Fatalf("packet after seek = %+v, %v", p, err)
					}
				}
				if err := d.Close(); err != nil {
					t.Fatal(err)
				}
				if fixture.Correction != nil && !closed {
					t.Fatal("correction file left open")
				}
			}
		})
	}
}

type closeRecorder struct {
	*bytes.Reader
	closed *bool
}

func (c *closeRecorder) Close() error { *c.closed = true; return nil }
