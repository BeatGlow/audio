package audio_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec"
	"github.com/BeatGlow/audio/codec/aiff"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/internal/iffchunks"
	"github.com/BeatGlow/audio/tag"
)

func TestWAVEExtensiblePreservesValidBitsAndMapsSpeakers(t *testing.T) {
	layout := audio.Layout{audio.Subwoofer, audio.FrontRight, audio.FrontLeft}
	format := streamFormat(48000, layout, audio.SignedPCM, 20)
	input := audio.Buffer[int32]{{1}, {0x7ffff}, {-0x80000}}
	var file bytes.Buffer
	encodeTestPCM(t, &file, wave.PCM{ContainerBits: 24}, format, input, audio.WithEncodeFrameCount(1))
	order := binary.LittleEndian
	body := iffPayload(t, file.Bytes(), order, "fmt ")
	if len(body) != 40 || order.Uint16(body) != 0xfffe ||
		order.Uint16(body[14:]) != 24 || order.Uint16(body[18:]) != 20 ||
		order.Uint32(body[20:]) != 0x0b || order.Uint32(body[24:]) != 1 {
		t.Fatalf("unexpected WAVEFORMATEXTENSIBLE: %x", body)
	}
	samples := iffPayload(t, file.Bytes(), order, "data")
	if want := []byte{0, 0, 128, 240, 255, 127, 16, 0, 0}; !bytes.Equal(samples, want) {
		t.Fatalf("stored planes and padding bits = %x, want %x", samples, want)
	}
	format.Layout = audio.StereoSubwooferLayout
	checkIFFDecode(t, file.Bytes(), format, audio.Buffer[int32]{input[2], input[1], input[0]})
}

func TestIFFFloatEncodersPreserveHeadroom(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spec  audio.EncoderSpec
		order binary.ByteOrder
		chunk string
	}{
		{name: "WAVE", spec: wave.PCM{}, order: binary.LittleEndian, chunk: "data"},
		{name: "AIFF-C", spec: aiff.AIFC{}, order: binary.BigEndian, chunk: "SSND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			format32 := streamFormat(48000, audio.MonoLayout, audio.FloatPCM, 32)
			input32 := audio.Buffer[float32]{{-1.25, 2}}
			var file bytes.Buffer
			encodeTestPCM(t, &file, tc.spec, format32, input32, audio.WithEncodeFrameCount(2))
			payload := iffPayload(t, file.Bytes(), tc.order, tc.chunk)
			if tc.chunk == "SSND" {
				common := iffPayload(t, file.Bytes(), tc.order, "COMM")
				if string(common[18:22]) != "fl32" {
					t.Fatalf("AIFF-C compression = %q", common[18:22])
				}
				payload = payload[8:]
			} else {
				fact := iffPayload(t, file.Bytes(), tc.order, "fact")
				if tc.order.Uint32(fact) != 2 {
					t.Fatalf("fact sample length = %x", fact)
				}
			}
			if bits := tc.order.Uint32(payload); bits != 0xbfa00000 {
				t.Fatalf("first float encoded as %08x", bits)
			}
			checkIFFDecode(t, file.Bytes(), format32, input32)

			file.Reset()
			format64 := streamFormat(48000, audio.MonoLayout, audio.FloatPCM, 64)
			input64 := audio.Buffer[float64]{{1.25, -2.5}}
			encodeTestPCM(t, &file, tc.spec, format64, input64, audio.WithEncodeFrameCount(2))
			checkIFFDecode(t, file.Bytes(), format64, input64)
		})
	}
}

