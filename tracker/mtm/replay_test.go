package mtm_test

import (
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/mtm"
)

func TestReplaySpeedAndTempoCommandOrdering(t *testing.T) {
	m := &mtm.Module{
		Channels: 2, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1, 2}},
		Tracks: []mtm.Track{
			{{Effect: 15, Param: 3}, {Effect: 15, Param: 150}, {Effect: 15, Param: 3}, {Effect: 15, Param: 150}},
			{2: {Effect: 15, Param: 150}, 3: {Effect: 15, Param: 3}, 5: {Effect: 13}},
		},
	}
	for _, tc := range []struct {
		name   string
		timing mtm.Profile
		rows   []int64
	}{
		{"Renaissance retains two old timer intervals at a command", mtm.RenaissanceGUS, []int64{0, 3317, 7987, 12902, 16097, 19046}},
		{"OpenMPT retains both values on the command row", mtm.OpenMPT, []int64{0, 2880, 5280, 7680, 10080, 12480}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, readSize := range []int{113, 1024} {
				r, cfg, err := mtm.NewReplay[float32](m, tc.timing)
				if err != nil {
					t.Fatal(err)
				}
				trace := &rowTrace{Replay: r}
				player, err := tracker.NewReplayPlayer(audio.PCMFormat{
					RateHz: 48000, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
					Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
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
	tracker.Replay
	frames []int64
}

func (t *rowTrace) StepTick(ctx *tracker.TickContext) error {
	if ctx.Tick() == 0 {
		t.frames = append(t.frames, ctx.Frame())
	}
	return t.Replay.StepTick(ctx)
}

func TestRenaissanceSharedIRQSkipsCoincidentEffectTick(t *testing.T) {
	m := &mtm.Module{
		Channels: 1, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1}},
		Tracks: []mtm.Track{{2: {Effect: 13}}},
	}
	for _, tc := range []struct {
		rate int
		want []int64
	}{
		{44100, []int64{10838, 12046, 12931, 13817, 14702, 15588}},
		{48000, []int64{11796, 13111, 14075, 15039, 16003, 16967}},
	} {
		replay, config, err := mtm.NewReplay[float32](m, mtm.RenaissanceGUS)
		if err != nil {
			t.Fatal(err)
		}
		trace := &thirdRowTrace{Replay: replay}
		player, err := tracker.NewReplayPlayer(audio.PCMFormat{
			RateHz: tc.rate, Layout: audio.ChannelLayout{audio.FrontLeft},
			Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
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
	tracker.Replay
	frames []int64
}

func (t *thirdRowTrace) StepTick(ctx *tracker.TickContext) error {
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
		Channels: 2, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1, 1}},
		Pan:     [32]uint8{0, 15},
		Tracks:  []mtm.Track{{{Note: 24, Sample: 1, Effect: 9, Param: 1}, {Note: 24, Effect: 9}}},
		Samples: []mtm.Sample{{Bits: 16, Volume: 64, LoopStart: 512, LoopEnd: 2048, PCM: audio.Buffer[float64]{sample}}},
	}
	r, cfg, err := mtm.NewReplay[float32](m, mtm.RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	player, err := tracker.NewReplayPlayer(audio.PCMFormat{
		RateHz: 44100, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
	}, r, cfg)
	if err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[float32]{make([]float32, 7000), make([]float32, 7000)}
	if n, err := player.ReadFrames(block); err != nil || n != block.Samples() {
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
		pcm := make([]float64, 1024)
		for j := range pcm {
			pcm[j] = value
		}
		samples[i] = mtm.Sample{Bits: 8 * (i + 1), Volume: 60, PCM: audio.Buffer[float64]{pcm}}
	}
	m := &mtm.Module{
		Channels: 2, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1, 2}},
		Pan: [32]uint8{0, 15}, Tracks: []mtm.Track{{{Note: 24, Sample: 1}}, {{Note: 24, Sample: 2}}},
		Samples: samples,
	}
	r, config, err := mtm.NewReplay[float32](m, mtm.RenaissanceGUS)
	if err != nil {
		t.Fatal(err)
	}
	format := audio.PCMFormat{
		RateHz: 48000, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
	}
	player, err := tracker.NewReplayPlayer(format, r, config)
	if err != nil {
		t.Fatal(err)
	}
	buffer := audio.Buffer[float32]{make([]float32, 480), make([]float32, 480)}
	if n, err := player.ReadFrames(buffer); err != nil || n != buffer.Samples() {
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
			samples[i] = mtm.Sample{Bits: 8, Volume: 60, PCM: audio.Buffer[float64]{wave}}
		}
		m := &mtm.Module{
			Channels: 1, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1}},
			Tracks: []mtm.Track{{{Note: 24, Sample: 1}}}, Samples: samples,
		}
		replay, config, err := mtm.NewReplay[float32](m, mtm.RenaissanceGUS)
		if err != nil {
			t.Fatal(err)
		}
		player, err := tracker.NewReplayPlayer(audio.PCMFormat{
			RateHz: rate, Layout: audio.ChannelLayout{audio.FrontLeft},
			Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
		}, replay, config)
		if err != nil {
			t.Fatal(err)
		}
		pcm := make([]float32, rate/20)
		if n, err := player.ReadFrames(audio.Buffer[float32]{pcm}); n != len(pcm) || err != nil {
			t.Fatalf("ReadFrames returned %d, %v", n, err)
		}
		return pcm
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
		t.Errorf("changing the next sample slot changed the positive-going tail by %f, want at least 0.05", peak)
	}
}

