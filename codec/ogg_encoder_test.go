package codec_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/flac"
	"github.com/BeatGlow/audio/codec/opus"
	"github.com/BeatGlow/audio/tag"
)

func TestOggOpusPresentsTheExactInputDuration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                   string
		rate, channels, frames int
	}{
		{name: "empty", rate: 8000, channels: 1},
		{name: "one sample", rate: 12000, channels: 1, frames: 1},
		{name: "exact packet duration", rate: 48000, channels: 2, frames: 960},
		{name: "tail and delay span two packets", rate: 16000, channels: 2, frames: 319},
		{name: "5.1 across several pages", rate: 24000, channels: 6, frames: 18001},
		{name: "7.1 with a one-sample tail", rate: 48000, channels: 8, frames: 1921},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format := audio.Format{
				RateHz: tc.rate, Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
				Layout: audio.LayoutFromMask(tc.channels, 0),
			}
			var output bytes.Buffer
			metadata := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Exact length"}}}, nil)
			enc, err := audio.NewEncoder[float32](t.Context(), &output, opus.Ogg{}, format,
				audio.WithEncodeFrameCount(int64(tc.frames)), audio.WithEncodeMetadata(metadata))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = enc.Abort() })
			for start := 0; start < tc.frames; {
				count := min(193, tc.frames-start)
				block := make(audio.Buffer[float32], tc.channels)
				for ch, speaker := range format.Layout {
					block[ch] = make([]float32, count)
					// Keep the signal on front center to check surround plane order.
					if tc.channels <= 2 || speaker == audio.FrontCenter {
						for i := range block[ch] {
							block[ch][i] = float32(0.5 * math.Sin(2*math.Pi*440*float64(start+i)/float64(tc.rate)))
						}
					}
				}
				if n, err := enc.WriteFrames(block); err != nil || n != count {
					t.Fatalf("WriteFrames accepted %d of %d frames: %v", n, count, err)
				}
				start += count
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			pages := encodedOggPages(t, output.Bytes())
			head := pages[0].body
			preSkip := int64(binary.LittleEndian.Uint16(head[10:12]))
			wantFrames := tc.frames * (48000 / tc.rate)
			end := pages[len(pages)-1]
			if string(head[:8]) != "OpusHead" || int(binary.LittleEndian.Uint32(head[12:16])) != tc.rate ||
				preSkip <= 0 || end.granule != preSkip+int64(wantFrames) || end.flags&4 == 0 {
				t.Fatalf("invalid OpusHead or end position: pre-skip %d, granule %d, flags %x", preSkip, end.granule, end.flags)
			}

			dec, err := audio.NewDecoder[float32](t.Context(), &output)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			if title := dec.Metadata().Title(); title != "Exact length" {
				t.Errorf("title = %q", title)
			}
			outFormat := dec.PCMFormat()
			decoded := make(audio.Buffer[float32], tc.channels)
			for ch := range decoded {
				decoded[ch] = make([]float32, wantFrames+1)
			}
			if n, err := dec.ReadFrames(decoded); n != wantFrames || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames with %v, want %d and EOF", n, err, wantFrames)
			}
			if tc.channels > 2 {
				for ch, speaker := range outFormat.Layout {
					var energy float64
					for _, value := range decoded[ch][:wantFrames] {
						energy += float64(value * value)
					}
					mean := energy / float64(wantFrames)
					if speaker == audio.FrontCenter && mean < 0.05 || speaker != audio.FrontCenter && mean > 0.001 {
						t.Errorf("speaker %s has unexpected mean signal power %g", speaker, mean)
					}
				}
			}
		})
	}
}

