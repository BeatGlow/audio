package asf_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func TestWMAProPlaybackMatchesFFmpeg(t *testing.T) {
	const name = "wma-pro-51-long"
	data := wmaFixture(t, name+".wma")
	if gotCodec, gotRate := probeSource(t, bytes.NewReader(data)); gotCodec != "wma" || gotRate != 44100 {
		t.Fatalf("source format = %q at %d Hz", gotCodec, gotRate)
	}
	decoder := openWMAFixture[float32](t, data)
	format := decoder.PCMFormat()
	want := audio.LayoutFromMask(6, 0x3f)
	if format.RateHz != 44100 || !slices.Equal(format.Layout, want) {
		t.Fatalf("PCM format = %+v", format)
	}
	compareWMA(t, decoder, wmaReference(t, name+".f32le.gz"), 0, len(want))
}

func TestWMAProLowRateExtensionIsUnsupported(t *testing.T) {
	data := wmaFixture(t, "wma-pro-low-rate.wma")
	_, err := media.NewReader[float32](t.Context(), bytes.NewReader(data))
	if !errors.Is(err, media.ErrUnsupported) || !strings.Contains(err.Error(), "low-bit-rate extension") {
		t.Fatalf("opening low-bit-rate WMA Pro returned %v", err)
	}
}

func TestWMALosslessPlaybackMatchesFFmpeg(t *testing.T) {
	for _, test := range []struct {
		name, digest        string
		rate, depth, frames int
		mask                uint32
	}{
		{name: "wma-lossless-16-trim", rate: 44100, depth: 16, frames: 15000, mask: 3, digest: "42cd095bc944e0168dfd51115d42db42fb9bcfbdfd85ecff353f281213a7972a"},
		{name: "wma-lossless-24-51", rate: 48000, depth: 24, frames: 8192, mask: 63, digest: "4ac35fd5e8890b6ccbc9fc3f97e590377347a9dee4febb8f2636c7257ef35648"},
	} {
		t.Run(test.name, func(t *testing.T) {
			decoder := openWMAFixture[int32](t, wmaFixture(t, test.name+".wma"))
			format := decoder.PCMFormat()
			if format.RateHz != test.rate || format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: test.depth}) ||
				!slices.Equal(format.Layout, audio.LayoutFromMask(len(format.Layout), test.mask)) {
				t.Fatalf("PCM format = %+v", format)
			}
			pcm := collectWMA(t, decoder)
			if pcm.Frames() != test.frames {
				t.Fatalf("decoded %d frames, want %d", pcm.Frames(), test.frames)
			}
			hash := sha256.New()
			var value [4]byte
			// FFmpeg writes native-depth samples in the high bits of s32le.
			for i := range pcm.Frames() {
				for _, ch := range pcm {
					binary.LittleEndian.PutUint32(value[:], uint32(ch[i])<<(32-test.depth))
					_, _ = hash.Write(value[:])
				}
			}
			if got := hex.EncodeToString(hash.Sum(nil)); got != test.digest {
				t.Fatalf("%d-bit PCM SHA-256 = %s, FFmpeg = %s", test.depth, got, test.digest)
			}
		})
	}
}

func TestWMAVoicePlaybackMatchesFFmpeg(t *testing.T) {
	for _, tc := range []struct {
		name         string
		rate, frames int
		corrupt      [][2]int
	}{
		{name: "wma-voice-8k", rate: 8000, frames: 31863},
		{name: "wma-voice-16k", rate: 16000, frames: 63727, corrupt: [][2]int{{49, 51}, {99, 101}, {109, 111}, {132, 132}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := wmaFixture(t, tc.name+".wma")
			if gotCodec, gotRate := probeSource(t, bytes.NewReader(data)); gotCodec != "wma" || gotRate != tc.rate {
				t.Fatalf("source format = %q at %d Hz", gotCodec, gotRate)
			}
			decoder := openWMAFixture[float32](t, data)
			format := decoder.PCMFormat()
			if format.RateHz != tc.rate || !slices.Equal(format.Layout, audio.MonoLayout) {
				t.Fatalf("PCM format = %+v", format)
			}
			reference := wmaReference(t, tc.name+".f32le.gz")
			if len(tc.corrupt) == 0 {
				compareWMA(t, decoder, reference, 0, 1)
				return
			}
			pcm := collectWMA(t, decoder)
			if pcm.Frames() != tc.frames {
				t.Fatalf("decoded %d frames, want %d", pcm.Frames(), tc.frames)
			}
			// FFmpeg's short carry buffer substitutes stale data for these
			// superframes. The final range also corrupts its sample count.
			// See testdata/wma-variants.md for the pinned fixture provenance.
			for i, sample := range pcm[0] {
				superframe := i / 480
				if slices.ContainsFunc(tc.corrupt, func(r [2]int) bool { return r[0] <= superframe && superframe <= r[1] }) {
					if !(math.Abs(float64(sample)) <= 1) {
						t.Fatalf("Voice frame %d in carry range = %g", i, sample)
					}
					continue
				}
				want := math.Float32frombits(binary.LittleEndian.Uint32(reference[4*i:]))
				if !(math.Abs(float64(sample-want)) <= 2e-4) {
					t.Fatalf("Voice frame %d = %g, FFmpeg = %g", i, sample, want)
				}
			}
		})
	}
}

