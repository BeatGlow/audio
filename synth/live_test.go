package synth_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// liveClock is a settable wall clock.
type liveClock struct{ now time.Time }

func (c *liveClock) Now() time.Time { return c.now }
func (c *liveClock) at(d time.Duration) time.Time {
	return c.base().Add(d)
}
func (c *liveClock) base() time.Time { return time.Unix(1_700_000_000, 0) }

func newLive(t testing.TB, latency time.Duration) (*synth.Live[float32], *liveClock) {
	t.Helper()
	clock := &liveClock{}
	clock.now = clock.base()
	live, err := synth.NewLive(newFloatSynth(t), latency)
	if err != nil {
		t.Fatal(err)
	}
	live.Now = clock.Now
	return live, clock
}

func readLive(t testing.TB, live *synth.Live[float32], frames int) audio.Buffer[float32] {
	t.Helper()
	buf := audio.NewBuffer[float32](2, frames)
	if n, err := live.ReadFrames(buf); err != nil || n != frames {
		t.Fatalf("ReadFrames = %d, %v", n, err)
	}
	return buf
}

func sameBuffers(t testing.TB, got, want audio.Buffer[float32]) {
	t.Helper()
	for ch := range want {
		for i := range want[ch] {
			if got[ch][i] != want[ch][i] {
				t.Fatalf("channel %d differs at frame %d: %g, want %g", ch, i, got[ch][i], want[ch][i])
			}
		}
	}
}

type scheduled struct {
	frame int64
	m     midi.Message
}

// expect renders what a synth that got the messages at fixed frames plays.
func expect(t testing.TB, frames int, events ...scheduled) audio.Buffer[float32] {
	t.Helper()
	s := newFloatSynth(t)
	for _, e := range events {
		schedule(t, s, e.frame, e.m)
	}
	return render(t, s, frames)
}

// A message sounds one latency after it arrived, counted from the wall clock
// at the first read.
func TestLiveSoundsOneLatencyAfterArrival(t *testing.T) {
	live, clock := newLive(t, 10*time.Millisecond)
	got := readLive(t, live, 4800) // 100 ms of silence anchors the clock.
	if peakOf(got, 0, 4800) != 0 {
		t.Fatal("idle synth is not silent")
	}
	if err := live.Message(clock.at(150*time.Millisecond), on(0, 60, 100)); err != nil {
		t.Fatal(err)
	}
	got = readLive(t, live, 9600)

	// 150 ms is frame 7200 and 10 ms of latency adds 480 frames.
	want := expect(t, 4800+9600, scheduled{7680, on(0, 60, 100)})
	if peakOf(want, 7680, 7681+2000) == 0 {
		t.Fatal("reference is silent")
	}
	for ch := range want {
		for i := range got[ch] {
			if got[ch][i] != want[ch][4800+i] {
				t.Fatalf("channel %d differs at frame %d", ch, 4800+i)
			}
		}
	}
	if peakOf(got, 0, 7680-4800) != 0 {
		t.Fatal("note sounds before its latency target")
	}
}

// Zero latency still lets a message sound in the block being rendered.
func TestLiveSoundsInsideBlock(t *testing.T) {
	live, clock := newLive(t, 0)
	readLive(t, live, 480)
	if err := live.Message(clock.at(20*time.Millisecond), on(0, 60, 100)); err != nil {
		t.Fatal(err)
	}
	got := readLive(t, live, 4800)
	want := expect(t, 480+4800, scheduled{960, on(0, 60, 100)})
	for ch := range want {
		for i := range got[ch] {
			if got[ch][i] != want[ch][480+i] {
				t.Fatalf("channel %d differs at frame %d", ch, 480+i)
			}
		}
	}
}

// A message that arrived before the current block plays at the start of the
// next block, and messages clamped together keep their order.
func TestLiveLateMessagesPlayInNextBlockInOrder(t *testing.T) {
	live, clock := newLive(t, 10*time.Millisecond)
	readLive(t, live, 4800)
	// Both map to about frame 900, which was rendered already.
	for _, m := range []midi.Message{program(0, 40), on(0, 60, 100)} {
		if err := live.Message(clock.at(8*time.Millisecond), m); err != nil {
			t.Fatal(err)
		}
	}
	got := readLive(t, live, 4800)
	want := expect(t, 9600, scheduled{4800, program(0, 40)}, scheduled{4800, on(0, 60, 100)})
	for ch := range want {
		for i := range got[ch] {
			if got[ch][i] != want[ch][4800+i] {
				t.Fatalf("channel %d differs at frame %d", ch, 4800+i)
			}
		}
	}
	if peakOf(got, 0, 100) == 0 {
		t.Fatal("late note is silent in the next block")
	}
}

