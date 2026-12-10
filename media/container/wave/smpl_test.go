package wave_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// smplLoop is one 24-byte loop record of a smpl chunk.
func smplLoop(cue, kind, start, end uint32) []byte {
	var b []byte
	b = append(b, le32(cue)...)   // dwIdentifier: cue point ID
	b = append(b, le32(kind)...)  // dwType: 0 forward, 1 alternating, 2 backward
	b = append(b, le32(start)...) // dwStart: first frame of the loop
	b = append(b, le32(end)...)   // dwEnd: last frame of the loop, inclusive
	b = append(b, le32(0)...)     // dwFraction: no fractional end
	return append(b, le32(0)...)  // dwPlayCount: 0 loops forever
}

// smplBody is a smpl chunk payload, as the Multimedia Programming
// Interface and Data Specifications 1.0 lay it out.
func smplBody(unity uint32, loops ...[]byte) []byte {
	var b []byte
	b = append(b, le32(0)...)                  // dwManufacturer: none
	b = append(b, le32(0)...)                  // dwProduct
	b = append(b, le32(125000)...)             // dwSamplePeriod: ns per sample, 8 kHz
	b = append(b, le32(unity)...)              // dwMIDIUnityNote
	b = append(b, le32(0)...)                  // dwMIDIPitchFraction
	b = append(b, le32(0)...)                  // dwSMPTEFormat: none
	b = append(b, le32(0)...)                  // dwSMPTEOffset
	b = append(b, le32(uint32(len(loops)))...) // cSampleLoops
	b = append(b, le32(0)...)                  // cbSamplerData: no vendor data
	for _, l := range loops {
		b = append(b, l...)
	}
	return b
}

func TestSmplChunk(t *testing.T) {
	head := chunk("fmt ", fmtBody(1, 1, 8000, 16, 16, 0, 16))
	data := make([]byte, 2*100)
	smpl := chunk("smpl", smplBody(67,
		smplLoop(1, 0, 10, 89), // forward, frames 10 to 89
		smplLoop(2, 1, 20, 29), // alternating
		smplLoop(3, 2, 30, 39), // backward
		smplLoop(4, 32, 0, 9),  // vendor type, left out
		smplLoop(5, 0, 50, 40), // end before start, left out
	))
	want := &media.SamplerInfo{UnityNote: 67, Loops: []media.Loop{
		{Start: 10, End: 90, Mode: media.LoopForward},
		{Start: 20, End: 30, Mode: media.LoopAlternating},
		{Start: 30, End: 40, Mode: media.LoopBackward},
	}}
	before := riffFile("RIFF", append(head, smpl...), 200, data, nil)
	after := riffFile("RIFF", head, 200, data, smpl)
	for _, tc := range []struct {
		name string
		in   media.Input
		want *media.SamplerInfo
	}{
		{"before data, random", randomInput(before), want},
		{"before data, forward", forwardInput(before), want},
		{"after data, random", randomInput(after), want},
		// A forward-only input stops reading the header at the audio.
		{"after data, forward", forwardInput(after), nil},
		{"none", randomInput(riffFile("RIFF", head, 200, data, nil)), nil},
	} {
		d := newDemuxer(t, tc.in, media.DemuxOptions{})
		if got := d.Streams()[0].Sampler; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Sampler = %+v, want %+v", tc.name, got, tc.want)
		}
	}

	info, err := media.Probe(t.Context(), bytes.NewReader(after))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Streams[0].Sampler; !reflect.DeepEqual(got, want) {
		t.Errorf("Probe: Sampler = %+v, want %+v", got, want)
	}
}

func TestSmplChunkShortAndOutOfRange(t *testing.T) {
	head := chunk("fmt ", fmtBody(1, 1, 8000, 16, 16, 0, 16))
	data := make([]byte, 20)
	for _, tc := range []struct {
		name string
		body []byte
		want *media.SamplerInfo
	}{
		{"shorter than the header", make([]byte, 20), nil},
		{"unity note above 127", smplBody(200), &media.SamplerInfo{UnityNote: -1}},
		// The count says one loop, but the chunk ends before it.
		{"cut loop", smplBody(60)[:36], &media.SamplerInfo{UnityNote: 60}},
	} {
		body := tc.body
		if tc.name == "cut loop" {
			body[28] = 1
		}
		file := riffFile("RIFF", head, 20, data, chunk("smpl", body))
		d := newDemuxer(t, randomInput(file), media.DemuxOptions{})
		if got := d.Streams()[0].Sampler; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Sampler = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
