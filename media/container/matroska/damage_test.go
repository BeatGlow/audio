package matroska_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/matroska"
)

// TestDamagedFiles opens and reads fixtures with bytes changed and cut. It
// must neither panic nor hang, whatever it returns.
func TestDamagedFiles(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(filepath.Base(name), func(t *testing.T) {
			orig := readFile(t, name)
			r := rng(len(orig))
			for i := range 60 {
				b := bytes.Clone(orig)
				if i%3 == 0 {
					b = b[:int(r.next()%uint64(len(b)))]
				} else {
					for range 1 + int(r.next()%4) {
						b[int(r.next()%uint64(min(len(b), 3000)))] = byte(r.next())
					}
				}
				for _, in := range []media.Input{input(b), forwardInput(b)} {
					d, err := matroska.Container{}.NewDemuxer(context.Background(), in, media.DemuxOptions{PacketLimit: 100000})
					if err != nil {
						continue
					}
					for range 100000 {
						if _, err := d.ReadPacket(); err != nil {
							break
						}
					}
					if s, ok := d.(media.PacketSeeker); ok && len(d.Streams()) > 0 {
						_, _ = s.SeekPacket(0, 5000)
					}
					_ = d.Close()
				}
			}
		})
	}
}

type rng uint64

func (r *rng) next() uint64 {
	*r = *r*6364136223846793005 + 1442695040888963407
	return uint64(*r >> 11)
}

func TestCancellation(t *testing.T) {
	file := seekFile(true)
	ctx, cancel := context.WithCancel(context.Background())
	d, err := matroska.Container{}.NewDemuxer(ctx, input(file), media.DemuxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := d.ReadPacket(); !errors.Is(err, context.Canceled) {
		t.Errorf("after cancel: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := matroska.Container{}.NewDemuxer(ctx, input(file), media.DemuxOptions{})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("open with a canceled context: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("open hangs")
	}
	if _, err := (matroska.Container{}).NewDemuxer(nil, input(file), media.DemuxOptions{}); err == nil { //nolint:staticcheck
		t.Error("nil context accepted")
	}
	if _, err := (matroska.Container{}).NewDemuxer(context.Background(), input(file), media.DemuxOptions{Track: 1, TrackSelected: true}); !errors.Is(err, media.ErrTrackSelectionUnsupported) {
		t.Errorf("track selection: %v", err)
	}
}
