package mtm_test

import (
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mtm"
)

func TestReplaySpeedAndTempoCommandOrdering(t *testing.T) {
	m := &mtm.Module{
		Channels: 2,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1, 2}},
		Tracks: []mtm.Track{
			{{
				Effect: 15,
				Param:  3,
			}, {
				Effect: 15,
				Param:  150,
			}, {
				Effect: 15,
				Param:  3,
			}, {
				Effect: 15,
				Param:  150,
			}},
			{2: {
				Effect: 15,
				Param:  150,
			}, 3: {
				Effect: 15,
				Param:  3,
			}, 5: {Effect: 13}},
		},
	}
	for _, tc := range []struct {
		name   string
		timing mtm.Profile
		rows   []int64
	}{
		{
			"Renaissance retains two old timer intervals at a command",
			mtm.RenaissanceGUS,
			[]int64{0, 3317, 7987, 12902, 16097, 19046},
		},
		{
			"OpenMPT retains both values on the command row",
			mtm.OpenMPT,
			[]int64{0, 2880, 5280, 7680, 10080, 12480},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, readSize := range []int{113, 1024} {
				r, cfg, err := mtm.NewReplay[float32](m, mtm.WithProfile(tc.timing))
				if err != nil {
					t.Fatal(err)
				}
				trace := &rowTrace{Replay: r}
				player, err := sequencer.NewReplayPlayer(audio.Format{
					RateHz: 48000,
					Layout: audio.Layout{
						audio.FrontLeft,
						audio.FrontRight,
					},
					Encoding: audio.Encoding{
						Kind: audio.FloatPCM,
						Bits: 32,
					},
				}, trace, cfg)
				if err != nil {
					t.Fatal(err)
				}
				block := audio.Buffer[float32]{make([]float32, readSize), make([]float32, readSize)}
				for frames := 0; ; {
					n, err := player.ReadFrames(block)
					if errors.Is(err, io.EOF) {
						break
					}
					frames += n
					if err != nil || n == 0 || frames > 50000 {
						t.Fatalf("read size %d stopped at frame %d with %v", readSize, frames, err)
					}
				}
				if !slices.Equal(trace.frames, tc.rows) {
					t.Fatalf("row frames at read size %d = %v, want %v", readSize, trace.frames, tc.rows)
				}
			}
		})
	}
}

type rowTrace struct {
	sequencer.Replay
	frames []int64
}

func (t *rowTrace) StepTick(ctx *sequencer.TickContext) error {
	if ctx.Tick() == 0 {
		t.frames = append(t.frames, ctx.Frame())
	}
	return t.Replay.StepTick(ctx)
}

func TestRenaissanceSharedIRQSkipsCoincidentEffectTick(t *testing.T) {
	m := &mtm.Module{
		Channels: 1,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Tracks:   []mtm.Track{{2: {Effect: 13}}},
	}
	for _, tc := range []struct {
		rate int
		want []int64
	}{
		{
			44100,
			[]int64{10838, 12046, 12931, 13817, 14702, 15588},
		},
		{
			48000,
			[]int64{11796, 13111, 14075, 15039, 16003, 16967},
		},
	} {
		replay, config, err := mtm.NewReplay[float32](m)
		if err != nil {
			t.Fatal(err)
		}
		trace := &thirdRowTrace{Replay: replay}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: tc.rate,
			Layout: audio.Layout{audio.FrontLeft},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, trace, config)
		if err != nil {
			t.Fatal(err)
		}
		buffer := audio.Buffer[float32]{make([]float32, tc.rate)}
		if _, err := player.ReadFrames(buffer); !errors.Is(err, io.EOF) {
			t.Fatalf("%d Hz: ReadFrames returned %v, want EOF", tc.rate, err)
		}
		// At 253.44 ms both GF1 timer flags are pending. Timer 2
		// wins and the editor waits for the next timer 1 expiry.
		if !slices.Equal(trace.frames, tc.want) {
			t.Errorf("%d Hz row 2 tick frames = %v, want %v", tc.rate, trace.frames, tc.want)
		}
	}
}

type thirdRowTrace struct {
	sequencer.Replay
	frames []int64
}

func (t *thirdRowTrace) StepTick(ctx *sequencer.TickContext) error {
	if ctx.Position().Row == 2 {
		t.frames = append(t.frames, ctx.Frame())
	}
	return t.Replay.StepTick(ctx)
}