func TestAIFFEncodersPreserveMultichannelPlaneOrder(t *testing.T) {
	format := streamFormat(48000, audio.Layout{
		audio.Subwoofer, audio.FrontLeft, audio.FrontRight, audio.FrontCenter, audio.SideRight, audio.SideLeft,
	}, audio.SignedPCM, 16)
	input := audio.Buffer[int16]{{0x1234, -3}, {2, 3}, {3, 4}, {4, 5}, {5, 6}, {6, 7}}
	for _, tc := range []struct {
		name  string
		spec  audio.EncoderSpec
		first []byte
	}{
		{name: "AIFF", spec: aiff.PCM{}, first: []byte{0x12, 0x34}},
		{name: "NONE", spec: aiff.AIFC{}, first: []byte{0x12, 0x34}},
		{name: "twos", spec: aiff.AIFC{Compression: aiff.Twos}, first: []byte{0x12, 0x34}},
		{name: "sowt", spec: aiff.AIFC{Compression: aiff.Sowt}, first: []byte{0x34, 0x12}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var file bytes.Buffer
			encodeTestPCM(t, &file, tc.spec, format, input, audio.WithEncodeFrameCount(2))
			data := file.Bytes()
			order := binary.BigEndian
			if tc.name != "AIFF" {
				comm := iffPayload(t, data, order, "COMM")
				fver := iffPayload(t, data, order, "FVER")
				if string(data[8:12]) != "AIFC" || string(comm[18:22]) != tc.name ||
					order.Uint32(fver) != 0xa2805140 || len(comm) != 22+(int(comm[22])+2)&^1 {
					t.Fatalf("AIFF-C COMM = %x, FVER = %x", comm, fver)
				}
			}
			if got := iffPayload(t, data, order, "SSND")[8:10]; !bytes.Equal(got, tc.first) {
				t.Fatalf("first sample = %x, want %x", got, tc.first)
			}
			checkIFFDecode(t, data, format, input)
		})
	}
}

func TestWaveG711MatchesITUDecisionIntervals(t *testing.T) {
	// Inputs straddle the 13-bit A-law and 14-bit mu-law decision
	// intervals from ITU-T G.711 Tables 1a/1b and 2a/2b.
	input := audio.Buffer[int16]{{-32768, -513, -512, -4, 0, 4, 16, 124, 512, 32767}}
	for _, tc := range []struct {
		name   string
		spec   audio.EncoderSpec
		tag    uint16
		octets []byte
		linear []int16
	}{
		{
			name: "A-law", spec: wave.ALaw{}, tag: 6,
			octets: []byte{0x2a, 0x75, 0x4a, 0x55, 0xd5, 0xd5, 0xd4, 0xd2, 0xf5, 0xaa},
			linear: []int16{-32256, -528, -504, -8, 8, 8, 24, 120, 528, 32256},
		},
		{
			name: "mu-law", spec: wave.MuLaw{}, tag: 7,
			octets: []byte{0x00, 0x5b, 0x5b, 0x7e, 0xff, 0xfe, 0xfd, 0xef, 0xdb, 0x80},
			linear: []int16{-32124, -524, -524, -8, 0, 8, 16, 132, 524, 32124},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pcm := streamFormat(8000, audio.MonoLayout, audio.SignedPCM, 16)
			var file bytes.Buffer
			encodeTestPCM(t, &file, tc.spec, pcm, input, audio.WithEncodeFrameCount(int64(input.Frames())))
			wire := file.Bytes()
			order := binary.LittleEndian
			fact := iffPayload(t, wire, order, "fact")
			format := iffPayload(t, wire, order, "fmt ")
			if order.Uint16(format) != tc.tag || len(format) != 18 ||
				order.Uint32(fact) != uint32(input.Frames()) {
				t.Fatalf("G.711 format = %x, fact = %x", format, fact)
			}
			if got := iffPayload(t, wire, order, "data"); !bytes.Equal(got, tc.octets) {
				t.Fatalf("G.711 wire codes = %x, want %x", got, tc.octets)
			}
			// Decode published vectors on their own, independently of the encoder.
			reference := makeG711WAVE(tc.tag, tc.octets)
			checkIFFDecode(t, reference, pcm, audio.Buffer[int16]{tc.linear})
		})
	}
}

func makeG711WAVE(tag uint16, data []byte) []byte {
	order := binary.LittleEndian
	b := []byte("RIFF\x00\x00\x00\x00WAVEfmt \x12\x00\x00\x00")
	b = order.AppendUint16(b, tag)
	b = append(b, "\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00\x00\x00"...)
	b = append(b, "fact\x04\x00\x00\x00"...)
	b = order.AppendUint32(b, uint32(len(data)))
	b = append(b, "data"...)
	b = order.AppendUint32(b, uint32(len(data)))
	b = append(b, data...)
	if len(data)%2 != 0 {
		b = append(b, 0)
	}
	order.PutUint32(b[4:], uint32(len(b)-8))
	return b
}