func TestWMASeekMatchesSequentialDecode(t *testing.T) {
	for _, tc := range []struct {
		name string
		rate int
	}{
		{name: "wma-standard-reservoir"},
		{name: "wma-standard-v2", rate: 32000},
		{name: "wma-standard-variable-asf"},
		{name: "wma-pro-51-long"},
		{name: "wma-pro-low-rate"},
		{name: "wma-lossless-16-trim"},
		{name: "wma-voice-8k"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := wmaFixture(t, tc.name+".wma")
			if tc.name == "wma-pro-low-rate" {
				clear(data[278 : 278+2]) // Exercise only the supported base layer.
			}
			var options []media.ReaderOption
			if tc.rate != 0 {
				options = append(options, media.WithRateHz(tc.rate))
			}
			reference := collectWMA(t, openWMAFixture[float32](t, data, options...))
			decoder := openWMAFixture[float32](t, data, options...)
			seek, ok := decoder.(audio.FrameSeeker)
			if !ok {
				t.Fatal("decoder does not expose frame seeking")
			}
			for _, from := range []int{
				reference.Frames()*9/10 + 1, 71, reference.Frames()/2 + 17, 0, reference.Frames() - 46,
			} {
				if err := seek.SeekFrame(int64(from)); err != nil {
					t.Fatalf("seek to %d: %v", from, err)
				}
				const count = 31
				want := make(audio.Buffer[float32], len(reference))
				actual := make(audio.Buffer[float32], len(reference))
				for ch := range reference {
					want[ch] = reference[ch][from : from+count]
					actual[ch] = make([]float32, count)
				}
				if n, err := decoder.ReadFrames(actual); n != count || err != nil {
					t.Fatalf("read at %d returned %d frames, error %v", from, n, err)
				}
				for ch := range want {
					for i, v := range want[ch] {
						if actual[ch][i] != v {
							t.Fatalf("seek to %d produced %g instead of %g at offset %d, channel %d", from, actual[ch][i], v, i, ch)
						}
					}
				}
			}
			// Only a reader that knows the length rejects a seek past the end.
			if _, known := decoder.(audio.FrameCounter).FrameCount(); known && tc.rate == 0 {
				if err := seek.SeekFrame(int64(reference.Frames() + 1)); err == nil {
					t.Fatal("seek beyond EOF succeeded")
				}
				remaining := collectWMA(t, decoder)
				for ch := range remaining {
					if !slices.Equal(remaining[ch], reference[ch][reference.Frames()-15:]) {
						t.Fatalf("failed seek moved channel %d", ch)
					}
				}
			}
			if err := seek.SeekFrame(int64(reference.Frames())); err != nil {
				t.Fatal(err)
			}
			if _, err := decoder.NextBlock(); !errors.Is(err, io.EOF) {
				t.Fatalf("reading at EOF returned %v", err)
			}
		})
	}
}

