package scan

import (
	"context"
	"errors"
	"testing"
	"time"
)

const frame = 19656 // one PAL frame in cycles

// funcStepper plays a script: f returns the writes of slice n.
type funcStepper struct {
	n int
	f func(n int) []Write
}

func (s *funcStepper) Step(dst []Write) ([]Write, uint64, error) {
	dst = append(dst, s.f(s.n)...)
	s.n++
	return dst, frame, nil
}

func secs(n int) int { return n * 985248 / frame }

// note starts voice 0 with a fast attack and a sustain of 15.
func note(cycle uint32) []Write {
	return []Write{
		{Cycle: cycle, Reg: 0x18, Val: 0x0f},
		{Cycle: cycle, Reg: 0x05, Val: 0x00},
		{Cycle: cycle, Reg: 0x06, Val: 0xf0},
		{Cycle: cycle, Reg: 0x01, Val: 0x20},
		{Cycle: cycle, Reg: 0x04, Val: 0x11},
	}
}

func release() []Write { return []Write{{Reg: 0x04, Val: 0x10}} }

// noise is a frame whose writes differ for every n.
func noise(n int) []Write {
	x := uint32(n)*2654435761 + 12345
	return []Write{
		{Reg: 0x00, Val: byte(x >> 8)},
		{Cycle: 100, Reg: 0x01, Val: byte(x >> 16)},
		{Cycle: 200, Reg: 0x02, Val: byte(x >> 24)},
	}
}

func near(t *testing.T, name string, got, want, tol time.Duration) {
	t.Helper()
	if d := got - want; d < -tol || d > tol {
		t.Errorf("%s = %s, want %s +- %s", name, got, want, tol)
	}
}

func TestSilenceEndsTune(t *testing.T) {
	st := &funcStepper{f: func(n int) []Write {
		switch n {
		case 0:
			return note(0)
		case secs(3):
			return release()
		}
		return nil
	}}
	res := Scan(context.Background(), st, Config{})
	if res.Kind != Silence {
		t.Fatalf("kind = %s, want silence (%+v)", res.Kind, res)
	}
	// The release of a sustain-15 envelope with R=0 takes about 6 ms.
	near(t, "length", res.Length, 3*time.Second, 100*time.Millisecond)
	near(t, "scanned", res.Scanned, 8*time.Second, 200*time.Millisecond)
}

func TestSilentIntroIsNotTheEnd(t *testing.T) {
	st := &funcStepper{f: func(n int) []Write {
		switch n {
		case secs(7):
			return note(0)
		case secs(9):
			return release()
		}
		return nil
	}}
	res := Scan(context.Background(), st, Config{})
	if res.Kind != Silence {
		t.Fatalf("kind = %s, want silence", res.Kind)
	}
	near(t, "length", res.Length, 9*time.Second, 100*time.Millisecond)
}

func TestVolumeZeroIsSilence(t *testing.T) {
	// The envelope still sustains, but the master volume is 0.
	st := &funcStepper{f: func(n int) []Write {
		switch n {
		case 0:
			return note(0)
		case secs(4):
			return []Write{{Reg: 0x18, Val: 0x00}}
		}
		return nil
	}}
	res := Scan(context.Background(), st, Config{})
	if res.Kind != Silence {
		t.Fatalf("kind = %s, want silence", res.Kind)
	}
	near(t, "length", res.Length, 4*time.Second, 100*time.Millisecond)
}

func TestShortSilenceDoesNotEnd(t *testing.T) {
	// A 4 s rest is shorter than the 5 s rule. The tune then loops, so the
	// result is a loop rather than silence.
	st := &funcStepper{f: func(n int) []Write {
		i := n % secs(10)
		switch {
		case i == 0 || i == secs(6):
			return note(0)
		case i == secs(2):
			return release()
		case i > secs(2) && i < secs(6):
			return nil
		}
		return noise(i)
	}}
	res := Scan(context.Background(), st, Config{})
	if res.Kind != Loop {
		t.Fatalf("kind = %s, want loop (%+v)", res.Kind, res)
	}
}

func TestExactLoop(t *testing.T) {
	const intro, period = 37, 160
	st := &funcStepper{f: func(n int) []Write {
		if n < intro {
			return noise(1000000 + n)
		}
		return noise((n - intro) % period)
	}}
	res := Scan(context.Background(), st, Config{})
	if res.Kind != Loop {
		t.Fatalf("kind = %s, want loop (%+v)", res.Kind, res)
	}
	near(t, "intro", res.Intro, intro*frameDuration, time.Millisecond)
	near(t, "period", res.Period, period*frameDuration, time.Millisecond)
	if res.Length != res.Period {
		t.Errorf("length %s, want the period alone %s", res.Length, res.Period)
	}
	// The repeated span must reach the 20 s minimum, counted from the loop start.
	near(t, "scanned", res.Scanned, res.Intro+DefaultMinSpan, 2*frameDuration)
}