func TestWave64SizesCrossRIFFLimitOnForwardWriter(t *testing.T) {
	const lastRIFFFrames = (math.MaxUint32 - 37) / 2
	for _, tc := range []struct {
		name      string
		container wave.Container
		frames    int64
		want      string
	}{
		{name: "last RIFF size", frames: lastRIFFFrames, want: "RIFF"},
		{name: "automatic RF64", frames: lastRIFFFrames + 1, want: "RF64"},
		{name: "forced RF64", container: wave.RF64, frames: 1, want: "RF64"},
		{name: "large BW64", container: wave.BW64, frames: 1 << 32, want: "BW64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var header bytes.Buffer
			format := streamFormat(48000, audio.MonoLayout, audio.SignedPCM, 16)
			enc, err := audio.NewEncoder[int16](t.Context(), &header, wave.PCM{Container: tc.container},
				format, audio.WithEncodeFrameCount(tc.frames))
			if err != nil {
				t.Fatal(err)
			}
			if err := enc.Abort(); err != nil {
				t.Fatal(err)
			}
			b := header.Bytes()
			if string(b[:4]) != tc.want {
				t.Fatalf("file signature = %q, want %q", b[:4], tc.want)
			}
			order := binary.LittleEndian
			if tc.want != "RIFF" {
				ds64 := iffPayload(t, b, order, "ds64")
				count := uint64(tc.frames)
				if tc.want == "BW64" {
					count = 0 // ITU-R BS.2088 reserves RF64's sample-count slot.
				}
				if string(b[12:16]) != "ds64" || len(ds64) != 28 ||
					order.Uint32(b[4:]) != math.MaxUint32 || order.Uint32(b[len(b)-4:]) != math.MaxUint32 ||
					order.Uint64(ds64) != uint64(len(b)-8)+uint64(tc.frames)*2 ||
					order.Uint64(ds64[8:]) != uint64(tc.frames)*2 ||
					order.Uint64(ds64[16:]) != count || order.Uint32(ds64[24:]) != 0 {
					t.Fatalf("%s header and ds64 disagree with %d frames: %x", tc.want, tc.frames, b)
				}
			}
			reader, err := iffchunks.Open(t.Context(), &header)
			if err != nil {
				t.Fatal(err)
			}
			if count, known := reader.FrameCount(); !known || count != tc.frames {
				t.Fatalf("header declares %d, known=%v, want %d", count, known, tc.frames)
			}
		})
	}
}

func TestIFFEncodersRoundTripID3TagsAndOriginalArtwork(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewNRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		spec audio.EncoderSpec
	}{
		{name: "WAVE", spec: wave.PCM{}},
		{name: "AIFF", spec: aiff.PCM{}},
		{name: "AIFF-C", spec: aiff.AIFC{Compression: aiff.Sowt}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cover := tag.NewArtwork("image/png", tag.ArtworkFront, "前", -1, func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(imageData.Bytes())), nil
			})
			metadata := tag.NewMetadata([]tag.SourceTag{
				{Key: tag.Title, Values: []string{"夜明け"}},
				{Key: tag.Artists, Values: []string{"Márta", "Otis"}},
				{Key: tag.AlbumArtists, Values: []string{"Ensemble"}},
				{Key: tag.TrackNumber, Values: []string{"2"}},
				{Key: tag.TrackCount, Values: []string{"12"}},
			}, []tag.Artwork{cover})
			var file bytes.Buffer
			encodeTestPCM(t, &file, tc.spec, streamFormat(8000, audio.MonoLayout, audio.SignedPCM, 16),
				audio.Buffer[int16]{{42}}, audio.WithEncodeFrameCount(1),
				audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata())
			got, err := codec.ReadMetadata(t.Context(), bytes.NewReader(file.Bytes()), int64(file.Len()))
			if err != nil {
				t.Fatal(err)
			}
			if got.Title() != metadata.Title() || !slices.Equal(got.Artists(), metadata.Artists()) ||
				!slices.Equal(got.AlbumArtists(), metadata.AlbumArtists()) ||
				got.TrackNumber() != metadata.TrackNumber() || got.TrackCount() != metadata.TrackCount() {
				t.Fatalf("unmatched ID3 fields: %+v", got.SourceTags())
			}
			pictures := got.Artwork()
			if len(pictures) != 1 || pictures[0].MIMEType != cover.MIMEType ||
				pictures[0].Role != cover.Role || pictures[0].Description != cover.Description ||
				pictures[0].Size != int64(imageData.Len()) {
				t.Fatalf("unmatched ID3 artwork: %+v", pictures)
			}
			r, err := pictures[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			data, err := io.ReadAll(r)
			if err := errors.Join(err, r.Close()); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, imageData.Bytes()) {
				t.Fatal("stored cover data differs from the original")
			}
		})
	}
}

