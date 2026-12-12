package driver

import (
	"errors"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
)

// These tests cover the bookkeeping the driver adds on top of a backend's
// transport methods. The backends test the device behaviour itself.

// blockingSink holds a write until release closes, then fails it like a
// backend whose frames were dropped.
type blockingSink struct {
	format  audio.Format
	entered chan struct{}
	release chan struct{}
}

var errBackendDropped = errors.New("fake: dropped")

func (s *blockingSink) PCMFormat() audio.Format { return s.format }

func (s *blockingSink) WriteFrames(audio.Buffer[int16]) (int, error) {
	close(s.entered)
	<-s.release
	return 0, errBackendDropped
}

func TestTransport_FailsBeforeConfigure(t *testing.T) {
	_, p := newFake(t, audio.StereoLayout, MixAuto)
	for name, call := range map[string]func() error{"Pause": p.Pause, "Resume": p.Resume, "Drop": p.Drop} {
		if err := call(); !errors.Is(err, audio.ErrFormat) {
			t.Errorf("%s before Configure = %v, want audio.ErrFormat", name, err)
		}
	}
	if frames, delay, err := p.Position(); frames != 0 || delay != 0 || err != nil {
		t.Errorf("Position before Configure = %d, %v, %v; want 0, 0, nil", frames, delay, err)
	}
}

func TestTransport_PauseAndResumeAreIdempotent(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	if _, err := p.Configure(stereo(48000, s16)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := p.Pause(); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := p.Resume(); err != nil {
			t.Fatal(err)
		}
	}
	if s := b.last(); s.pauses != 1 || s.resumes != 1 {
		t.Fatalf("backend saw %d pauses and %d resumes, want 1 each", s.pauses, s.resumes)
	}
}

func TestTransport_DropEndsPauseAndAllowsFormatChange(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	_, sink, err := Connect(p, rawSource[int16](t, stereo(48000, s16)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sink.WriteFrames(audio.Buffer[int16]{{1}, {2}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Configure(stereo(44100, s16)); err == nil {
		t.Fatal("Configure changed the format with frames queued")
	}
	if err := p.Pause(); err != nil {
		t.Fatal(err)
	}
	if err := p.Drop(); err != nil {
		t.Fatal(err)
	}
	// Drop ended the pause, so Resume has nothing to do.
	if err := p.Resume(); err != nil {
		t.Fatal(err)
	}
	if s := b.last(); s.drops != 1 || s.resumes != 0 {
		t.Fatalf("backend saw %d drops and %d resumes, want 1 and 0", s.drops, s.resumes)
	}
	if _, err := p.Configure(stereo(44100, s16)); err != nil {
		t.Fatalf("Configure after Drop: %v", err)
	}
}

func TestTransport_DropTurnsABlockedWriteIntoErrDropped(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	format := stereo(48000, s16)
	if _, err := p.Configure(format); err != nil {
		t.Fatal(err)
	}
	blocking := &blockingSink{format: format, entered: make(chan struct{}), release: make(chan struct{})}
	b.last().sink = blocking
	b.last().onDrop = func() { close(blocking.release) }
	_, sink, err := Connect(p, rawSource[int16](t, format))
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := sink.WriteFrames(audio.Buffer[int16]{{1}, {2}})
		result <- err
	}()
	<-blocking.entered
	if err := p.Drop(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, ErrDropped) || !errors.Is(err, errBackendDropped) {
			t.Fatalf("blocked write returned %v, want ErrDropped wrapping the backend error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked write did not return after Drop")
	}
}

func TestTransport_WriteErrorWithoutDropIsUnchanged(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	format := stereo(48000, s16)
	if _, err := p.Configure(format); err != nil {
		t.Fatal(err)
	}
	blocking := &blockingSink{format: format, entered: make(chan struct{}), release: make(chan struct{})}
	close(blocking.release)
	b.last().sink = blocking
	_, sink, err := Connect(p, rawSource[int16](t, format))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sink.WriteFrames(audio.Buffer[int16]{{1}, {2}}); errors.Is(err, ErrDropped) || !errors.Is(err, errBackendDropped) {
		t.Fatalf("write returned %v, want the backend error alone", err)
	}
}

func TestTransport_PositionIsMonotonicUntilDrop(t *testing.T) {
	b, p := newFake(t, audio.StereoLayout, MixAuto)
	if _, err := p.Configure(stereo(48000, s16)); err != nil {
		t.Fatal(err)
	}
	s := b.last()
	s.frames, s.delay = 480, 10*time.Millisecond
	if frames, delay, err := p.Position(); frames != 480 || delay != 10*time.Millisecond || err != nil {
		t.Fatalf("Position = %d, %v, %v; want 480, 10ms, nil", frames, delay, err)
	}
	s.frames = 470
	if frames, _, _ := p.Position(); frames != 480 {
		t.Fatalf("Position went back to %d, want it held at 480", frames)
	}
	if err := p.Drop(); err != nil {
		t.Fatal(err)
	}
	s.frames = 12
	if frames, _, _ := p.Position(); frames != 12 {
		t.Fatalf("Position after Drop = %d, want 12", frames)
	}
}