func TestRenaissanceGUSUsesIndependentPanForAReusedTrack(t *testing.T) {
	sample := make([]float64, 1024)
	for i := range sample {
		if i < 256 {
			sample[i] = -0.75
		} else {
			sample[i] = 0.75
		}
	}
	m := &mtm.Module{
		Channels: 2,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1, 1}},
		Pan:      [32]uint8{0, 15},
		Tracks: []mtm.Track{{{
			Note:   24,
			Sample: 1,
			Effect: 9,
			Param:  1,
		}, {
			Note:   24,
			Effect: 9,
		}}},
		Samples: []mtm.Sample{{
			Bits:      16,
			Volume:    64,
			LoopStart: 512,
			LoopEnd:   2048,
			PCM:       audio.Buffer[float64]{sample},
		}},
	}
	r, cfg, err := mtm.NewReplay[float32](m)
	if err != nil {
		t.Fatal(err)
	}
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz: 44100,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, r, cfg)
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[float32]{make([]float32, 7000), make([]float32, 7000)}
	if n, err := player.ReadFrames(block); err != nil || n != block.Frames() {
		t.Fatalf("ReadFrames returned %d, %v", n, err)
	}
	// The editor converts the sample to 8-bit before applying 901 at
	// frame 256. The loop repeats the complemented tail after wrapping
	// on both independently panned channels.
	for i := 600; i < 5300; i++ {
		if block[0][i] > -0.14 || block[1][i] > -0.14 || math.Abs(float64(block[0][i]-block[1][i])) > 0.0001 {
			t.Fatalf("unexpected stereo output at %d: %.6f %.6f", i, block[0][i], block[1][i])
		}
	}
	// The next row's 900 plays the complemented lead-in from frame zero.
	for i := 6300; i < 6500; i++ {
		if block[0][i] < 0.14 || block[1][i] < 0.14 {
			t.Fatalf("900 reused the previous offset at %d: %.6f %.6f", i, block[0][i], block[1][i])
		}
	}
}

func TestRenaissanceGUSComplementsSampleAndRampsBeforeTheFirstEffectTick(t *testing.T) {
	samples := make([]mtm.Sample, 2)
	for i, value := range []float64{0.75, 0.75 + 255.0/32768} {
		plane := make([]float64, 1024)
		for j := range plane {
			plane[j] = value
		}
		samples[i] = mtm.Sample{
			Bits:   8 * (i + 1),
			Volume: 60,
			PCM:    audio.Buffer[float64]{plane},
		}
	}
	m := &mtm.Module{
		Channels: 2,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1, 2}},
		Pan:      [32]uint8{0, 15},
		Tracks: []mtm.Track{{{
			Note:   24,
			Sample: 1,
		}}, {{
			Note:   24,
			Sample: 2,
		}}},
		Samples: samples,
	}
	r, config, err := mtm.NewReplay[float32](m)
	if err != nil {
		t.Fatal(err)
	}
	format := audio.Format{
		RateHz: 48000,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}
	player, err := sequencer.NewReplayPlayer(format, r, config)
	if err != nil {
		t.Fatal(err)
	}
	buffer := audio.Buffer[float32]{make([]float32, 480), make([]float32, 480)}
	if n, err := player.ReadFrames(buffer); err != nil || n != buffer.Frames() {
		t.Fatalf("ReadFrames returned %d, %v", n, err)
	}
	for channel, pcm := range buffer {
		if level := pcm[24]; math.Abs(float64(level)) > 0.01 {
			t.Errorf("channel %d level at 0.5 ms = %f, want near zero at ramp start", channel, level)
		}
		// At 4 ms the original is at its ramp target, still ahead of
		// the first 12.12 ms effect tick. Both widths upload 0x9f.
		const reference = -11423.0 / 32768
		for frame := 192; frame < 480; frame++ {
			if level := pcm[frame]; math.Abs(float64(level)-reference) > 0.01 {
				t.Fatalf("channel %d frame %d: level %f, want %f within 0.01", channel, frame, level, reference)
			}
		}
	}
}