func TestIFFEncodeID3ArtworkKeepsEveryPictureWithUniqueDescription(t *testing.T) {
	var artwork []tag.Artwork
	var images [][]byte
	for i, picture := range []struct {
		role        tag.ArtworkRole
		description string
	}{
		{role: tag.ArtworkFront},
		{role: tag.ArtworkBack},
		{role: tag.ArtworkOther, description: "表紙"},
		{role: tag.ArtworkOther, description: "表紙"},
		{role: tag.ArtworkOther, description: "表紙 (2)"},
	} {
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, i+1, 1))); err != nil {
			t.Fatal(err)
		}
		encoded := data.Bytes()
		images = append(images, encoded)
		artwork = append(artwork, tag.NewArtwork("image/png", picture.role, picture.description,
			int64(len(encoded)), func(context.Context) (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(encoded)), nil
			}))
	}
	metadata := tag.NewMetadata(nil, artwork)
	got := roundTripIFFMetadata(t, wave.PCM{}, metadata).Artwork()
	if len(got) != len(artwork) {
		t.Fatalf("decoded %d pictures, want %d", len(got), len(artwork))
	}
	seen := make(map[string]bool, len(got))
	for i, picture := range got {
		if seen[picture.Description] {
			t.Errorf("picture %d repeats description %q", i, picture.Description)
		}
		seen[picture.Description] = true
		if picture.Role != artwork[i].Role || picture.MIMEType != artwork[i].MIMEType {
			t.Errorf("picture %d changed role or MIME type", i)
		}
		if i == 0 || i == 2 || i == 4 {
			if picture.Description != artwork[i].Description {
				t.Errorf("picture %d description = %q, want %q", i, picture.Description, artwork[i].Description)
			}
		}
		r, err := picture.Open(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if err := errors.Join(err, r.Close()); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, images[i]) {
			t.Errorf("picture %d image data changed", i)
		}
	}
	for i, picture := range metadata.Artwork() {
		if picture.Description != artwork[i].Description {
			t.Errorf("input picture %d was renamed to %q", i, picture.Description)
		}
	}
}

