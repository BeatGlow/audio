package main

import (
	"math"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/it"
	"github.com/BeatGlow/audio/media/sequencer/mod"
	"github.com/BeatGlow/audio/media/sequencer/s3m"
	"github.com/BeatGlow/audio/media/sequencer/xm"
	"github.com/BeatGlow/audio/synth"
)

func TestNativeBaselineEffectSequence(t *testing.T) {
	for _, profile := range []string{"mod", "xm", "s3m", "it"} {
		t.Run(profile, func(t *testing.T) {
			trace := createEffectTrace(t, profile)
			frame := func(order, row, tick int) int64 {
				t.Helper()
				pos := sequencer.Position{
					Order: order,
					Row:   row,
					Tick:  tick,
				}
				out, ok := trace.starts[pos]
				if !ok {
					t.Fatalf("did not visit %+v", pos)
				}
				return out
			}
			if frame(0, 1, 0) != 3840 && profile != "mod" {
				t.Error("speed change did not apply to the first row")
			}
			if _, ok := trace.starts[sequencer.Position{Order: 1}]; ok {
				t.Error("order jump played the skipped order")
			}
			entry := frame(2, 2, 0)
			if _, ok := trace.starts[sequencer.Position{
				Order: 2,
				Row:   0,
			}]; ok {
				t.Error("jump did not enter at the pattern break row")
			}
			firstTick := frame(0, 9, 1) - frame(0, 9, 0)
			nextTick := frame(0, 9, 2) - frame(0, 9, 1)
			switch profile {
			case "mod":
				if firstTick != 960 || nextTick != 800 || entry != 41121 {
					t.Errorf("CIA tempo and break: intervals %d, %d, entry at %d", firstTick, nextTick, entry)
				}
			default:
				if firstTick != 800 || nextTick != 800 || entry != 40960 {
					t.Errorf("software tempo and break: intervals %d, %d, entry at %d", firstTick, nextTick, entry)
				}
			}
			for _, row := range []int{8, 9} {
				control := requireControl[synth.Trigger](t, trace, sequencer.Position{Row: row}, true)
				if control.OffsetSourceFrame != 512 {
					t.Errorf("row %d offset = %d, want 512", row, control.OffsetSourceFrame)
				}
			}
			for _, pos := range []sequencer.Position{{Row: 1}, {
				Row:  1,
				Tick: 1,
			}, {
				Row:  2,
				Tick: 1,
			}} {
				requireControl[synth.Trigger](t, trace, pos, false)
			}
			first := requireControl[synth.SetPitch](t, trace, sequencer.Position{
				Row:  1,
				Tick: 1,
			}, true).Pitch.Value
			again := requireControl[synth.SetPitch](t, trace, sequencer.Position{
				Row:  2,
				Tick: 1,
			}, true).Pitch.Value
			if again <= first {
				t.Error("zero-parameter tone portamento failed to continue")
			}
			switch profile {
			case "mod":
				closeEnough(t, first*48000, 3546895.0/418)
				closeEnough(t, again*48000, 3546895.0/388)
			case "xm", "it":
				closeEnough(t, first*48000, 8363*math.Exp2(16.0/768))
				closeEnough(t, again*48000, 8363*math.Exp2(64.0/768))
			case "s3m":
				closeEnough(t, first*48000, 1712.0*8363/1696)
				closeEnough(t, again*48000, 1712.0*8363/1648)
			}
			up := requireControl[synth.SetPitch](t, trace, sequencer.Position{
				Row:  3,
				Tick: 3,
			}, true).Pitch.Value
			if profile == "mod" {
				requireControl[synth.SetPitch](t, trace, sequencer.Position{
					Row:  4,
					Tick: 1,
				}, false)
			} else if recalled := requireControl[synth.SetPitch](t, trace, sequencer.Position{
				Row:  4,
				Tick: 3,
			}, true).Pitch.Value; recalled <= up {
				t.Error("zero-parameter pitch slide did not recall its direction and amount")
			}
			downStart := requireControl[synth.SetPitch](t, trace, sequencer.Position{
				Row:  5,
				Tick: 1,
			}, true).Pitch.Value
			downEnd := requireControl[synth.SetPitch](t, trace, sequencer.Position{
				Row:  5,
				Tick: 3,
			}, true).Pitch.Value
			if downEnd >= downStart {
				t.Error("downward pitch slide failed")
			}
			gain := requireControl[synth.SetGain](t, trace, sequencer.Position{
				Row:  6,
				Tick: 3,
			}, true).Gain
			closeEnough(t, gain, 44.0/64)
			memoryTick := sequencer.Position{Row: 7, Tick: 3}
			if profile == "mod" {
				registers := trace.modRegisters[memoryTick]
				if registers[0].Volume != 44 {
					t.Errorf("A00 changed the ProTracker channel volume to %d, want 44", registers[0].Volume)
				}
			} else {
				memory := requireControl[synth.SetGain](t, trace, memoryTick, true).Gain
				closeEnough(t, memory, 38.0/64)
			}
			level := requireControl[synth.SetGain](t, trace, sequencer.Position{
				Order: 2,
				Row:   2,
			}, true).Gain
			closeEnough(t, level, .5)
			switch profile {
			case "xm":
				// The release holds the sustain value on the command tick,
				// then sends the first decaying channel gain one tick later.
				release := requireControl[synth.SetGain](t, trace, sequencer.Position{Order: 2, Row: 3, Tick: 1}, true)
				closeEnough(t, release.Gain, .375)
			case "s3m":
				requireControl[synth.Cut](t, trace, sequencer.Position{
					Order: 2,
					Row:   3,
				}, true)
			case "it":
				requireControl[synth.Release](t, trace, sequencer.Position{
					Order: 2,
					Row:   3,
				}, true)
				requireControl[synth.Cut](t, trace, sequencer.Position{
					Order: 2,
					Row:   4,
				}, true)
			}
		})
	}
}

