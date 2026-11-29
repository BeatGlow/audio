package cdda

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
)

type testCD struct {
	toc []byte
}

func (*testCD) Read([]byte) (int, error) { return 0, io.EOF }

func (*testCD) readSectors(dst []byte, sector int64) error {
	if sector < 0 || sector+int64(len(dst)/2352) > 4 {
		return fmt.Errorf("drive rejected a read into the data session")
	}
	for offset := 0; offset < len(dst); offset += 4 {
		value := uint16(10 + sector + int64(offset/2352))
		binary.LittleEndian.PutUint16(dst[offset:], value)
	}
	return nil
}

func TestDecodeEnhancedCDStopsAtAudioSessionLeadOut(t *testing.T) {
	// MMC full TOC with two audio tracks in session 1 and data in session 2.
	// Track 1 starts at LBA 1, so sector 0 is hidden pregap audio.
	disc := &testCD{toc: []byte{
		0, 57, 1, 2,
		1, 0x10, 0, 1, 0, 0, 0, 0, 0, 2, 1,
		1, 0x10, 0, 2, 0, 0, 0, 0, 0, 2, 3,
		1, 0x10, 0, 0xa2, 0, 0, 0, 0, 0, 2, 4,
		2, 0x14, 0, 3, 0, 0, 0, 0, 2, 32, 0,
		2, 0x14, 0, 0xa2, 0, 0, 0, 0, 2, 34, 0,
	}}
	audio.RegisterInputFormat("test optical device",
		func(input io.Reader) bool { _, ok := input.(*testCD); return ok },
		func(ctx context.Context, input io.Reader, config audio.DecodeConfig) (audio.DecodeBackend, error) {
			device := input.(*testCD)
			return openTOC(ctx, device.toc, device.readSectors, config)
		})
	for _, test := range []struct {
		name    string
		options []audio.DecodeOption
		sectors []int16
	}{
		{name: "all recorded audio", sectors: []int16{10, 11, 12, 13}},
		{name: "hidden audio", options: []audio.DecodeOption{audio.WithTrack(0)}, sectors: []int16{10}},
		{name: "last audio track", options: []audio.DecodeOption{audio.WithTrack(2)}, sectors: []int16{13}},
	} {
		t.Run(test.name, func(t *testing.T) {
			decoder, err := audio.NewDecoder[int16](t.Context(), disc, test.options...)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if count := decoder.Metadata().TrackCount(); count != 2 {
				t.Fatalf("disc audio track count = %d, want 2", count)
			}
			wantFrames := len(test.sectors) * 588
			pcm := audio.Buffer[int16]{make([]int16, wantFrames+1), make([]int16, wantFrames+1)}
			if n, err := decoder.ReadFrames(pcm); n != wantFrames || !errors.Is(err, io.EOF) {
				t.Fatalf("read frames = (%d, %v), want (%d, EOF)", n, err, wantFrames)
			}
			for i, sample := range test.sectors {
				if got := pcm[0][i*588]; got != sample {
					t.Fatalf("first frame of sector %d = %d, want %d", i, got, sample)
				}
			}
		})
	}
}