func TestRenaissanceGUSInterpolatesThroughTheNextSampleSlot(t *testing.T) {
	const rate = 48000
	render := func(next byte) []float32 {
		t.Helper()
		samples := make([]mtm.Sample, 2)
		for i, value := range []byte{145, next} {
			wave := make([]float64, 256)
			for j := range wave {
				wave[j] = float64(int(value)-128) / 128
			}
			samples[i] = mtm.Sample{
				Bits:   8,
				Volume: 60,
				PCM:    audio.Buffer[float64]{wave},
			}
		}
		m := &mtm.Module{
			Channels: 1,
			Rows:     64,
			Orders:   []uint8{0},
			Patterns: []mtm.Pattern{{1}},
			Tracks: []mtm.Track{{{
				Note:   24,
				Sample: 1,
			}}},
			Samples: samples,
		}
		replay, config, err := mtm.NewReplay[float32](m)
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: rate,
			Layout: audio.Layout{audio.FrontLeft},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		rendered := make([]float32, rate/20)
		if n, err := player.ReadFrames(audio.Buffer[float32]{rendered}); n != len(rendered) || err != nil {
			t.Fatalf("ReadFrames returned %d, %v", n, err)
		}
		return rendered
	}
	withPositive, withNegative := render(232), render(24)
	start, end := 28*rate/1000, 36*rate/1000
	if !slices.Equal(withPositive[:start], withNegative[:start]) || !slices.Equal(withPositive[end:], withNegative[end:]) {
		t.Fatal("the unplayed instrument changed samples outside the one-shot boundary")
	}
	var peak float32
	for i := start; i < end; i++ {
		peak = max(peak, withNegative[i]-withPositive[i])
	}
	if peak < 0.05 {
		t.Errorf(
			"changing the next sample slot changed the positive-going tail by %f, want at least 0.05",
			peak,
		)
	}
}

func TestRenaissanceGUSPanCommandsUseHardwareBalance(t *testing.T) {
	// AMD InterWave Programmer's Guide, table 7-7, GF1-compatible offsets.
	attenuation := [...]int{0, 13, 26, 41, 57, 75, 94, 116, 141, 169, 203, 244, 297, 372, 500, 4095}
	var track mtm.Track
	for pan := range attenuation {
		track[pan] = mtm.Cell{
			Effect: 14,
			Param:  0x80 | uint8(pan),
		}
		track[17+pan] = track[pan]
	}
	track[0].Note, track[0].Sample = 24, 1
	track[16] = mtm.Cell{
		Effect: 12,
		Param:  32,
	}
	wave := make([]float64, 512)
	for i := range wave {
		wave[i] = 0.25
	}
	module := &mtm.Module{
		Channels: 1,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Tracks:   []mtm.Track{track},
		Samples: []mtm.Sample{{
			Bits:    8,
			Volume:  60,
			LoopEnd: 512,
			PCM:     audio.Buffer[float64]{wave},
		}},
	}
	for _, rate := range []int{44100, 48000} {
		replay, config, err := mtm.NewReplay[float32](module)
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		const rowUS = 122880
		frames := 33 * rowUS * rate / 1_000_000
		buffer := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(buffer); n != frames || err != nil {
			t.Fatalf("%d Hz: ReadFrames returned %d, %v", rate, n, err)
		}
		for _, firstRow := range []int{0, 17} {
			reference := buffer[0][(firstRow*rowUS+55000)*rate/1_000_000]
			if math.Abs(float64(reference)) < 0.01 {
				t.Fatalf("%d Hz, row %d: reference channel is silent", rate, firstRow)
			}
			for pan := range attenuation {
				frame := ((firstRow+pan)*rowUS + 55000) * rate / 1_000_000
				for channel, index := range []int{pan, 15 - pan} {
					want := 0.0
					if attenuation[index] < 4095 {
						want = math.Exp2(-float64(attenuation[index]) / 256)
					}
					ratio := float64(buffer[channel][frame] / reference)
					// The GF1's integer mantissa approximates the ideal dB curve.
					if math.Abs(ratio-want) > 0.05 {
						t.Errorf(
							"%d Hz, row %d, pan %d, channel %d: gain %.4f, want %.4f within 0.05",
							rate,
							firstRow,
							pan,
							channel,
							ratio,
							want,
						)
					}
				}
			}
		}
	}
}