// Messages queued out of arrival order from several goroutines play in
// arrival order.
func TestLiveOrdersByArrival(t *testing.T) {
	live, clock := newLive(t, 10*time.Millisecond)
	readLive(t, live, 480)
	// The note off is queued first but arrived after the note on.
	if err := live.Message(clock.at(200*time.Millisecond), off(0, 60)); err != nil {
		t.Fatal(err)
	}
	if err := live.Message(clock.at(100*time.Millisecond), on(0, 60, 100)); err != nil {
		t.Fatal(err)
	}
	got := readLive(t, live, 48000)
	want := expect(t, 480+48000, scheduled{5280, on(0, 60, 100)}, scheduled{10080, off(0, 60)})
	for ch := range want {
		for i := range got[ch] {
			if got[ch][i] != want[ch][480+i] {
				t.Fatalf("channel %d differs at frame %d", ch, 480+i)
			}
		}
	}
	// Played in the queued order, the note off would come first and the
	// note would never be keyed off.
	if peakOf(got, 5280-480, 5280-480+2000) == 0 {
		t.Fatal("note is silent")
	}
}

// After a stall the wall clock is far ahead of the output, so the mapping
// restarts and the message sounds one latency after the render position.
func TestLiveResyncsAfterStall(t *testing.T) {
	live, clock := newLive(t, 10*time.Millisecond)
	readLive(t, live, 4800)
	if err := live.Message(clock.at(10*time.Second), on(0, 60, 100)); err != nil {
		t.Fatal(err)
	}
	got := readLive(t, live, 4800)
	want := expect(t, 9600, scheduled{4800 + 480, on(0, 60, 100)})
	for ch := range want {
		for i := range got[ch] {
			if got[ch][i] != want[ch][4800+i] {
				t.Fatalf("channel %d differs at frame %d", ch, 4800+i)
			}
		}
	}
	// The next message keeps the new mapping.
	if err := live.Message(clock.at(10*time.Second+100*time.Millisecond), off(0, 60)); err != nil {
		t.Fatal(err)
	}
	readLive(t, live, 9600)
	if got := readLive(t, live, 30*48000); peakOf(got, 29*48000, 30*48000) > 1e-4 {
		t.Fatal("note did not release")
	}
}

func TestLiveMessageValidation(t *testing.T) {
	live, clock := newLive(t, 0)
	at := clock.at(0)
	if err := live.Message(at, midi.Message{Status: midi.NoteOn, Data1: 200}); err == nil {
		t.Error("data byte above 127 was accepted")
	}
	if err := live.Message(at, midi.Message{Status: midi.RealtimeClock}); err != nil {
		t.Errorf("realtime message: %v", err)
	}
	if err := live.Message(at, midi.Message{Status: midi.SongSelect, Data1: 1}); err != nil {
		t.Errorf("system common message: %v", err)
	}
	if err := live.SysEx(at, []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01}); err == nil {
		t.Error("unterminated system exclusive message was accepted")
	}
	// None of these changed the sound.
	if peakOf(readLive(t, live, 4800), 0, 4800) != 0 {
		t.Fatal("ignored messages made sound")
	}
}

func TestLiveFeedReaderEvents(t *testing.T) {
	live, clock := newLive(t, 0)
	readLive(t, live, 480)
	at := clock.at(10 * time.Millisecond)
	for _, e := range []midi.Arrival{
		{Time: at, Input: midi.Input{Err: midi.ErrSysExTooLong}},
		{Time: at, Input: midi.Input{Message: on(0, 60, 100)}},
	} {
		if err := live.Feed(e); err != nil {
			t.Fatal(err)
		}
	}
	if peakOf(readLive(t, live, 4800), 0, 4800) == 0 {
		t.Fatal("fed note is silent")
	}
	// A GM system on 50 ms later resets the channels like a scheduled one.
	if err := live.Feed(midi.Arrival{Time: at.Add(50 * time.Millisecond), Input: midi.Input{SysEx: gmOn}}); err != nil {
		t.Fatal(err)
	}
	got := readLive(t, live, 4800)
	ref := newFloatSynth(t)
	schedule(t, ref, 480, on(0, 60, 100))
	render(t, ref, 480+4800)
	if err := ref.ScheduleSysEx(480+4800, gmOn); err != nil {
		t.Fatal(err)
	}
	sameBuffers(t, got, render(t, ref, 4800))
}

