package audio_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aiff"
	aiffHeader "github.com/BeatGlow/audio/codec/aiff/header"
	waveHeader "github.com/BeatGlow/audio/codec/wave/header"
	"github.com/BeatGlow/audio/internal/iffchunks"
)

func TestAIFFPackedPCMRetainsExactValidDepth(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec audio.EncoderSpec
	}{
		{name: "AIFF", spec: aiff.PCM{}},
		{name: "AIFF-C", spec: aiff.AIFC{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := streamFormat(48000, audio.MonoLayout, audio.SignedPCM, 20)
			input := audio.Buffer[int32]{{-0x80000, 1, 0x7ffff}}
			var file bytes.Buffer
			encodeTestPCM(t, &file, tc.spec, format, input, audio.WithEncodeFrameCount(3))
			order := binary.BigEndian
			if comm := iffPayload(t, file.Bytes(), order, "COMM"); order.Uint16(comm[6:]) != 20 {
				t.Fatalf("COMM lost the 20-bit depth: %x", comm)
			}
			samples := iffPayload(t, file.Bytes(), order, "SSND")[8:]
			if expected := []byte{0x80, 0, 0, 0, 0, 0x10, 0x7f, 0xff, 0xf0}; !bytes.Equal(samples, expected) {
				t.Fatalf("stored 20-bit PCM = %x, want %x", samples, expected)
			}
			checkIFFDecode(t, file.Bytes(), format, input)
		})
	}
}

func TestAIFCG711WritesITUCodewordsAndReadsLegacyIdentifiers(t *testing.T) {
	input := audio.Buffer[int16]{{-32768, 0, 32767}}
	for _, tc := range []struct {
		name        string
		compression aiff.Compression
		codec       string
		wire        []byte
		pcm         []int16
	}{
		{name: "A-law", compression: aiff.ALaw, codec: waveHeader.ALawIdentifier,
			wire: []byte{0x2a, 0xd5, 0xaa}, pcm: []int16{-32256, 8, 32256}},
		{name: "mu-law", compression: aiff.MuLaw, codec: waveHeader.MuLawIdentifier,
			wire: []byte{0, 0xff, 0x80}, pcm: []int16{-32124, 0, 32124}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := streamFormat(8000, audio.MonoLayout, audio.SignedPCM, 16)
			var file bytes.Buffer
			encodeTestPCM(t, &file, aiff.AIFC{Compression: tc.compression}, format, input,
				audio.WithEncodeFrameCount(3))
			order := binary.BigEndian
			comm := iffPayload(t, file.Bytes(), order, "COMM")
			sound := iffPayload(t, file.Bytes(), order, "SSND")
			if order.Uint32(comm[2:]) != 3 || order.Uint16(comm[6:]) != 16 ||
				string(comm[18:22]) != string(tc.compression) || !bytes.Equal(sound[8:], tc.wire) {
				t.Fatalf("G.711 COMM = %x, SSND = %x", comm, sound)
			}
			if gotCodec, gotRate := audio.ReadSourceFormat(bytes.NewReader(file.Bytes())); gotCodec != tc.codec || gotRate != 8000 {
				t.Fatalf("G.711 source format = %q at %d Hz, want %s at 8000 Hz", gotCodec, gotRate, tc.codec)
			}
			checkIFFDecode(t, file.Bytes(), format, audio.Buffer[int16]{tc.pcm})
			copy(comm[18:22], bytes.ToUpper(comm[18:22]))
			checkIFFDecode(t, file.Bytes(), format, audio.Buffer[int16]{tc.pcm})
		})
	}
}

