package ape_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	apestream "github.com/BeatGlow/audio/codec/ape/bitstream"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/tag"
)

func TestAPESeekMatchesVendorAcrossPCMProfiles(t *testing.T) {
	for _, tc := range []struct {
		name   string
		depth  int
		seek   int64
		hash   string
		prefix []byte
	}{
		{name: "surround7-24", depth: 24, seek: 7, hash: "d371b7fe3f0e49b611857f8e2b2badb94d6b9d964f41654c88bc23e8e1e70fea", prefix: []byte("\x64\xed\x84\x0f\xae\x01\x5b\x9e\xb3\x22\x0f\xf8\xab\xbf\x71\x9e")},
		{name: "rail32", depth: 32, seek: 4999, hash: "77580eb4931d68eb9a3d94950594b3c4b3094dfe03f1ffce5b374a0088f72d88", prefix: []byte("\xff\xff\xff\x7f\x00\x00\x00\x80")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoder := newDecoder(t, bytes.NewReader(readAPEFixture(t, tc.name)))
			if tc.name == "surround7-24" {
				layout := audio.Layout{audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.Subwoofer, audio.BackCenter, audio.SideLeft, audio.SideRight}
				if got := decoder.PCMFormat().Layout; !slices.Equal(got, layout) {
					t.Fatalf("layout = %v, want %v", got, layout)
				}
			}
			block, err := decoder.NextBlock()
			if err != nil {
				t.Fatal(err)
			}
			if digest := fmt.Sprintf("%x", sha256.Sum256(appendPCM(nil, block, tc.depth))); digest != tc.hash {
				t.Fatalf("decoded PCM SHA-256 = %s, want %s", digest, tc.hash)
			}
			if err := decoder.(audio.FrameSeeker).SeekFrame(tc.seek); err != nil {
				t.Fatal(err)
			}
			block, err = decoder.NextBlock()
			if err != nil {
				t.Fatal(err)
			}
			got := appendPCM(nil, block, tc.depth)
			if !bytes.HasPrefix(got, tc.prefix) {
				t.Fatalf("PCM at %d = %x, want prefix %x", tc.seek, got[:min(len(got), len(tc.prefix))], tc.prefix)
			}
		})
	}
}

func TestAPEFloatPreservesIEEEBitsThroughSeeking(t *testing.T) {
	for _, version := range []uint16{3990, 4110} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			fixture := readAPEFixture(t, "float-stereo")
			binary.LittleEndian.PutUint16(fixture[4:], version)
			decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(fixture))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			if got := decoder.PCMFormat().Encoding; got != (audio.Encoding{Kind: audio.FloatPCM, Bits: 32}) {
				t.Fatalf("encoding = %+v, want float32", got)
			}
			block, err := decoder.NextBlock()
			if err != nil {
				t.Fatal(err)
			}
			var raw []byte
			for i := range block.Frames() {
				for _, plane := range block {
					raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(plane[i]))
				}
			}
			const want = "f1d9196299206afbc45d3a594bc9ce1185e9c2fb93d0e3af2deb2d8e635d47a9"
			if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != want {
				t.Fatalf("float PCM SHA-256 = %s, want %s", got, want)
			}
			if err := decoder.(audio.FrameSeeker).SeekFrame(7); err != nil {
				t.Fatal(err)
			}
			block, err = decoder.NextBlock()
			if err != nil {
				t.Fatal(err)
			}
			if left, right := math.Float32bits(block[0][0]), math.Float32bits(block[1][0]); left != 0x00800000 || right != 0x007fffff {
				t.Fatalf("frame 7 bits = (%08x, %08x), want minimum normal and maximum subnormal", left, right)
			}
		})
	}
}

func TestAPELegacyVersionsRestoreTheOriginalPCM(t *testing.T) {
	for _, version := range []int{3930, 3940, 3950, 3960, 3970, 3980} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			decoder := newDecoder(t, bytes.NewReader(readAPEFixture(t, fmt.Sprintf("synthetic%d", version))))
			block, err := decoder.NextBlock()
			if err != nil {
				t.Fatal(err)
			}
			const frames = 37
			if block.Frames() != frames {
				t.Fatalf("decoded %d frames, want %d", block.Frames(), frames)
			}
			for i, sample := range block[0] {
				want := int32((i*73^i*i*11)%853 - 430)
				if sample != want {
					t.Fatalf("sample %d = %d, want %d", i, sample, want)
				}
			}
		})
	}
}

func TestAPESeekIntoBitAlignedFrame(t *testing.T) {
	// The fixtures share PCM. Their second compressed frames start
	// partway through a word, using either a CRC or a legacy sample sum.
	want := []int32{1, 0, -1, 1, 31, -17, 0, 15, 0, -12, 1, 1, 5, 0, 0, 4}
	for _, name := range []string{"archive3800-fast-seek", "archive2100-fast-seek", "synthetic3700-high-seek"} {
		t.Run(name, func(t *testing.T) {
			decoder := newDecoder(t, bytes.NewReader(readAPEFixture(t, name)))
			seeker := decoder.(audio.FrameSeeker)
			for _, frame := range []int{9212, 9216, 9218, 9213} {
				if err := seeker.SeekFrame(int64(frame)); err != nil {
					t.Fatal(err)
				}
				expected := want[frame-9212:]
				got := make([]int32, len(expected))
				n, err := decoder.ReadFrames(audio.Buffer[int32]{got})
				if err != nil || n != len(expected) || !slices.Equal(got, expected) {
					t.Fatalf("seek to %d returned %d frames %v, error %v, want %v", frame, n, got, err, expected)
				}
			}
		})
	}
}