func TestOpenMPTSoftwareMixUsesLinearPanAndReferenceLevel(t *testing.T) {
	wave := make([]float64, 1024)
	for i := range wave {
		wave[i] = 0.75
	}
	song := &mtm.Module{
		Channels: 12,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Pan:      [32]uint8{2},
		Tracks: []mtm.Track{{{
			Note:   24,
			Sample: 1,
		}, {
			Effect: 14,
			Param:  0x8f,
		}}},
		Samples: []mtm.Sample{{
			Bits:    8,
			Volume:  60,
			LoopEnd: 1024,
			PCM:     audio.Buffer[float64]{wave},
		}},
	}
	for _, rate := range []int{44100, 48000} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		frames := rate / 4
		pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(pcm); n != frames || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", rate, n, err)
		}
		for _, sample := range []struct {
			frame int
			want  [2]float64
		}{
			{
				rate / 16,
				[2]float64{7290.0 / 32768, 1350.0 / 32768},
			}, // Header panning 2.
			{
				rate / 5,
				[2]float64{0, 8640.0 / 32768},
			}, // E8F.
		} {
			for channel, expected := range sample.want {
				if got := float64(pcm[channel][sample.frame]); math.Abs(got-expected) > 0.0001 {
					t.Errorf("%d Hz, channel %d frame %d = %.6f, want %.6f", rate, channel, sample.frame, got, expected)
				}
			}
		}
	}
}

func TestOpenMPTPlaybackKeepsFinetunedPitchThroughSlides(t *testing.T) {
	wave := make([]float64, 1024)
	for i := range wave {
		wave[i] = math.Round(100*math.Sin(float64(i)*2*math.Pi/64)) / 128
	}
	song := &mtm.Module{
		Channels: 1,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Pan:      [32]uint8{7},
		Tracks: []mtm.Track{{
			{
				Note:   50,
				Sample: 1,
			}, {
				Effect: 1,
				Param:  7,
			}, {
				Effect: 14,
				Param:  0x25,
			},
		}},
		Samples: []mtm.Sample{{
			Bits:     8,
			FineTune: -3,
			Volume:   60,
			LoopEnd:  1025,
			PCM:      audio.Buffer[float64]{wave},
		}},
	}
	// Left-channel S16 PCM from libopenmpt 0.8.10+r25841, with linear
	// interpolation and ramping and dither disabled. Sample each row.
	positions := [6]int{411, 1200, 4231, 7101, 9705, 13843}
	for _, reference := range []struct {
		rate int
		pcm  [6]int16
	}{
		{
			44100,
			[6]int16{3676, -3830, 4242, -2629, 4727, -2606},
		},
		{
			48000,
			[6]int16{-2183, 3340, -4451, 1985, -4701, 3253},
		},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: reference.rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		frames := positions[len(positions)-1] + 1
		pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(pcm); n != frames || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", reference.rate, n, err)
		}
		for i, frame := range positions {
			// Allow for OpenMPT's fixed-point interpolation rounding.
			if got, want := float64(pcm[0][frame])*32768, float64(reference.pcm[i]); math.Abs(got-want) > 40 {
				t.Errorf("%d Hz frame %d = %.1f, want %.1f within 40 S16 units", reference.rate, frame, got, want)
			}
		}
	}
}

func TestOpenMPTVibratoMatchesReferenceAcrossRows(t *testing.T) {
	wave := make([]float64, 1024)
	for i := range wave {
		wave[i] = math.Round(100*math.Sin(float64(i)*2*math.Pi/64)) / 128
	}
	song := &mtm.Module{
		Channels: 1,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Pan:      [32]uint8{7},
		Tracks: []mtm.Track{{
			0: {
				Note:   38,
				Sample: 1,
			},
			1: {
				Effect: 4,
				Param:  0x93,
			},
			2: {Effect: 4},
			3: {
				Effect: 6,
				Param:  1,
			},
			5: {
				Effect: 4,
				Param:  0x91,
			},
			6: {
				Note:   38,
				Sample: 1,
				Effect: 4,
			},
		}},
		Samples: []mtm.Sample{{
			Bits:    8,
			Volume:  60,
			LoopEnd: 1025,
			PCM:     audio.Buffer[float64]{wave},
		}},
	}
	// Left-channel S16 PCM from pinned OpenMPT with linear interpolation,
	// including the first tick of continued vibrato and vibrato plus slide.
	ticks := [9]int{9, 11, 12, 13, 18, 21, 26, 31, 39}
	for _, reference := range []struct {
		rate int
		pcm  [9]int16
	}{
		{
			44100,
			[9]int16{-4737, -3372, 1267, 4781, -3053, 4524, 556, -3429, 399},
		},
		{
			48000,
			[9]int16{-4590, -1631, 3033, 4281, -1247, 4460, 2321, -4260, 2354},
		},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: reference.rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		frames := reference.rate
		pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(pcm); n != frames || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", reference.rate, n, err)
		}
		for i, tick := range ticks {
			frame := tick*reference.rate/50 + 127
			const tolerance = 64 // Allow about 0.2% of full scale for PCM mixing and interpolation.
			if got, want := float64(pcm[0][frame])*32768, float64(reference.pcm[i]); math.Abs(got-want) > tolerance {
				t.Errorf(
					"%d Hz tick %d = %.1f, want %.1f within %d S16 units",
					reference.rate,
					tick,
					got,
					want,
					tolerance,
				)
			}
		}
	}
}