func TestWMARepeatedSeekReusesPlaybackHistory(t *testing.T) {
	for _, name := range []string{
		"wma-standard-reservoir", "wma-standard-noise", "wma-standard-variable-asf",
		"wma-pro-51-long", "wma-lossless-16-trim", "wma-voice-8k",
	} {
		t.Run(name, func(t *testing.T) {
			input := &wmaSeekInput{Reader: bytes.NewReader(wmaFixture(t, name+".wma"))}
			decoder, err := media.NewReader[float32](t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			reference := collectWMA(t, decoder)
			seeker := decoder.(audio.FrameSeeker)
			frame := reference.Frames()*9/10 + 1

			if err := seeker.SeekFrame(int64(frame)); err != nil {
				t.Fatal(err)
			}
			first := collectWMA(t, decoder)
			input.bytesRead = 0
			if err := seeker.SeekFrame(int64(frame - 19)); err != nil {
				t.Fatal(err)
			}
			if name == "wma-pro-51-long" && input.bytesRead >= input.Size()*2/3 {
				t.Errorf("near-end seek reread %d of %d file bytes", input.bytesRead, input.Size())
			}
			second := collectWMA(t, decoder)
			for ch := range reference {
				if !slices.Equal(first[ch], reference[ch][frame:]) ||
					!slices.Equal(second[ch], reference[ch][frame-19:]) {
					t.Fatalf("seeking back after playback changed PCM on channel %d", ch)
				}
			}
		})
	}
}

type wmaSeekInput struct {
	*bytes.Reader
	bytesRead int64
}

func (r *wmaSeekInput) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.Reader.ReadAt(p, off)
	r.bytesRead += int64(n)
	return n, err
}

func openWMAFixture[T audio.Sample](t *testing.T, data []byte, options ...media.ReaderOption) media.Reader[T] {
	t.Helper()
	decoder, err := media.NewReader[T](t.Context(), bytes.NewReader(data), options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	return decoder
}

func collectWMA[T audio.Sample](t *testing.T, decoder media.Reader[T]) audio.Buffer[T] {
	t.Helper()
	pcm := make(audio.Buffer[T], len(decoder.PCMFormat().Layout))
	for {
		block, err := decoder.NextBlock()
		for ch, plane := range block {
			pcm[ch] = append(pcm[ch], plane...)
		}
		if errors.Is(err, io.EOF) {
			return pcm
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}
func TestWMAProSupplementalPayloadMatchesMicrosoftBaseDecoder(t *testing.T) {
	const name = "wma-pro-base-with-payload"
	data := wmaFixture(t, "wma-pro-low-rate.wma")
	// Clear only the enhancement selector. All coded audio and its
	// supplemental tile payloads remain in the original ASF objects.
	const selectorOffset = 278
	if selector := binary.LittleEndian.Uint16(data[selectorOffset:]); selector != 0x20c6 {
		t.Fatalf("WMA Pro fixture selector = %#04x", selector)
	}
	binary.LittleEndian.PutUint16(data[selectorOffset:], 0)
	decoder := openWMAFixture[int16](t, data)
	pcm := collectWMA(t, decoder)
	if pcm.Frames() != 49152 || len(pcm) != 2 {
		t.Fatalf("decoded %d frames with %d channels, want 49152 stereo frames", pcm.Frames(), len(pcm))
	}
	reference := wmaReference(t, name+".s16le.gz")
	if len(reference) != 4*pcm.Frames() {
		t.Fatal("Microsoft PCM reference has an unexpected size")
	}
	for frame := range pcm.Frames() {
		for ch := range pcm {
			want := int16(binary.LittleEndian.Uint16(reference[4*frame+2*ch:]))
			if diff := int(pcm[ch][frame]) - int(want); diff < -1 || diff > 1 {
				t.Fatalf("frame %d channel %d = %d, Microsoft decoder = %d", frame, ch, pcm[ch][frame], want)
			}
		}
	}
}

func TestWMAProSupplementalPayloadCannotCrossFrame(t *testing.T) {
	data := wmaFixture(t, "wma-pro-low-rate.wma")
	clear(data[278 : 278+2]) // Base decoder with supplemental payloads still present.
	const firstBlock = 1727
	// The escaped length uses a four-bit width followed by its value.
	// Set both fields to their maximum without touching the next tile.
	for bit := 78; bit < 97; bit++ {
		data[firstBlock+bit/8] |= 1 << (7 - bit%8)
	}
	decoder := openWMAFixture[float32](t, data)
	block, err := decoder.NextBlock()
	if !errors.Is(err, io.ErrUnexpectedEOF) || block.Frames() != 0 {
		t.Fatalf("oversized tile payload returned %d frames and %v", block.Frames(), err)
	}
}