func TestRenaissanceGUSPanCommandsUseHardwareBalance(t *testing.T) {
	// AMD InterWave Programmer's Guide, table 7-7, GF1-compatible offsets.
	attenuation := [...]int{0, 13, 26, 41, 57, 75, 94, 116, 141, 169, 203, 244, 297, 372, 500, 4095}
	var track mtm.Track
	for pan := range attenuation {
		track[pan] = mtm.Cell{Effect: 14, Param: 0x80 | uint8(pan)}
		track[17+pan] = track[pan]
	}
	track[0].Note, track[0].Sample = 24, 1
	track[16] = mtm.Cell{Effect: 12, Param: 32}
	wave := make([]float64, 512)
	for i := range wave {
		wave[i] = 0.25
	}
	module := &mtm.Module{
		Channels: 1, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1}},
		Tracks:  []mtm.Track{track},
		Samples: []mtm.Sample{{Bits: 8, Volume: 60, LoopEnd: 512, PCM: audio.Buffer[float64]{wave}}},
	}
	for _, rate := range []int{44100, 48000} {
		replay, config, err := mtm.NewReplay[float32](module, mtm.RenaissanceGUS)
		if err != nil {
			t.Fatal(err)
		}
		player, err := tracker.NewReplayPlayer(audio.PCMFormat{
			RateHz: rate, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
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
						t.Errorf("%d Hz, row %d, pan %d, channel %d: gain %.4f, want %.4f within 0.05", rate, firstRow, pan, channel, ratio, want)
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
		Channels: 12, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1}},
		Pan: [32]uint8{2}, Tracks: []mtm.Track{{{Note: 24, Sample: 1}, {Effect: 14, Param: 0x8f}}},
		Samples: []mtm.Sample{{Bits: 8, Volume: 60, LoopEnd: 1024, PCM: audio.Buffer[float64]{wave}}},
	}
	for _, rate := range []int{44100, 48000} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.OpenMPT)
		if err != nil {
			t.Fatal(err)
		}
		player, err := tracker.NewReplayPlayer(audio.PCMFormat{
			RateHz: rate, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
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
			{rate / 16, [2]float64{7290.0 / 32768, 1350.0 / 32768}}, // Header panning 2.
			{rate / 5, [2]float64{0, 8640.0 / 32768}},               // E8F.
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
		Channels: 1, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1}},
		Pan: [32]uint8{7}, Tracks: []mtm.Track{{
			{Note: 50, Sample: 1}, {Effect: 1, Param: 7}, {Effect: 14, Param: 0x25},
		}},
		Samples: []mtm.Sample{{Bits: 8, FineTune: -3, Volume: 60, LoopEnd: 1025, PCM: audio.Buffer[float64]{wave}}},
	}
	// Left-channel S16 PCM from libopenmpt 0.8.10+r25841, with linear
	// interpolation and ramping and dither disabled. Sample each row.
	positions := [6]int{411, 1200, 4231, 7101, 9705, 13843}
	for _, reference := range []struct {
		rate int
		pcm  [6]int16
	}{
		{44100, [6]int16{3676, -3830, 4242, -2629, 4727, -2606}},
		{48000, [6]int16{-2183, 3340, -4451, 1985, -4701, 3253}},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.OpenMPT)
		if err != nil {
			t.Fatal(err)
		}
		player, err := tracker.NewReplayPlayer(audio.PCMFormat{
			RateHz: reference.rate, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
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
		Channels: 1, Rows: 64, Orders: []uint8{0}, Patterns: []mtm.Pattern{{1}},
		Pan: [32]uint8{7}, Tracks: []mtm.Track{{
			0: {Note: 38, Sample: 1},
			1: {Effect: 4, Param: 0x93},
			2: {Effect: 4},
			3: {Effect: 6, Param: 1},
			5: {Effect: 4, Param: 0x91},
			6: {Note: 38, Sample: 1, Effect: 4},
		}},
		Samples: []mtm.Sample{{Bits: 8, Volume: 60, LoopEnd: 1025, PCM: audio.Buffer[float64]{wave}}},
	}
	// Left-channel S16 PCM from pinned OpenMPT with linear interpolation,
	// including the first tick of continued vibrato and vibrato plus slide.
	ticks := [9]int{9, 11, 12, 13, 18, 21, 26, 31, 39}
	for _, reference := range []struct {
		rate int
		pcm  [9]int16
	}{
		{44100, [9]int16{-4737, -3372, 1267, 4781, -3053, 4524, 556, -3429, 399}},
		{48000, [9]int16{-4590, -1631, 3033, 4281, -1247, 4460, 2321, -4260, 2354}},
	} {
		replay, config, err := mtm.NewReplay[float32](song, mtm.OpenMPT)
		if err != nil {
			t.Fatal(err)
		}
		player, err := tracker.NewReplayPlayer(audio.PCMFormat{
			RateHz: reference.rate, Layout: audio.ChannelLayout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.PCMEncoding{Kind: audio.FloatPCM, Bits: 32},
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
				t.Errorf("%d Hz tick %d = %.1f, want %.1f within %d S16 units", reference.rate, tick, got, want, tolerance)
			}
		}
	}
}
