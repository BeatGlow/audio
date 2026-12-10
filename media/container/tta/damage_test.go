package tta_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/tta"
)

// fixHeader recomputes the header CRC.
func fixHeader(b []byte) []byte {
	binary.LittleEndian.PutUint32(b[18:], crc32.ChecksumIEEE(b[:18]))
	return b
}

func TestDamage(t *testing.T) {
	good := stripAPE(t, readFile(t, "stereo-16-92161.tta")) // Three frames.
	open := func(data []byte, forward bool) error {
		var r io.Reader = bytes.NewReader(data)
		if forward {
			r = onlyReader{r}
		}
		_, _, err := planes(t, r)
		return err
	}
	mod := func(f func(b []byte) []byte) []byte { return f(bytes.Clone(good)) }
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"header CRC", mod(func(b []byte) []byte { b[20] ^= 1; return b }), media.ErrUnsupported},
		{"signature", mod(func(b []byte) []byte { b[0] = 'X'; return b }), nil},
		{"seek table CRC", mod(func(b []byte) []byte { b[22+3] ^= 0x40; return b }), audio.ErrFormat},
		{"frame CRC", mod(func(b []byte) []byte { b[len(b)-9] ^= 1; return b }), nil},
		{"truncated header", good[:15], io.ErrUnexpectedEOF},
		{"truncated seek table", good[:30], io.ErrUnexpectedEOF},
		{"truncated frames", good[:len(good)-100], io.ErrUnexpectedEOF},
		{"password", mod(func(b []byte) []byte { b[4] = 2; return fixHeader(b) }), media.ErrUnsupported},
		{"unknown format", mod(func(b []byte) []byte { b[4] = 7; return fixHeader(b) }), media.ErrUnsupported},
		{"24 channels", mod(func(b []byte) []byte { b[6] = 24; return fixHeader(b) }), media.ErrUnsupported},
		{"32 bits", mod(func(b []byte) []byte { b[8] = 32; return fixHeader(b) }), media.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, forward := range []bool{false, true} {
				err := open(tc.data, forward)
				if err == nil {
					t.Fatalf("forward=%v: no error", forward)
				}
				if tc.want != nil && !errors.Is(err, tc.want) {
					t.Errorf("forward=%v: error %v does not match %v", forward, err, tc.want)
				}
			}
		})
	}
}

func TestPassword(t *testing.T) {
	data := stripAPE(t, readFile(t, "mono-16-1000.tta"))
	data[4] = 2
	fixHeader(data)
	ok, err := tta.Container{}.Probe(t.Context(), bytes.NewReader(data), int64(len(data)))
	if err != nil || !ok {
		t.Fatalf("Probe = %v, %v", ok, err)
	}
	_, err = media.NewReader[int32](t.Context(), bytes.NewReader(data))
	if !errors.Is(err, media.ErrUnsupported) {
		t.Fatalf("error %v", err)
	}
}

func TestProbe(t *testing.T) {
	good := readFile(t, "mono-16-1000.tta")
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"file", good, true},
		{"empty", nil, false},
		{"signature only", good[:4], true},
		{"cut header", good[:20], true},
		{"other format", append([]byte("fLaC"), good[4:]...), false},
		{"header CRC", func() []byte { b := bytes.Clone(good); b[19] ^= 1; return b }(), false},
	} {
		got, err := tta.Container{}.Probe(t.Context(), bytes.NewReader(tc.data), int64(len(tc.data)))
		if err != nil || got != tc.want {
			t.Errorf("%s: Probe = %v, %v, want %v", tc.name, got, err, tc.want)
		}
	}
}

func TestPacketLimitAndDemuxer(t *testing.T) {
	data := readFile(t, "stereo-16-92161.tta")
	in := media.Input{Reader: bytes.NewReader(data), At: bytes.NewReader(data), Size: int64(len(data))}
	d, err := tta.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{PacketLimit: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	var starts []int64
	var last media.Packet
	for {
		p, err := d.ReadPacket()
		if errors.Is(err, media.ErrPacketLimit) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		starts = append(starts, p.PTS)
		last = p
	}
	if len(starts) != 2 || starts[0] != 0 || starts[1] != 46080 || last.Duration != 46080 || !last.Sync {
		t.Errorf("packets %v, last %+v", starts, last)
	}
	// The last frame is short.
	seeker := d.(media.PacketSeeker)
	landed, err := seeker.SeekPacket(0, 92160)
	if err != nil || landed != 92160 {
		t.Fatalf("SeekPacket = %d, %v", landed, err)
	}
	d2, _ := tta.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{})
	defer func() { _ = d2.Close() }()
	if _, err := d2.(media.PacketSeeker).SeekPacket(0, 92160); err != nil {
		t.Fatal(err)
	}
	p, err := d2.ReadPacket()
	if err != nil || p.PTS != 92160 || p.Duration != 1 {
		t.Fatalf("last packet = %+v, %v", p, err)
	}
	if _, err := d2.ReadPacket(); !errors.Is(err, io.EOF) {
		t.Errorf("after the last packet: %v", err)
	}
	if n, ok := d2.(media.StreamLengther).StreamLength(0); !ok || n != 92161 {
		t.Errorf("FrameCount = %d, %v", n, ok)
	}
	// Forward-only input cannot seek.
	d3, err := tta.Container{}.NewDemuxer(t.Context(), media.Input{Reader: bytes.NewReader(data), Size: -1}, media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d3.(media.PacketSeeker).SeekPacket(0, 0); !errors.Is(err, media.ErrSeekRequired) {
		t.Errorf("forward SeekPacket = %v", err)
	}
	if _, err := (tta.Container{}).NewDemuxer(t.Context(), in, media.DemuxOptions{TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
}