// frameDuration is the exact duration the scanner computes for one slice.
const frameDuration = time.Duration(frame * uint64(time.Second) / 985248)

func TestShortPatternIsNotALoop(t *testing.T) {
	// A 4 s pattern played for 12 s, then music that never repeats: the
	// repeat is shorter than the minimum span.
	st := &funcStepper{f: func(n int) []Write {
		if n < secs(12) {
			return noise(n % secs(4))
		}
		return noise(5000000 + n)
	}}
	res := Scan(context.Background(), st, Config{Limit: 3 * time.Minute})
	if res.Kind != Unknown || res.Err != nil {
		t.Fatalf("got %+v, want unknown", res)
	}
	near(t, "scanned", res.Scanned, 3*time.Minute, time.Second)
}

func TestStuckPlayerIsNotALoop(t *testing.T) {
	st := &funcStepper{f: func(n int) []Write {
		if n == 0 {
			return note(0)
		}
		return []Write{{Reg: 0x16, Val: 0x40}}
	}}
	res := Scan(context.Background(), st, Config{Limit: time.Minute})
	if res.Kind != Unknown {
		t.Fatalf("got %+v, want unknown", res)
	}
}

func TestNoLoopRunsToTheLimit(t *testing.T) {
	st := &funcStepper{f: func(n int) []Write {
		if n == 0 {
			return note(0)
		}
		return noise(n)
	}}
	res := Scan(context.Background(), st, Config{Limit: 2 * time.Minute})
	if res.Kind != Unknown || res.Err != nil || res.Length != 0 {
		t.Fatalf("got %+v, want unknown", res)
	}
	near(t, "scanned", res.Scanned, 2*time.Minute, time.Second)
}

func TestStepperError(t *testing.T) {
	boom := errors.New("boom")
	st := stepFunc(func(dst []Write) ([]Write, uint64, error) { return dst, 0, boom })
	res := Scan(context.Background(), st, Config{})
	if !errors.Is(res.Err, boom) || res.Kind != Unknown {
		t.Fatalf("got %+v, want the stepper error", res)
	}
}

type stepFunc func(dst []Write) ([]Write, uint64, error)

func (f stepFunc) Step(dst []Write) ([]Write, uint64, error) { return f(dst) }

func TestStartDoesNotBlockAndCancels(t *testing.T) {
	var n int
	st := stepFunc(func(dst []Write) ([]Write, uint64, error) {
		n++
		time.Sleep(200 * time.Microsecond)
		return append(dst, noise(n)...), frame, nil
	})
	began := time.Now()
	h := Start(context.Background(), st, Config{})
	if d := time.Since(began); d > 50*time.Millisecond {
		t.Fatalf("Start took %s", d)
	}
	select {
	case <-h.Done():
		t.Fatal("scan finished at once")
	default:
	}
	for h.Progress() == 0 {
		time.Sleep(time.Millisecond)
	}
	h.Cancel()
	select {
	case <-h.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("scan did not stop after Cancel")
	}
	res := h.Result()
	if !errors.Is(res.Err, context.Canceled) || res.Kind != Unknown {
		t.Fatalf("got %+v, want context.Canceled", res)
	}
	if res.Scanned == 0 || res.Scanned >= DefaultLimit {
		t.Errorf("scanned %s", res.Scanned)
	}
}

func TestStartContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	st := &funcStepper{f: noise}
	h := Start(ctx, st, Config{Limit: time.Hour})
	cancel()
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("scan did not stop with its context")
	}
	if !errors.Is(h.Result().Err, context.Canceled) {
		t.Fatalf("got %+v", h.Result())
	}
}

func TestStartDeliversResult(t *testing.T) {
	st := &funcStepper{f: func(n int) []Write {
		if n == 0 {
			return note(0)
		}
		if n == secs(1) {
			return release()
		}
		return nil
	}}
	h := Start(context.Background(), st, Config{})
	select {
	case <-h.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("no result")
	}
	if r := h.Result(); r.Kind != Silence {
		t.Fatalf("got %+v", r)
	}
	if h.Progress() <= 0 {
		t.Error("no progress reported")
	}
}