func TestAPEArchivedSilenceFrames(t *testing.T) {
	for _, tc := range []struct {
		name     string
		boundary int64
		total    int64
	}{
		{name: "synthetic3891-silence", boundary: 9216, total: 10000},
		{name: "synthetic3920-implicit-silence", boundary: 73728, total: 73745},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoder := newDecoder(t, bytes.NewReader(readAPEFixture(t, tc.name)))
			if count, known := decoder.(audio.FrameCounter).FrameCount(); !known || count != tc.total {
				t.Fatalf("frame count = (%d, %t), want (%d, true)", count, known, tc.total)
			}
			for _, frame := range []int64{0, tc.boundary - 3, tc.boundary, tc.boundary + 2} {
				if err := decoder.(audio.FrameSeeker).SeekFrame(frame); err != nil {
					t.Fatal(err)
				}
				var samples [15]int32
				n, err := decoder.ReadFrames(audio.Buffer[int32]{samples[:]})
				if err != nil || n != len(samples) || samples != ([15]int32{}) {
					t.Fatalf("seek to %d returned %d frames %v, error %v, want 15 zero samples", frame, n, samples, err)
				}
			}
		})
	}
}

func TestAPESeekCrossesTheFourGiBOffsetWrap(t *testing.T) {
	original := readAPEFixture(t, "normal16-seek")
	le := binary.LittleEndian
	table := le.Uint32(original[8:]) + le.Uint32(original[12:])
	first := le.Uint32(original[table:])
	second := le.Uint32(original[table+4:])
	const newEntryBytes = 4
	header := slices.Concat(original[:table+8], make([]byte, newEntryBytes), original[table+8:first])
	newFirst := uint32(len(header))
	const nearWrap = 1<<32 - 8
	audioBytes := le.Uint64(original[24:])
	le.PutUint32(header[16:], 3*4)
	le.PutUint32(header[64:], 3)
	le.PutUint64(header[24:], nearWrap+audioBytes-uint64(newFirst))
	le.PutUint32(header[table:], newFirst)
	le.PutUint32(header[table+4:], nearWrap)
	le.PutUint32(header[table+8:], uint32((uint64(nearWrap)+uint64(second-first))&math.MaxUint32))

	// The first entry exists only to place the two real compressed frames
	// at the wrap. A sparse file keeps this regression test small on disk.
	file, err := os.Create(filepath.Join(t.TempDir(), "wrapped.ape"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if _, err := file.WriteAt(header, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteAt(original[first:], nearWrap); err != nil {
		t.Fatal(err)
	}
	decoder := newDecoder(t, file)
	if err := decoder.(audio.FrameSeeker).SeekFrame(2*73728 - 2); err != nil {
		t.Fatal(err)
	}
	block := audio.Buffer[int32]{make([]int32, 4), make([]int32, 4)}
	n, err := decoder.ReadFrames(block)
	if err != nil || n != 4 ||
		!slices.Equal(block[0], []int32{0, 0, 17025, 23113}) ||
		!slices.Equal(block[1], []int32{0, 0, -25998, -8937}) {
		t.Fatalf("seek across wrap returned %d frames %v, error %v", n, block, err)
	}
}

func TestAPEReadsArtworkAndLegacyTagsAfterAnID3Prefix(t *testing.T) {
	// An empty ID3v2.3 tag moves the APE magic without changing its seeks.
	data := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), readAPEFixture(t, "fast8")...)
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		version uint32
		title   []byte
		artwork bool
	}{
		{version: 1000, title: []byte("Caf\xe9")},
		{version: 2000, title: []byte("Café"), artwork: true},
	} {
		t.Run(fmt.Sprint(tc.version), func(t *testing.T) {
			items := appendAPETestItem(nil, "Title", 0, tc.title)
			count := uint32(1)
			if tc.artwork {
				items = appendAPETestItem(items, "Cover Art (Front)", 2, append([]byte("cover.png\x00"), pngBytes.Bytes()...))
				count++
			}
			footer := make([]byte, 32)
			copy(footer, "APETAGEX")
			le := binary.LittleEndian
			le.PutUint32(footer[8:], tc.version)
			le.PutUint32(footer[12:], uint32(len(items)+len(footer)))
			le.PutUint32(footer[16:], count)
			id3 := make([]byte, 128)
			copy(id3, "TAG")
			copy(id3[33:], "ID3 artist")
			source := bytes.NewReader(slices.Concat(data, items, footer, id3))
			if got := codec.ReadSourceFormat(source); got.Codec != apestream.Identifier {
				t.Fatalf("format = %+v, want APE", got)
			}
			decoder := newDecoder(t, source)
			if got := decoder.(audio.RegisteredFormatSource).RegisteredFormat(); got != apestream.Identifier {
				t.Fatalf("registered format = %q, want APE", got)
			}
			if _, err := decoder.NextBlock(); err != nil {
				t.Fatal(err)
			}
			meta := decoder.Metadata()
			if meta.Title() != "Café" || !slices.Equal(meta.Artists(), []string{"ID3 artist"}) {
				t.Fatalf("title = %q, artist = %v", meta.Title(), meta.Artists())
			}
			if !tc.artwork {
				return
			}
			art := meta.Artwork()
			if len(art) != 1 || art[0].Role != tag.ArtworkFront || art[0].MIMEType != "image/png" {
				t.Fatalf("front cover = %+v", art)
			}
			reader, err := art[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reader.Close() }()
			if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, pngBytes.Bytes()) {
				t.Fatalf("cover = %d bytes, error %v", len(got), err)
			}
		})
	}
}

func appendAPETestItem(dst []byte, name string, flags uint32, value []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(value)))
	dst = binary.LittleEndian.AppendUint32(dst, flags)
	return append(append(append(dst, name...), 0), value...)
}