func TestIFFEncodeID3PreservesTrackAndDiscTotals(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fields     []tag.SourceTag
		tracks     []string
		discs      []string
		trackCount int
		discCount  int
	}{
		{
			name: "standard paired values survive normalization",
			fields: []tag.SourceTag{
				{Namespace: "id3", Name: "TRCK", Key: tag.TrackNumber, Values: []string{"03/12"}},
				{Namespace: "id3", Name: "TPOS", Key: tag.DiscNumber, Values: []string{"1/2"}, Normalized: []string{"1"}},
			},
			tracks: []string{"3/12"}, discs: []string{"1/2"}, trackCount: 12, discCount: 2,
		},
		{
			name: "totals stay paired with positions from the selected scope",
			fields: []tag.SourceTag{
				{Key: tag.TrackNumber, Values: []string{"3/99", "7/99"}, Scope: tag.ScopeFile},
				{Key: tag.DiscNumber, Values: []string{"1/99"}, Scope: tag.ScopeFile},
				{Key: tag.TrackNumber, Values: []string{"3/12", "7/15"}, Scope: tag.ScopeTrack},
				{Key: tag.DiscNumber, Values: []string{"1/2", "2/4"}, Scope: tag.ScopeTrack},
				{Key: tag.TrackCount, Values: []string{"13"}, Scope: tag.ScopeTrack},
				{Key: tag.DiscCount, Values: []string{"5"}, Scope: tag.ScopeTrack},
			},
			tracks: []string{"3/13", "7/15"}, discs: []string{"1/5", "2/4"}, trackCount: 13, discCount: 5,
		},
		{
			name: "standalone totals do not create positions",
			fields: []tag.SourceTag{
				{Key: tag.TrackCount, Values: []string{"12"}},
				{Key: tag.DiscCount, Values: []string{"2"}},
			},
			trackCount: 12, discCount: 2,
		},
		{
			name: "Vorbis totals follow the selected normalized position",
			fields: []tag.SourceTag{
				{Namespace: "vorbis", Name: "TRACKNUMBER", Key: tag.TrackNumber,
					Values: []string{"3/12", "4/13"}, Normalized: []string{"", "4"}},
				{Namespace: "vorbis", Name: "DISCNUMBER", Key: tag.DiscNumber,
					Values: []string{"1/2"}, Normalized: []string{"1"}},
			},
			tracks: []string{"4/13"}, discs: []string{"1/2"}, trackCount: 13, discCount: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			metadata := tag.NewMetadata(tc.fields, nil)
			got := roundTripIFFMetadata(t, aiff.PCM{}, metadata)
			var tracks, discs []string
			for _, field := range got.SourceTags() {
				switch field.Name {
				case "TRCK":
					tracks = append(tracks, field.Values...)
				case "TPOS":
					discs = append(discs, field.Values...)
				}
			}
			if !slices.Equal(tracks, tc.tracks) || !slices.Equal(discs, tc.discs) ||
				got.TrackCount() != tc.trackCount || got.DiscCount() != tc.discCount {
				t.Errorf("TRCK = %q, TPOS = %q, counts = (%d, %d), want %q, %q, (%d, %d)",
					tracks, discs, got.TrackCount(), got.DiscCount(), tc.tracks, tc.discs, tc.trackCount, tc.discCount)
			}
			if got.TrackNumber() != metadata.TrackNumber() || got.DiscNumber() != metadata.DiscNumber() {
				t.Errorf("normalized positions changed to %q, %q", got.TrackNumber(), got.DiscNumber())
			}
		})
	}
}

func roundTripIFFMetadata(t *testing.T, spec audio.EncoderSpec, metadata tag.Metadata) tag.Metadata {
	t.Helper()
	var file bytes.Buffer
	encodeTestPCM(t, &file, spec, streamFormat(8000, audio.MonoLayout, audio.SignedPCM, 16),
		audio.Buffer[int16]{{42}}, audio.WithEncodeFrameCount(1),
		audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata())
	got, err := codec.ReadMetadata(t.Context(), bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func checkIFFDecode[T audio.Sample](t *testing.T, file []byte, format audio.Format, samples audio.Buffer[T]) {
	t.Helper()
	d, err := audio.NewDecoder[T](t.Context(), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if got := d.PCMFormat(); !got.Equal(format) {
		t.Fatalf("PCM format = %+v, want %+v", got, format)
	}
	read := make(audio.Buffer[T], len(samples))
	for ch := range read {
		read[ch] = make([]T, samples.Frames()+1)
	}
	if n, err := d.ReadFrames(read); n != samples.Frames() || !errors.Is(err, io.EOF) {
		t.Fatalf("read %d frames with %v, want %d frames and EOF", n, err, samples.Frames())
	}
	for ch := range samples {
		if !slices.Equal(read[ch][:samples.Frames()], samples[ch]) {
			t.Fatalf("channel %d = %v, want %v", ch, read[ch], samples[ch])
		}
	}
}

func iffPayload(t *testing.T, file []byte, order binary.ByteOrder, id string) []byte {
	t.Helper()
	for off := 12; off+8 <= len(file); {
		size := int(order.Uint32(file[off+4:]))
		end := off + 8 + size
		if end > len(file) {
			break
		}
		if string(file[off:off+4]) == id {
			return file[off+8 : end]
		}
		off = end + size%2
	}
	t.Fatalf("no %q chunk in %x", id, file)
	return nil
}
