package aiff_test

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/aiff"
)

func be16(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }

// instBody is an INST chunk payload, as AIFF 1.3 lays it out.
func instBody(base int8, sustainMode, begin, end int) []byte {
	b := []byte{
		byte(base), // baseNote
		0,          // detune, cents
		0, 127,     // lowNote, highNote
		1, 127, // lowVelocity, highVelocity
	}
	b = append(b, be16(0)...)           // gain, dB
	b = append(b, be16(sustainMode)...) // sustainLoop.playMode: 0 none, 1 forward, 2 forward and backward
	b = append(b, be16(begin)...)       // sustainLoop.beginLoop: marker ID
	b = append(b, be16(end)...)         // sustainLoop.endLoop: marker ID
	b = append(b, be16(0)...)           // releaseLoop.playMode: none
	b = append(b, be16(0)...)           // releaseLoop.beginLoop
	return append(b, be16(0)...)        // releaseLoop.endLoop
}

// markBody is a MARK chunk payload: a count, then each marker's ID,
// position in frames and name as a Pascal string padded to even length.
func markBody() []byte {
	b := be16(2)                                             // numMarkers
	b = append(b, be16(1)...)                                // id
	b = append(b, binary.BigEndian.AppendUint32(nil, 10)...) // position
	b = append(b, 3, 'b', 'e', 'g')                          // "beg", 4 bytes, even
	b = append(b, be16(2)...)                                // id
	b = append(b, binary.BigEndian.AppendUint32(nil, 90)...) // position
	return append(b, 2, 'e', 'n', 0)                         // "en" and a pad byte
}

func beChunk(id string, body []byte) []byte {
	out := append([]byte(id), binary.BigEndian.AppendUint32(nil, uint32(len(body)))...)
	out = append(out, body...)
	if len(body)%2 != 0 {
		out = append(out, 0)
	}
	return out
}

func TestSamplerChunks(t *testing.T) {
	f := signedFormat(8000, audio.MonoLayout, 16)
	var base bytes.Buffer
	if err := newEncode(t.Context(), &base, aiff.Container{}, "pcm-s16be", f, signal[int32](f, 100), media.WithFrameCount(100)); err != nil {
		t.Fatal(err)
	}
	with := func(chunks ...[]byte) []byte {
		out := bytes.Clone(base.Bytes())
		for _, c := range chunks {
			out = append(out, c...)
		}
		binary.BigEndian.PutUint32(out[4:], uint32(len(out)-8))
		return out
	}
	for _, tc := range []struct {
		name string
		file []byte
		want *media.SamplerInfo
	}{
		{"forward", with(beChunk("INST", instBody(67, 1, 1, 2)), beChunk("MARK", markBody())),
			&media.SamplerInfo{UnityNote: 67, Loops: []media.Loop{{Start: 10, End: 90, Mode: media.LoopForward}}}},
		{"forward and backward", with(beChunk("MARK", markBody()), beChunk("INST", instBody(60, 2, 1, 2))),
			&media.SamplerInfo{UnityNote: 60, Loops: []media.Loop{{Start: 10, End: 90, Mode: media.LoopAlternating}}}},
		{"no loop", with(beChunk("INST", instBody(60, 0, 1, 2)), beChunk("MARK", markBody())),
			&media.SamplerInfo{UnityNote: 60}},
		{"end before begin", with(beChunk("INST", instBody(60, 1, 2, 1)), beChunk("MARK", markBody())),
			&media.SamplerInfo{UnityNote: 60}},
		{"no markers", with(beChunk("INST", instBody(-1, 1, 1, 2))), &media.SamplerInfo{UnityNote: -1}},
		{"no INST", with(beChunk("MARK", markBody())), nil},
	} {
		info, err := media.Probe(t.Context(), bytes.NewReader(tc.file))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := info.Streams[0].Sampler; !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Sampler = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