func closeEnough(t *testing.T, actual, expected float64) {
	t.Helper()
	if math.Abs(actual-expected) > .000001*max(1, expected) {
		t.Errorf("got %.8f, want %.8f", actual, expected)
	}
}

func requireControl[C synth.Control](t *testing.T, replay *observedReplay, pos sequencer.Position, exists bool) C {
	t.Helper()
	var found C
	var count int
	for _, event := range replay.controls {
		if value, ok := event.control.(C); ok && event.position == pos {
			found = value
			count++
		}
	}
	if exists != (count > 0) {
		t.Fatalf("%+v: found %d controls of type %T, expected presence %t", pos, count, found, exists)
	}
	return found
}

func createEffectTrace(t *testing.T, profile string) *observedReplay {
	t.Helper()
	data := make([]float64, 2048)
	for i := range data {
		data[i] = .3 * math.Sin(2*math.Pi*float64(i)/32)
	}
	clip := audio.Buffer[float64]{data}
	const rate, frames = 48000, 57600
	memoryEffects := [][2]uint8{{3, 4}, {3, 0}, {1, 2}, {1, 0}, {2, 2}, {10, 2}, {10, 0}, {9, 2}, {9, 0}}
	st3Effects := [][2]uint8{{7, 4}, {7, 0}, {6, 2}, {6, 0}, {5, 2}, {4, 2}, {4, 0}, {15, 2}, {15, 0}}
	switch profile {
	case "mod":
		song := &mod.Module{
			SongLength: 3,
			Orders:     [128]uint8{0, 1, 2},
			Patterns:   make([]mod.Pattern, 3),
		}
		song.Samples[0] = mod.Sample{
			Length:     2048,
			Volume:     50,
			LoopStart:  512,
			LoopLength: 1536,
			PCM:        clip,
		}
		p := &song.Patterns[0]
		p[0][0], p[0][1] = mod.Cell{
			Period: 428,
			Sample: 1,
		}, mod.Cell{
			Effect: 15,
			Param:  4,
		}
		for row, fx := range memoryEffects {
			p[row+1][0] = mod.Cell{
				Effect: fx[0],
				Param:  fx[1],
			}
		}
		p[1][0].Param, p[1][0].Period = 10, 381
		for _, row := range []int{8, 9} {
			p[row][0].Period, p[row][0].Sample = 428, 1
		}
		p[9][1], p[10][0], p[10][1] = mod.Cell{
			Effect: 15,
			Param:  150,
		}, mod.Cell{
			Effect: 11,
			Param:  2,
		}, mod.Cell{
			Effect: 13,
			Param:  2,
		}
		song.Patterns[2][2][0] = mod.Cell{
			Effect: 12,
			Param:  32,
		}
		return traceEffectSong(t, song, newSoftwareMOD, rate, frames)
	case "xm":
		song := &xm.Module{
			Orders:   []uint8{0, 1, 2},
			Patterns: make([]xm.Pattern, 3),
			Speed:    6,
			BPM:      125,
			Channels: 2,
			Flags:    1,
		}
		for i := range song.Patterns {
			song.Patterns[i] = make(xm.Pattern, 64)
			for row := range song.Patterns[i] {
				song.Patterns[i][row] = make([]xm.Cell, 2)
			}
		}
		song.Instruments = []xm.Instrument{{
			Volume: xm.Envelope{
				Flags:   3,
				Sustain: 1,
				Points: []xm.EnvelopePoint{{
					Tick:  0,
					Value: 64,
				}, {
					Tick:  2,
					Value: 64,
				}, {
					Tick:  6,
					Value: 0,
				}},
			},
			Samples: []xm.Sample{{
				Length:     2048,
				Volume:     50,
				LoopStart:  512,
				LoopLength: 1536,
				Type:       1,
				Pan:        128,
				PCM:        clip,
			}},
		}}
		p := song.Patterns[0]
		p[0][0], p[0][1] = xm.Cell{
			Note:       49,
			Instrument: 1,
		}, xm.Cell{
			Effect: 15,
			Param:  4,
		}
		for row, fx := range memoryEffects {
			p[row+1][0] = xm.Cell{
				Effect: fx[0],
				Param:  fx[1],
			}
		}
		p[1][0].Note = 51
		for _, row := range []int{8, 9} {
			p[row][0].Note, p[row][0].Instrument = 49, 1
		}
		p[9][1], p[10][0], p[10][1] = xm.Cell{
			Effect: 15,
			Param:  150,
		}, xm.Cell{
			Effect: 11,
			Param:  2,
		}, xm.Cell{
			Effect: 13,
			Param:  2,
		}
		song.Patterns[2][2][0], song.Patterns[2][3][0] = xm.Cell{Volume: 0x30}, xm.Cell{Note: 97}
		return traceEffectSong(t, song, xm.NewReplay[float32], rate, frames)
	case "s3m":
		song := &s3m.Module{
			Orders:       []uint8{0, 254, 1, 2, 255},
			Patterns:     make([]s3m.Pattern, 3),
			Speed:        6,
			BPM:          125,
			GlobalVolume: 64,
			MasterVolume: 128,
			Version:      0x1320,
		}
		song.Samples = []s3m.Sample{{
			Length:    2048,
			Volume:    50,
			LoopStart: 512,
			LoopEnd:   2048,
			Flags:     1,
			C2Speed:   8363,
			PCM:       clip,
		}}
		p := &song.Patterns[0]
		p[0][0] = s3m.Cell{
			HasNote:    true,
			Note:       0x40,
			Instrument: 1,
		}
		p[0][1] = s3mCommand(1, 4)
		for row, fx := range st3Effects {
			p[row+1][0] = s3mCommand(fx[0], fx[1])
		}
		p[1][0].HasNote, p[1][0].Note = true, 0x42
		for _, row := range []int{8, 9} {
			p[row][0].HasNote, p[row][0].Note, p[row][0].Instrument = true, 0x40, 1
		}
		p[9][1], p[10][0], p[10][1] = s3mCommand(20, 150), s3mCommand(2, 3), s3mCommand(3, 2)
		song.Patterns[2][2][0], song.Patterns[2][3][0] = s3m.Cell{
			HasVolume: true,
			Volume:    32,
		}, s3m.Cell{
			HasNote: true,
			Note:    254,
		}
		return traceEffectSong(t, song, s3m.NewReplay[float32], rate, frames)
	case "it":
		song := &it.Module{
			Orders:       []uint8{0, 254, 1, 2, 255},
			Patterns:     make([]it.Pattern, 3),
			Speed:        6,
			BPM:          125,
			GlobalVolume: 128,
			Separation:   128,
			Flags:        1 | 8 | 32,
		}
		for i := range song.Patterns {
			song.Patterns[i] = make(it.Pattern, 64)
		}
		song.ChannelPan[0], song.ChannelVolume[0] = 32, 64
		song.Samples = []it.Sample{{
			Length:       2048,
			Volume:       50,
			GlobalVolume: 64,
			LoopStart:    512,
			LoopEnd:      2048,
			Flags:        17,
			C5Speed:      8363,
			PCM:          clip,
		}}
		p := song.Patterns[0]
		p[0][0], p[0][1] = it.Cell{
			Mask:       3,
			Note:       60,
			Instrument: 1,
		}, itCommand(1, 4)
		for row, fx := range st3Effects {
			p[row+1][0] = itCommand(fx[0], fx[1])
		}
		p[1][0].Mask, p[1][0].Note = 9, 62
		for _, row := range []int{8, 9} {
			p[row][0].Mask, p[row][0].Note, p[row][0].Instrument = 11, 60, 1
		}
		p[9][1], p[10][0], p[10][1] = itCommand(20, 150), itCommand(2, 3), itCommand(3, 2)
		song.Patterns[2][2][0] = it.Cell{
			Mask:   4,
			Volume: 32,
		}
		song.Patterns[2][3][0], song.Patterns[2][4][0] = it.Cell{
			Mask: 1,
			Note: 255,
		}, it.Cell{
			Mask: 1,
			Note: 254,
		}
		return traceEffectSong(t, song, it.NewReplay[float32], rate, frames)
	default:
		t.Fatalf("unknown profile %s", profile)
		return nil
	}
}