func TestAIFCIMA4PaddedPacketAndFrameSeek(t *testing.T) {
	const frames, decodedFrames, groupBytes = 65, 128, 68
	format := streamFormat(8000, audio.StereoLayout, audio.SignedPCM, 16)
	input := audio.Buffer[int16]{make([]int16, frames), make([]int16, frames)}
	for i := range frames {
		input[0][i] = 4096 + 32*int16(i)
		input[1][i] = -4096 - 24*int16(i)
	}

	spec := aiff.AIFC{Compression: aiff.IMA4}
	var output bytes.Buffer
	encodeTestPCM(t, &output, spec, format, input, audio.WithEncodeFrameCount(frames))
	wire := output.Bytes()
	order := binary.BigEndian
	comm := iffPayload(t, wire, order, "COMM")
	data := iffPayload(t, wire, order, "SSND")[8:]
	if string(comm[18:22]) != "ima4" || order.Uint32(comm[2:]) != 2 || len(data) != 2*groupBytes {
		t.Fatalf("IMA4 COMM = %x, SSND has %d sound bytes", comm, len(data))
	}
	if gotCodec, gotRate := audio.ReadSourceFormat(bytes.NewReader(wire)); gotCodec != aiffHeader.Identifier || gotRate != 8000 {
		t.Fatalf("IMA4 source format = %q at %d Hz, want IMA4 at 8000 Hz", gotCodec, gotRate)
	}

	stream, err := os.Create(filepath.Join(t.TempDir(), "seek.aifc"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	encoder, err := audio.NewEncoder[int16](t.Context(), stream, spec, format)
	if err != nil {
		t.Fatal(err)
	}
	for _, batch := range []audio.Buffer[int16]{{input[0][:17], input[1][:17]}, {input[0][17:], input[1][17:]}} {
		if n, err := encoder.WriteFrames(batch); n != batch.Frames() || err != nil {
			t.Fatalf("write accepted %d of %d frames with %v", n, batch.Frames(), err)
		}
	}
	if err := encoder.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(stream)
	if err != nil || !bytes.Equal(got, wire) {
		t.Fatalf("seekable output differs from forward-only output (%v)", err)
	}

	d, err := audio.NewDecoder[int16](t.Context(), bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if got := d.PCMFormat(); !got.Equal(format) {
		t.Fatalf("decoded format = %+v, want %+v", got, format)
	}
	counter, ok := d.(audio.FrameCounter)
	if !ok {
		t.Fatal("IMA4 decoder does not expose its frame count")
	}
	if count, known := counter.FrameCount(); !known || count != decodedFrames {
		t.Fatalf("decoded frame count = %d, known=%v", count, known)
	}
	decoded := audio.Buffer[int16]{make([]int16, decodedFrames+1), make([]int16, decodedFrames+1)}
	if n, err := d.ReadFrames(decoded); n != decodedFrames || !errors.Is(err, io.EOF) {
		t.Fatalf("read %d frames with %v, want %d frames and EOF", n, err, decodedFrames)
	}
	for ch, plane := range decoded {
		for i, sample := range plane[:64] {
			want := input[ch][i]
			if delta := int(sample) - int(want); delta < -128 || delta > 128 {
				t.Fatalf("channel %d frame %d decoded to %d, want within 128 of %d", ch, i, sample, want)
			}
		}
	}
	seeker, ok := d.(audio.FrameSeeker)
	if !ok {
		t.Fatal("IMA4 decoder does not support frame seeking")
	}
	if err := seeker.SeekFrame(65); err != nil {
		t.Fatal(err)
	}
	afterSeek := audio.Buffer[int16]{make([]int16, decodedFrames-65), make([]int16, decodedFrames-65)}
	if n, err := d.ReadFrames(afterSeek); n != decodedFrames-65 || err != nil {
		t.Fatalf("read after seek = %d frames, %v", n, err)
	}
	for ch := range decoded {
		if !slices.Equal(afterSeek[ch], decoded[ch][65:decodedFrames]) {
			t.Fatalf("channel %d seek changed the padded packet", ch)
		}
	}
}

func TestAIFCIMA4ReadsPublishedPredictorExampleAndRejectsBadIndex(t *testing.T) {
	order := binary.BigEndian
	common := []byte{
		0, 1, 0, 0, 0, 1, 0, 16,
		0x40, 0x0b, 0xfa, 0, 0, 0, 0, 0, 0, 0, // 8000 Hz
		'i', 'm', 'a', '4', 0, 0,
	}
	sound := make([]byte, 8+34)
	// IMA recommended practices, Appendix D, section 6.2. The signed
	// predictor starts at 0x8700 and code 3 at index 24 produces 0x873f.
	sound[8], sound[9], sound[10] = 0x87, 24, 0x13
	file := iffchunks.AppendChunk([]byte("FORM\x00\x00\x00\x00AIFC"), order, "FVER", []byte{0xa2, 0x80, 0x51, 0x40})
	file = iffchunks.AppendChunk(file, order, "COMM", common)
	file = iffchunks.AppendChunk(file, order, "SSND", sound)
	order.PutUint32(file[4:], uint32(len(file)-8))

	decode := func(data []byte) (int, []int16, error) {
		t.Helper()
		d, err := audio.NewDecoder[int16](t.Context(), bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		out := audio.Buffer[int16]{make([]int16, 2)}
		n, err := d.ReadFrames(out)
		return n, out[0], err
	}
	n, pcm, err := decode(file)
	if n != 2 || err != nil || !slices.Equal(pcm, []int16{-30913, -30889}) {
		t.Fatalf("reference nibbles decoded to %v, n=%d, err=%v", pcm, n, err)
	}
	iffPayload(t, file, order, "SSND")[9] = 89
	if n, _, err := decode(file); n != 0 || err == nil {
		t.Fatalf("IMA4 packet with bad index accepted %d frames with %v", n, err)
	}
}