func TestOpenMPTFinetuneChangesTheSharedSampleUntilRestart(t *testing.T) {
	wave := make([]float64, 1024)
	for i := range wave {
		wave[i] = math.Round(96*math.Sin(float64(i)*2*math.Pi/64)) / 128
	}
	var notes mtm.Track
	for row := range 18 {
		notes[row] = mtm.Cell{
			Note:   24,
			Sample: 1,
		}
	}
	song := &mtm.Module{
		Channels: 3,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1, 2, 1}},
		Pan:      [32]uint8{0, 7, 15},
		Tracks: []mtm.Track{notes, {
			1: {
				Note:   24,
				Sample: 1,
				Effect: 14,
				Param:  0x5f,
			},
			3: {
				Note:   24,
				Effect: 14,
				Param:  0x54,
			},
			5: {
				Sample: 1,
				Effect: 14,
				Param:  0x55,
			},
			7: {
				Effect: 14,
				Param:  0x56,
			},
			9: {
				Note:   24,
				Sample: 1,
				Effect: 14,
				Param:  0x58,
			},
			11: {
				Note:   24,
				Sample: 1,
				Effect: 14,
				Param:  0x50,
			},
			13: {
				Note:   24,
				Effect: 14,
				Param:  0x57,
			},
		}},
		Samples: []mtm.Sample{{
			Bits:    8,
			Volume:  60,
			LoopEnd: 1024,
			PCM:     audio.Buffer[float64]{wave},
		}},
	}
	// Stereo S16 PCM from OpenMPT's finetune-memory.mtm capture. The left
	// channel leads the E5x write on each row, and the right channel follows it.
	rows := [8]int{0, 1, 3, 5, 9, 10, 13, 14}
	for _, reference := range []struct {
		rate int
		pcm  [8][2]int16
	}{
		{
			44100,
			[8][2]int16{{-2981, -2981}, {1665, 11542}, {3100, -11863}, {-8072, -8114}, {-11363, -8436}, {-6055, -6012}, {-6959, -10498}, {-3486, -3928}},
		},
		{
			48000,
			[8][2]int16{{5259, 5259}, {572, -11393}, {-2929, 12169}, {7256, 7419}, {11019, 7040}, {5728, 5608}, {8679, 9323}, {3084, 3471}},
		},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: reference.rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		frames := 2 * reference.rate
		rendered := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(rendered); n != frames || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", reference.rate, n, err)
		}
		for i, row := range rows {
			frame := row*6*reference.rate/50 + 1875
			for ch, want := range reference.pcm[i] {
				if got := float64(rendered[ch][frame]) * 32768; math.Abs(got-float64(want)) > 32 {
					t.Errorf(
						"%d Hz row %d channel %d = %.1f, want %d within 32 S16 units",
						reference.rate,
						row,
						ch,
						got,
						want,
					)
				}
			}
		}
		if err := player.Restart(); err != nil {
			t.Fatal(err)
		}
		restarted := audio.Buffer[float32]{make([]float32, 2048), make([]float32, 2048)}
		if n, err := player.ReadFrames(restarted); n != 2048 || err != nil {
			t.Fatalf("%d Hz ReadFrames after restart returned %d, %v", reference.rate, n, err)
		}
		if !slices.Equal(restarted[0], rendered[0][:2048]) || !slices.Equal(restarted[1], rendered[1][:2048]) {
			t.Errorf("%d Hz first row after restart retained a later finetune", reference.rate)
		}
	}
}