func TestOggFLACPreservesPCMAndMetadataAcrossPages(t *testing.T) {
	t.Parallel()
	mappedLayout := audio.Layout{
		audio.FrontLeft, audio.FrontRight, audio.BackLeft, audio.BackRight,
		audio.SideLeft, audio.SideRight, audio.TopBackLeft, audio.TopBackRight,
	}
	for _, tc := range []struct {
		name          string
		frames, bits  int
		layout        audio.Layout
		reversePlanes bool
	}{
		{name: "empty", bits: 24, layout: audio.MonoLayout},
		{name: "continued headers and audio with a one-sample tail",
			frames: 8193, bits: 24, layout: audio.Surround71Layout},
		{name: "32-bit audio with mapped speakers and reordered input",
			frames: 4097, bits: 32, layout: mappedLayout, reversePlanes: true},
		{name: "19-bit audio restores mixed speakers and discrete labels",
			frames: 4097, bits: 19, layout: audio.Layout{"guide", audio.FrontRight, "click", audio.FrontLeft}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channels := len(tc.layout)
			inputLayout := slices.Clone(tc.layout)
			if tc.reversePlanes {
				slices.Reverse(inputLayout)
			}
			format := audio.Format{
				RateHz: 44100, Layout: inputLayout,
				Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: tc.bits},
			}
			var metadata tag.Metadata
			if tc.frames != 0 {
				metadata = tag.NewMetadata([]tag.SourceTag{
					{Key: tag.Title, Values: []string{strings.Repeat("T", 70000)}},
					{Key: tag.DiscNumber, Namespace: "vorbis", Name: "DISCNUMBER", Values: []string{"2/3"}},
				}, nil)
			}
			var output bytes.Buffer
			enc, err := audio.NewEncoder[int32](t.Context(), &output, flac.Ogg{}, format, audio.WithEncodeMetadata(metadata))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = enc.Abort() })
			rng := rand.New(rand.NewPCG(729, 42))
			src := make(audio.Buffer[int32], channels)
			for ch := range src {
				src[ch] = make([]int32, tc.frames)
				for i := range src[ch] {
					src[ch][i] = int32(int64(rng.Uint32()>>(32-tc.bits)) - 1<<(tc.bits-1))
				}
			}
			if n, err := enc.WriteFrames(src); err != nil || n != tc.frames {
				t.Fatalf("WriteFrames accepted %d of %d frames: %v", n, tc.frames, err)
			}
			if err := enc.Close(); err != nil {
				t.Fatal(err)
			}
			pages := encodedOggPages(t, output.Bytes())
			end := pages[len(pages)-1]
			if len(pages[0].body) != 51 || pages[1].body[0]&0x7f != 4 ||
				end.granule != int64(tc.frames) || end.flags&4 == 0 {
				t.Fatalf("invalid Ogg FLAC headers or end page: granule %d, flags %x", end.granule, end.flags)
			}
			if tc.frames != 0 && !slices.ContainsFunc(pages, func(p oggPageBytes) bool { return p.flags&1 != 0 }) {
				t.Fatal("no continuation pages for oversized FLAC packets")
			}
			dec, err := audio.NewDecoder[int32](t.Context(), &output)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			wantFormat := format
			wantFormat.Layout = tc.layout
			if got := dec.PCMFormat(); !got.Equal(wantFormat) {
				t.Errorf("decoded format = %+v, want %+v", got, wantFormat)
			}
			if title := dec.Metadata().Title(); title != metadata.Title() {
				t.Errorf("decoded title length = %d, want %d", len(title), len(metadata.Title()))
			}
			if count := dec.Metadata().DiscCount(); count != metadata.DiscCount() {
				t.Errorf("decoded disc count = %d, want %d", count, metadata.DiscCount())
			}
			dst := make(audio.Buffer[int32], channels)
			for ch := range dst {
				dst[ch] = make([]int32, tc.frames+1)
			}
			if n, err := dec.ReadFrames(dst); n != tc.frames || !errors.Is(err, io.EOF) {
				t.Fatalf("decoded %d frames with %v, want %d and EOF", n, err, tc.frames)
			}
			for ch, speaker := range tc.layout {
				input := slices.Index(format.Layout, speaker)
				if !slices.Equal(dst[ch][:tc.frames], src[input]) {
					t.Errorf("decoded speaker %s differs from input plane %d", speaker, input)
				}
			}
		})
	}
}

func TestOggWriterTerminatesPacketThatExactlyFillsAPage(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	writer := ogg.NewWriter(&output)
	if err := writer.WritePacket([]byte("identification"), 0); err != nil {
		t.Fatal(err)
	}
	packet := bytes.Repeat([]byte{0xB3}, 255*255)
	if err := writer.WritePacket(packet, 4096); err != nil {
		t.Fatal(err)
	}
	if err := writer.Finish(); err != nil {
		t.Fatal(err)
	}
	pages := encodedOggPages(t, output.Bytes())
	if len(pages) != 3 || pages[0].flags != 2 || pages[1].flags != 0 ||
		pages[1].granule != -1 || !bytes.Equal(pages[1].body, packet) ||
		pages[2].flags != 5 || pages[2].granule != 4096 || !bytes.Equal(pages[2].laces, []byte{0}) {
		t.Fatal("the packet needs a continued EOS page with a zero-length terminating segment")
	}
}

type oggPageBytes struct {
	flags   byte
	granule int64
	laces   []byte
	body    []byte
}

func encodedOggPages(t *testing.T, stream []byte) []oggPageBytes {
	t.Helper()
	var pages []oggPageBytes
	var serial uint32
	for len(stream) != 0 {
		if len(stream) < 27 || string(stream[:4]) != "OggS" || stream[4] != 0 {
			t.Fatal("invalid Ogg page header")
		}
		gotSerial := binary.LittleEndian.Uint32(stream[14:18])
		seq := binary.LittleEndian.Uint32(stream[18:22])
		if len(pages) == 0 {
			serial = gotSerial
		}
		if gotSerial != serial || seq != uint32(len(pages)) {
			t.Fatalf("unexpected Ogg page serial %d or sequence %d", gotSerial, seq)
		}
		bodyStart := 27 + int(stream[26])
		if len(stream) < bodyStart {
			t.Fatal("truncated Ogg lacing table")
		}
		laces := stream[27:bodyStart]
		end := bodyStart
		for _, n := range laces {
			end += int(n)
		}
		if len(stream) < end {
			t.Fatal("truncated Ogg page body")
		}
		// Verify the on-wire checksum independently of the production lookup table.
		var crc uint32
		for i, data := range stream[:end] {
			if i >= 22 && i < 26 {
				data = 0
			}
			crc ^= uint32(data) << 24
			for range 8 {
				if crc&0x80000000 == 0 {
					crc <<= 1
				} else {
					crc = crc<<1 ^ 0x04c11db7
				}
			}
		}
		if binary.LittleEndian.Uint32(stream[22:26]) != crc {
			t.Fatalf("invalid CRC on Ogg page %d", seq)
		}
		pages = append(pages, oggPageBytes{
			flags: stream[5], granule: int64(binary.LittleEndian.Uint64(stream[6:14])),
			laces: laces, body: stream[bodyStart:end],
		})
		stream = stream[end:]
	}
	return pages
}
