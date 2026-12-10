package dsdiff_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/dsdiff"
)

func openDemuxer(t *testing.T, data []byte) media.Demuxer {
	t.Helper()
	r := bytes.NewReader(data)
	d, err := dsdiff.Container{}.NewDemuxer(context.Background(), media.Input{Reader: r, At: r, Size: int64(len(data))}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Seeking uncompressed DSDIFF lands on a whole byte of one-bit samples and
// the next packet holds exactly the bytes from there. If this breaks, a seek
// plays the wrong audio or splits a byte.
func TestSeekPacketUncompressedLandsOnByte(t *testing.T) {
	packed := make([]byte, 2*1000) // 1000 bytes per channel, stereo
	for i := range packed {
		packed[i] = byte(i * 7)
	}
	d := openDemuxer(t, dff(2822400, 2, packed))
	defer func() { _ = d.Close() }()
	seeker := d.(media.PacketSeeker)
	total := d.Streams()[0].DSD.SampleCount
	if total != 8000 {
		t.Fatalf("SampleCount = %d, want 8000", total)
	}

	landed, err := seeker.SeekPacket(0, 8*100+5)
	if err != nil {
		t.Fatal(err)
	}
	if landed != 800 {
		t.Fatalf("landed = %d, want 800", landed)
	}
	p, err := d.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if p.PTS != 800 || !bytes.HasPrefix(packed[2*100:], p.Data[:min(len(p.Data), 16)]) {
		t.Fatalf("packet PTS %d data % x does not start at byte 100", p.PTS, p.Data[:min(len(p.Data), 8)])
	}

	if landed, err = seeker.SeekPacket(0, total+50); err != nil || landed != total {
		t.Fatalf("seek past end = %d, %v; want %d", landed, err, total)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.EOF) {
		t.Fatalf("ReadPacket after seeking to end: %v", err)
	}
	if landed, err = seeker.SeekPacket(0, -10); err != nil || landed != 0 {
		t.Fatalf("negative seek = %d, %v; want 0", landed, err)
	}
}

// A DST file seeks to frame starts (1/75 s), since frames cannot be split.
func TestSeekPacketDSTLandsOnFrameStart(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/stereo-dst.dff")
	if err != nil {
		t.Fatal(err)
	}
	d := openDemuxer(t, data)
	defer func() { _ = d.Close() }()
	const frameTicks = 2822400 / 75
	total := d.Streams()[0].DSD.SampleCount
	if total < 2*frameTicks {
		t.Fatalf("fixture has only %d samples", total)
	}
	landed, err := d.(media.PacketSeeker).SeekPacket(0, frameTicks+123)
	if err != nil {
		t.Fatal(err)
	}
	if landed != frameTicks {
		t.Fatalf("landed = %d, want %d", landed, frameTicks)
	}
	p, err := d.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if p.PTS != frameTicks {
		t.Fatalf("packet PTS = %d, want %d", p.PTS, frameTicks)
	}
}

func TestSeekPacketErrors(t *testing.T) {
	d := openDemuxer(t, dff(2822400, 2, make([]byte, 64)))
	seeker := d.(media.PacketSeeker)
	if _, err := seeker.SeekPacket(3, 0); !errors.Is(err, audio.ErrInvalidTrack) {
		t.Errorf("unknown stream: err = %v", err)
	}
	_ = d.Close()
	if _, err := seeker.SeekPacket(0, 0); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("after Close: err = %v", err)
	}
	if _, err := d.ReadPacket(); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("ReadPacket after Close: err = %v", err)
	}
}

func TestContainerExtensions(t *testing.T) {
	if got := (dsdiff.Container{}).Extensions(); len(got) != 1 || got[0] != ".dff" {
		t.Errorf("Extensions = %v", got)
	}
}