func TestOpenMPTPlaybackWrapsOffsetsAndRetriggersOnce(t *testing.T) {
	ramp := make([]float64, 512)
	for i := range ramp {
		ramp[i] = float64(i) / 1024
	}
	pulse := make([]float64, 64)
	for i := range pulse {
		pulse[i] = 0.5
	}
	song := &mtm.Module{
		Channels: 1,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Pan:      [32]uint8{7},
		Tracks: []mtm.Track{{
			{
				Note:   24,
				Sample: 1,
				Effect: 9,
				Param:  1,
			},
			{
				Note:   24,
				Sample: 1,
				Effect: 9,
				Param:  2,
			},
			{
				Note:   24,
				Sample: 2,
				Effect: 14,
				Param:  0x92,
			},
			{
				Note:   24,
				Sample: 1,
			},
			{
				Effect: 9,
				Param:  3,
			},
		}},
		Samples: []mtm.Sample{
			{
				Bits:      16,
				Volume:    60,
				LoopStart: 32,
				LoopEnd:   481,
				PCM:       audio.Buffer[float64]{ramp},
			},
			{
				Bits:   8,
				Volume: 60,
				PCM:    audio.Buffer[float64]{pulse},
			},
		},
	}
	// The pinned OpenMPT capture starts the ramp at source frames 32 and
	// 64 after wrapping. The pulse plays on ticks zero and two of row two.
	// An offset without a note moves the running loop to source frame 96.
	ticks := [7]int{0, 6, 12, 14, 16, 24, 25}
	for _, reference := range []struct {
		rate int
		pcm  [7]int16
	}{
		{
			44100,
			[7]int16{227, 419, 3060, 3070, 10, 610, 271},
		},
		{
			48000,
			[7]int16{224, 416, 3060, 3066, 6, 607, 268},
		},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: reference.rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		frames := reference.rate * 3 / 5
		pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(pcm); n != frames || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", reference.rate, n, err)
		}
		for i, tick := range ticks {
			frame := tick*reference.rate/50 + 32
			if got, want := float64(pcm[0][frame])*32768, float64(reference.pcm[i]); math.Abs(got-want) > 32 {
				t.Errorf("%d Hz tick %d = %.1f, want %.1f within 32 S16 units", reference.rate, tick, got, want)
			}
		}
	}
}

func TestOpenMPTKeepsThePlayingSampleUntilANoteSwitchesIt(t *testing.T) {
	var first, second [1024]float64
	for i := range first {
		first[i], second[i] = 0.5, -0.25
	}
	song := &mtm.Module{
		Channels: 1,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1}},
		Pan:      [32]uint8{7},
		Tracks: []mtm.Track{{
			{
				Note:   24,
				Sample: 1,
			}, {Sample: 2}, {Note: 24},
			{
				Note:   24,
				Sample: 1,
			}, {
				Note:   36,
				Sample: 2,
				Effect: 3,
				Param:  4,
			}, {Note: 36},
			{
				Note:   24,
				Sample: 1,
			}, {
				Note:   36,
				Sample: 2,
				Effect: 5,
				Param:  1,
			}, {Note: 36},
			{
				Note:   24,
				Sample: 1,
			}, {
				Sample: 2,
				Effect: 14,
				Param:  0xd2,
			}, {Note: 24},
			{
				Note:   24,
				Sample: 1,
			}, {
				Note:   24,
				Sample: 2,
				Effect: 14,
				Param:  0xd2,
			},
		}},
		Samples: []mtm.Sample{
			{
				Bits:    8,
				Volume:  60,
				LoopEnd: 1025,
				PCM:     audio.Buffer[float64]{first[:]},
			},
			{
				Bits:    8,
				Volume:  40,
				LoopEnd: 1025,
				PCM:     audio.Buffer[float64]{second[:]},
			},
		},
	}
	// Settled left-channel PCM from the pinned OpenMPT capture. The two
	// samples have different signs, and an instrument change sets a new gain.
	checks := []struct {
		row, tick int
		pcm       int16
	}{
		{
			0,
			2,
			3060,
		}, {
			1,
			2,
			2040,
		}, {
			2,
			2,
			-1020,
		}, {
			4,
			2,
			2040,
		}, {
			5,
			2,
			2040,
		},
		{
			8,
			2,
			1784,
		}, {
			10,
			2,
			2040,
		}, {
			11,
			2,
			2040,
		}, {
			13,
			0,
			-1020,
		}, {
			13,
			2,
			-1020,
		},
	}
	for _, rate := range []int{44100, 48000} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		frames := 2 * rate
		pcm := audio.Buffer[float32]{make([]float32, frames), make([]float32, frames)}
		if n, err := player.ReadFrames(pcm); n != frames || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", rate, n, err)
		}
		for _, c := range checks {
			frame := (c.row*6+c.tick)*rate/50 + 127
			if got, want := float64(pcm[0][frame])*32768, float64(c.pcm); math.Abs(got-want) > 40 {
				t.Errorf(
					"%d Hz row %d tick %d = %.1f, want %.1f within 40 S16 units",
					rate,
					c.row,
					c.tick,
					got,
					want,
				)
			}
		}
	}
}