var gmOn = []byte{0xF0, 0x7E, 0x7F, 0x09, 0x01, 0xF7}

func TestLiveQueueOverflowAndReset(t *testing.T) {
	live, clock := newLive(t, 0)
	var full error
	for i := 0; i < 5000 && full == nil; i++ {
		full = live.Message(clock.at(0), on(0, 60, 100))
	}
	if !errors.Is(full, synth.ErrLiveOverflow) {
		t.Fatalf("a full queue returned %v", full)
	}
	readLive(t, live, 480) // Drains the queue.
	if err := live.Message(clock.at(0), off(0, 60)); err != nil {
		t.Fatalf("queue still full after a read: %v", err)
	}
	live.Reset()
	if peakOf(readLive(t, live, 4800), 0, 4800) != 0 {
		t.Fatal("reset left sound or queued messages")
	}
}

func TestNewLiveValidation(t *testing.T) {
	if _, err := synth.NewLive[float32](nil, 0); err == nil {
		t.Error("nil synth was accepted")
	}
	if _, err := synth.NewLive(newFloatSynth(t), -time.Millisecond); err == nil {
		t.Error("negative latency was accepted")
	}
}

// One goroutine sends messages while another renders, on the real clock.
// Run with -race.
func TestLiveConcurrentInputAndRender(t *testing.T) {
	live, err := synth.NewLive(newFloatSynth(t), 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				key := uint8(48 + g*12 + i%12)
				if err := live.Message(time.Now(), on(uint8(g), key, 90)); err != nil {
					t.Error(err)
					return
				}
				if err := live.Message(time.Now(), off(uint8(g), key)); err != nil {
					t.Error(err)
					return
				}
				time.Sleep(50 * time.Microsecond)
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	var heard bool
	for rendering := true; rendering; {
		select {
		case <-done:
			rendering = false
		default:
		}
		buf := readLive(t, live, 256)
		heard = heard || peakOf(buf, 0, 256) > 0
	}
	if !heard {
		t.Fatal("no message made sound")
	}
}

// After a stall the queued events keep their spacing: the earliest one
// restarts the mapping and the rest are placed relative to it.
func TestLiveBurstAfterStallKeepsSpacing(t *testing.T) {
	live, clock := newLive(t, 10*time.Millisecond)
	readLive(t, live, 4800)
	stall := 1500 * time.Millisecond
	for i, d := range []time.Duration{0, 500 * time.Millisecond, 1400 * time.Millisecond} {
		if err := live.Message(clock.at(stall+d), on(0, uint8(60+i*4), 100)); err != nil {
			t.Fatal(err)
		}
	}
	got := readLive(t, live, 4800+2*48000)
	// The first lands one latency after the render position.
	want := expect(t, 4800+4800+2*48000,
		scheduled{4800 + 480, on(0, 60, 100)},
		scheduled{4800 + 480 + 24000, on(0, 64, 100)},
		scheduled{4800 + 480 + 67200, on(0, 68, 100)})
	for ch := range got {
		for i := range got[ch] {
			if got[ch][i] != want[ch][4800+i] {
				t.Fatalf("channel %d differs at frame %d", ch, 4800+i)
			}
		}
	}
}

func TestLiveBoundsQueuedSysExBytes(t *testing.T) {
	live, clock := newLive(t, 0)
	sx := append(append([]byte{0xF0}, make([]byte, 4094)...), 0xF7)
	var full error
	for i := 0; i < 100 && full == nil; i++ {
		full = live.SysEx(clock.at(0), sx)
	}
	if !errors.Is(full, synth.ErrLiveOverflow) {
		t.Fatalf("queued system exclusive bytes are unbounded: %v", full)
	}
	readLive(t, live, 480)
	if err := live.SysEx(clock.at(0), sx); err != nil {
		t.Fatalf("queue still full after a read: %v", err)
	}
}