func s3mCommand(command, param uint8) s3m.Cell {
	return s3m.Cell{
		HasEffect: true,
		Command:   command,
		Param:     param,
	}
}

func itCommand(command, param uint8) it.Cell {
	return it.Cell{
		Mask:    8,
		Command: command,
		Param:   param,
	}
}

func traceEffectSong[M, O any, R sequencer.Replay](
	t *testing.T, song *M, open func(*M, ...O) (R, sequencer.ReplayConfig[float32], error), rate, frames int,
) *observedReplay {
	t.Helper()
	native, config, err := open(song)
	if err != nil {
		t.Fatal(err)
	}
	return observeReplay(t, native, config, rate, frames)
}

func TestProTrackerOffsetLatchesFirstPassBeforeUpdatingSamplePointer(t *testing.T) {
	song := &mod.Module{
		SongLength: 1,
		Patterns:   make([]mod.Pattern, 1),
	}
	pcm := make([]float64, 2048)
	for i := 512; i < 1024; i++ {
		pcm[i] = -.25
	}
	for i := 1024; i < len(pcm); i++ {
		pcm[i] = .25
	}
	song.Samples[0] = mod.Sample{
		Length:     2048,
		Volume:     50,
		LoopStart:  512,
		LoopLength: 1536,
		PCM:        audio.Buffer[float64]{pcm},
	}
	pattern := &song.Patterns[0]
	pattern[0][0] = mod.Cell{
		Sample: 1,
		Period: 428,
		Effect: 9,
		Param:  2,
	}
	pattern[1][0] = mod.Cell{Period: 428}
	pattern[2][0] = mod.Cell{
		Period: 428,
		Effect: 9,
		Param:  15,
	}
	pattern[3][0] = mod.Cell{
		Sample: 1,
		Effect: 9,
		Param:  1,
	}
	pattern[4][0] = mod.Cell{Period: 428}
	trace := traceEffectSong(t, song, newSoftwareMOD, 48000, 48000)
	for _, tc := range []struct {
		row    int
		offset int64
	}{{
		0,
		512,
	}, {
		1,
		1024,
	}, {
		2,
		1024,
	}, {
		4,
		256,
	}} {
		control := requireControl[synth.Trigger](t, trace, sequencer.Position{Row: tc.row}, true)
		if control.OffsetSourceFrame != tc.offset {
			t.Errorf("row %d source offset %d, want %d", tc.row, control.OffsetSourceFrame, tc.offset)
		}
	}
	requireControl[synth.Trigger](t, trace, sequencer.Position{Row: 3}, false)
	const rate = 48000
	replay, config, err := newSoftwareMOD(song)
	if err != nil {
		t.Fatal(err)
	}
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz:   rate,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	if err := player.SeekFrame(trace.starts[sequencer.Position{Row: 2}]); err != nil {
		t.Fatal(err)
	}
	pcmOut := audio.Buffer[float32]{make([]float32, 32), make([]float32, 32)}
	if n, err := player.ReadFrames(pcmOut); err != nil || n != 32 {
		t.Fatalf("read %d frames of the out-of-range offset: %v", n, err)
	}
	// The initial pointer plays one positive PCM word, then Paula reloads
	// into the negative portion of the loop. A full initial range would
	// keep playing positive samples.
	if initial, afterReload := pcmOut[0][0], pcmOut[0][20]; initial < .1 || afterReload > -.1 {
		t.Errorf("out-of-range offset rendered %g before reload and %g after, want opposite polarities", initial, afterReload)
	}
}