func TestOpenMPTCarriesEffectMemoryIntoTheNextRow(t *testing.T) {
	var level, tone [1024]float64
	for i := range level {
		level[i] = 0.5
		tone[i] = math.Round(96*math.Sin(float64(i)*2*math.Pi/64)) / 128
	}
	song := &mtm.Module{
		Channels: 2,
		Rows:     64,
		Orders:   []uint8{0},
		Patterns: []mtm.Pattern{{1, 2}},
		Pan:      [32]uint8{0, 15},
		Tracks: []mtm.Track{
			{{
				Note:   24,
				Sample: 1,
			}, {
				Effect: 4,
				Param:  0x80,
			}, {Effect: 6}, {
				Effect: 10,
				Param:  2,
			}, {Effect: 5}},
			{{
				Note:   24,
				Sample: 2,
				Param:  0x37,
			}, {
				Effect: 1,
				Param:  3,
			}, {
				Effect: 2,
				Param:  3,
			}},
		},
		Samples: []mtm.Sample{
			{
				Bits:    8,
				Volume:  32,
				LoopEnd: 1025,
				PCM:     audio.Buffer[float64]{level[:]},
			},
			{
				Bits:     8,
				Volume:   60,
				FineTune: -3,
				LoopEnd:  1025,
				PCM:      audio.Buffer[float64]{tone[:]},
			},
		},
	}
	// Pinned OpenMPT stereo PCM. The level increases on 600 after 480 and
	// falls on 500 after A02. The tone slides from the last arpeggiated pitch.
	ticks := [7]int{1, 6, 11, 15, 17, 23, 29}
	for _, reference := range []struct {
		rate int
		pcm  [7][2]int16
	}{
		{
			44100,
			[7][2]int16{{3185, 6571}, {3150, 5480}, {2754, -6776}, {4830, -8206}, {5994, 1483}, {5113, 2294}, {4207, 3076}},
		},
		{
			48000,
			[7][2]int16{{2863, -3406}, {2754, -6790}, {2864, -3367}, {5061, 566}, {6213, 8297}, {5310, 8033}, {4372, 7684}},
		},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.WithProfile(mtm.OpenMPT))
		if err != nil {
			t.Fatal(err)
		}
		player, err := sequencer.NewReplayPlayer(audio.Format{
			RateHz: reference.rate,
			Layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			Encoding: audio.Encoding{
				Kind: audio.FloatPCM,
				Bits: 32,
			},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		pcm := audio.Buffer[float32]{make([]float32, reference.rate), make([]float32, reference.rate)}
		if n, err := player.ReadFrames(pcm); n != reference.rate || err != nil {
			t.Fatalf("%d Hz ReadFrames returned %d, %v", reference.rate, n, err)
		}
		for i, tick := range ticks {
			frame := tick*reference.rate/50 + 750
			for ch, want := range reference.pcm[i] {
				tolerance := 40
				if tick == 15 && ch == 0 {
					tolerance = 192 // OpenMPT smooths the intermediate volume step.
				}
				if got := float64(pcm[ch][frame]) * 32768; math.Abs(got-float64(want)) > float64(tolerance) {
					t.Errorf(
						"%d Hz tick %d channel %d = %.1f, want %d within %d S16 units",
						reference.rate,
						tick,
						ch,
						got,
						want,
						tolerance,
					)
				}
			}
		}
	}
}
