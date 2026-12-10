package sfz

import (
	"encoding/binary"
	"math"
	"testing"
	"testing/fstest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

// withSmpl appends a smpl chunk to a RIFF WAVE file and fixes the RIFF
// size. The payload follows the Multimedia Programming Interface and Data
// Specifications 1.0: nine DWORDs, then one 24-byte loop.
func withSmpl(wav []byte, unity, kind, start, end uint32) []byte {
	le := binary.LittleEndian
	var body []byte
	for _, v := range []uint32{
		0,      // dwManufacturer
		0,      // dwProduct
		125000, // dwSamplePeriod, ns
		unity,  // dwMIDIUnityNote
		0,      // dwMIDIPitchFraction
		0,      // dwSMPTEFormat
		0,      // dwSMPTEOffset
		1,      // cSampleLoops
		0,      // cbSamplerData
		1,      // loop dwIdentifier: cue point ID
		kind,   // loop dwType: 0 forward, 1 alternating, 2 backward
		start,  // loop dwStart, frames
		end,    // loop dwEnd, frames, inclusive
		0,      // loop dwFraction
		0,      // loop dwPlayCount: forever
	} {
		body = le.AppendUint32(body, v)
	}
	out := append([]byte{}, wav...)
	out = append(out, "smpl"...)
	out = le.AppendUint32(out, uint32(len(body)))
	out = append(out, body...)
	le.PutUint32(out[4:], uint32(len(out)-8))
	return out
}

// loopFiles adds to files: l.wav, the 100-frame ramp with a forward loop of
// frames 10 to 89 and unity note 67; alt.wav, the same with an alternating
// loop; and st.wav, a 4-frame stereo file with a loop of frames 0 to 3.
func loopFiles(sfz string) fstest.MapFS {
	fsys := files(sfz)
	fsys["l.wav"] = &fstest.MapFile{Data: withSmpl(rampWav(100), 67, 0, 10, 89)}
	fsys["alt.wav"] = &fstest.MapFile{Data: withSmpl(rampWav(100), 67, 1, 10, 89)}
	st := wavBytes(8000, 2, []int16{1, -1, 2, -2, 3, -3, 4, -4})
	fsys["st.wav"] = &fstest.MapFile{Data: withSmpl(st, 60, 0, 0, 3)}
	return fsys
}

// TestSampleFileLoop checks the sfzformat.com defaults: loop_mode is
// loop_continuous for a sample with a loop, and loop_start and loop_end
// default to the sample's first loop.
func TestSampleFileLoop(t *testing.T) {
	wt, info := load(t, loopFiles(`
<region> sample=l.wav
<region> sample=l.wav loop_mode=no_loop
<region> sample=l.wav loop_mode=one_shot
<region> sample=l.wav loop_mode=loop_sustain
<region> sample=l.wav loop_start=20
<region> sample=l.wav loop_end=49
<region> sample=l.wav loop_start=0 loop_end=99
<region> sample=a.wav
<region> sample=st.wav
<region> sample=alt.wav
`), LoadOptions{})
	type loop struct {
		mode       synth.RegionLoop
		start, end int
	}
	want := []loop{
		{synth.RegionLoopContinuous, 10, 90}, // the file's end 89 is inclusive
		{synth.RegionLoopNone, 0, 0},
		{synth.RegionLoopNone, 0, 0},
		{synth.RegionLoopSustain, 10, 90},
		{synth.RegionLoopContinuous, 20, 90},
		{synth.RegionLoopContinuous, 10, 50},
		{synth.RegionLoopContinuous, 0, 100},
		{synth.RegionLoopNone, 0, 0}, // no loop in the file
		{synth.RegionLoopContinuous, 0, 4},
		{synth.RegionLoopContinuous, 10, 90},
	}
	rs := wt.Presets[0].Regions
	if len(rs) != len(want) {
		t.Fatalf("%d regions, want %d", len(rs), len(want))
	}
	for i, r := range rs {
		if got := (loop{r.Loop, r.LoopStart, r.LoopEnd}); got != want[i] {
			t.Errorf("region %d: %+v, want %+v", i, got, want[i])
		}
	}
	// Both channels of the stereo sample play the region's loop.
	if st := rs[8]; !st.Stereo || len(wt.Samples[st.Sample].Data) != 4 || len(wt.Samples[st.SampleRight].Data) != 4 {
		t.Errorf("stereo region %+v", st)
	}
	if info.Approximated["loop(alternating)"] != 1 {
		t.Errorf("approximated %v", info.Approximated)
	}
}

// TestPitchKeycenterSample checks pitch_keycenter=sample: the key center
// from the file, or MIDI note 0 when the file has none.
func TestPitchKeycenterSample(t *testing.T) {
	wt, info := load(t, loopFiles(`
<region> sample=l.wav pitch_keycenter=sample
<region> sample=a.wav pitch_keycenter=sample
<region> sample=l.wav
`), LoadOptions{})
	rs := wt.Presets[0].Regions
	for i, want := range []uint8{67, 0, 60} {
		if rs[i].RootKey != want {
			t.Errorf("region %d: RootKey %d, want %d", i, rs[i].RootKey, want)
		}
	}
	if len(info.Invalid) != 0 {
		t.Errorf("invalid %v", info.Invalid)
	}
}

// TestRenderSampleFileLoop holds a note on a 0.1 s sample. With a loop in
// the file it keeps sounding past the sample's end; without, it stops.
func TestRenderSampleFileLoop(t *testing.T) {
	const rate = 8000
	pcm := make([]int16, rate/10) // 800 frames, 40 periods of 400 Hz
	for i := range pcm {
		pcm[i] = int16(16000 * math.Sin(2*math.Pi*400*float64(i)/rate))
	}
	plain := wavBytes(rate, 1, pcm)
	rms := func(wav []byte) float64 {
		fsys := fstest.MapFS{
			"main.sfz": {Data: []byte("<region> sample=s.wav pitch_keycenter=60\n")},
			"s.wav":    {Data: wav},
		}
		wt, _ := load(t, fsys, LoadOptions{})
		s, err := synth.NewRenderer[float32](audio.Format{
			RateHz: rate, Layout: audio.StereoLayout, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
		}, wt)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Schedule(0, midi.Message{Status: midi.NoteOn, Data1: 60, Data2: 127}); err != nil {
			t.Fatal(err)
		}
		buf := audio.NewBuffer[float32](2, rate)
		if n, err := s.ReadFrames(buf); err != nil || n != rate {
			t.Fatalf("ReadFrames = %d, %v", n, err)
		}
		// 0.5 s to 1 s, well after the 0.1 s sample.
		var sum float64
		tail := buf[0][rate/2:]
		for _, v := range tail {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(tail)))
	}
	if got := rms(withSmpl(plain, 60, 0, 0, uint32(len(pcm)-1))); got < 0.02 {
		t.Errorf("looped: RMS %.4f after the sample's end, want it sounding", got)
	}
	// The unlooped tail measures about 0.0003 and the loop about 0.05.
	if got := rms(plain); got > 0.002 {
		t.Errorf("not looped: RMS %.4f after the sample's end, want silence", got)
	}
}
