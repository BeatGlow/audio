package dsf_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/dsf"
)

func openDemuxer(t *testing.T, data []byte) media.Demuxer {
	t.Helper()
	r := bytes.NewReader(data)
	d, err := dsf.Container{}.NewDemuxer(context.Background(), media.Input{Reader: r, At: r, Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Seeking in a DSF file lands on the start of the block that holds the
// target and the next packet starts exactly there. If this breaks, a seek
// plays the wrong part of the track or repeats audio.
func TestSeekPacketLandsOnBlockStart(t *testing.T) {
	data := dsfFile(t, 64, 44100, 2, 3000, 0)
	d := openDemuxer(t, data)
	defer func() { _ = d.Close() }()
	seeker := d.(media.PacketSeeker)
	const perBlock = 4096 * 8
	total := d.Streams()[0].DSD.SampleCount
	if total <= 2*perBlock {
		t.Fatalf("fixture too short: %d samples", total)
	}

	tests := []struct {
		name        string
		pts, landed int64
	}{
		{"inside the third block", 2*perBlock + 100, 2 * perBlock},
		{"exact block start", perBlock, perBlock},
		{"negative clamps to start", -5, 0},
		{"past the end lands on the end", total + 1000, total},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			landed, err := seeker.SeekPacket(0, tt.pts)
			if err != nil {
				t.Fatal(err)
			}
			if landed != tt.landed {
				t.Fatalf("landed = %d, want %d", landed, tt.landed)
			}
			p, err := d.ReadPacket()
			if tt.landed == total {
				if !errors.Is(err, io.EOF) {
					t.Fatalf("ReadPacket after seek to end: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.PTS != tt.landed {
				t.Fatalf("packet PTS = %d, want %d", p.PTS, tt.landed)
			}
		})
	}
}

func TestSeekPacketErrors(t *testing.T) {
	d := openDemuxer(t, dsfFile(t, 64, 44100, 2, 3000, 0))
	seeker := d.(media.PacketSeeker)
	if _, err := seeker.SeekPacket(1, 0); !errors.Is(err, audio.ErrInvalidTrack) {
		t.Errorf("unknown stream: err = %v, want ErrInvalidTrack", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := seeker.SeekPacket(0, 0); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("after Close: err = %v, want io.ErrClosedPipe", err)
	}
}

func TestContainerNameExtensionsAndCodecs(t *testing.T) {
	c := dsf.Container{}
	if c.Name() != dsf.Name || len(c.Extensions()) != 1 || c.Extensions()[0] != ".dsf" {
		t.Errorf("Name/Extensions = %q %v", c.Name(), c.Extensions())
	}
	if !c.Accepts(dsf.CodecDSD) || c.Accepts("flac") {
		t.Error("Accepts must be true only for packed DSD")
	}
}
