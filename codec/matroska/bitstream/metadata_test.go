package bitstream

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"io"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/matroska/ebml"
	"github.com/BeatGlow/audio/tag"
)

func TestMatroskaMetadataSelectedTrackAndLazyArtwork(t *testing.T) {
	packets := matroskaFallbackFixture(t, "../../../internal/dolby/testdata/tones-5.1.ac3")
	bad := bytes.Clone(packets[:len(packets)/2])
	bad[len(bad)-1] ^= 1
	tracks := append(
		matroskaPacketTestTrack(1, 2, ebml.CodecAC3, matroskaPacketTestElement(ebml.IDTrackUID, []byte{71})),
		matroskaPacketTestTrack(2, 2, ebml.CodecAC3, []byte{0x88, 0x81, 0, 0x73, 0xc5, 0x81, 72})...,
	)
	pcmFile := matroskaPacketTestFile(
		tracks,
		matroskaFallbackBlock(1, bad),
		matroskaFallbackBlock(2, packets[:len(packets)/2]),
	)
	album := matroskaMetadataTestTag(
		50,
		0,
		matroskaMetadataTestText("TITLE", "Album"),
		matroskaMetadataTestText("ARTIST", "Album Artist"),
	)
	primary := matroskaMetadataTestTag(30, 71, matroskaMetadataTestText("TITLE", "Default track"))
	alternate := matroskaMetadataTestTag(30, 72,
		matroskaMetadataTestText("TITLE", "Playable track"),
		matroskaMetadataTestText("ARTIST", "First"),
		matroskaMetadataTestText("PART_NUMBER", "7"),
		matroskaMetadataTestText("GENRE", "Jazz"),
		matroskaMetadataTestText("DATE_RELEASED", "2020"),
		matroskaMetadataTestText("ARTIST", "Second"),
		matroskaMetadataTestText("PRODUCER", "",
			matroskaPacketTestElement(ebml.IDTagLanguage, []byte("eng")),
			matroskaPacketTestElement(ebml.IDTagLanguageBCP47, []byte("en-GB")),
			matroskaMetadataTestText("SORT_WITH", "Example")),
	)
	disc := matroskaMetadataTestTag(40, 0, matroskaMetadataTestText("PART_NUMBER", "2"))
	tags := matroskaPacketTestElement(ebml.IDTags, bytes.Join([][]byte{album, disc, primary, alternate}, nil))
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	attachment := matroskaPacketTestElement(ebml.IDAttachedFile, bytes.Join([][]byte{
		matroskaPacketTestElement(ebml.IDFileData, picture.Bytes()),
		matroskaPacketTestElement(ebml.IDFileName, []byte("cover.png")),
		matroskaPacketTestElement(ebml.IDFileMediaType, []byte("image/png")),
		matroskaPacketTestElement(ebml.IDFileDescription, []byte("Sleeve")),
		matroskaPacketTestElement(0x46ae, []byte{1}),
	}, nil))
	attachments := matroskaPacketTestElement(ebml.IDAttachments, attachment)
	data := matroskaMetadataTestFile(t, pcmFile, bytes.Join([][]byte{tags, attachments}, nil), true)
	offset := int64(bytes.Index(data, picture.Bytes()))
	reader := &matroskaArtworkReadCounter{
		Reader: bytes.NewReader(data),
		start:  offset,
		end:    offset + int64(picture.Len()),
	}
	if _, err := reader.Seek(6, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	result, err := ebml.ReadTags(t.Context(), reader, int64(len(data)), 0)
	meta := result.Metadata()
	if err != nil {
		t.Fatal(err)
	}
	if meta.Title() != "Default track" || meta.Album() != "Album" || !slices.Equal(meta.AlbumArtists(), []string{"Album Artist"}) || len(meta.Artists()) != 0 {
		t.Fatalf("metadata-only lookup selected the wrong scope: %+v", meta.SourceTags())
	}
	if position, err := reader.Seek(0, io.SeekCurrent); position != 6 || err != nil {
		t.Fatalf("file position after metadata scan = %d, %v", position, err)
	}
	art := meta.Artwork()
	if reader.touched || len(art) != 1 || art[0].MIMEType != "image/png" || art[0].Role != tag.ArtworkFront || art[0].Description != "Sleeve" {
		t.Fatalf("cover descriptors = %+v, scanned image bytes = %t", art, reader.touched)
	}
	imageBytes, err := art[0].Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	gotPicture, err := io.ReadAll(imageBytes)
	if err := errors.Join(err, imageBytes.Close()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotPicture, picture.Bytes()) {
		t.Fatal("original image bytes do not match")
	}
	registerMatroskaForTest()
	d, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	meta = d.Metadata()
	if meta.Title() != "Playable track" || !slices.Equal(meta.Artists(), []string{"First", "Second"}) {
		t.Fatalf("playback metadata after falling back = %+v", meta.SourceTags())
	}
	if !slices.Equal(meta.Genres(), []string{"Jazz"}) || meta.Date() != "2020" ||
		meta.TrackNumber() != "7" || meta.DiscNumber() != "2" {
		t.Fatalf("release metadata = %+v", meta.SourceTags())
	}
	native := meta.SourceTags()
	if !slices.ContainsFunc(native, func(field tag.SourceTag) bool {
		return field.Name == "PRODUCER" && field.Language == "en-GB" && slices.Equal(field.Values, []string{""})
	}) || !slices.ContainsFunc(native, func(field tag.SourceTag) bool {
		return field.Name == "SORT_WITH" && field.Qualifier == "PRODUCER"
	}) || slices.ContainsFunc(
		native,
		func(field tag.SourceTag) bool { return slices.Contains(field.Values, "Default track") },
	) {
		t.Fatalf("unexpected selected-track native fields: %+v", native)
	}
	block, err := d.NextBlock()
	if err != nil || blockFrames(block) != 1536 || !slices.ContainsFunc(block[0], func(sample float32) bool { return sample != 0 }) {
		t.Fatalf("decoded alternate track returned %d frames and error %v", blockFrames(block), err)
	}
}

func TestMatroskaMalformedOptionalTagsLeavePCMAvailable(t *testing.T) {
	packets := matroskaFallbackFixture(t, "../../../internal/dolby/testdata/tones-5.1.ac3")
	source := matroskaPacketTestFile(
		matroskaPacketTestTrack(1, 2, ebml.CodecAC3, nil),
		matroskaFallbackBlock(1, packets[:len(packets)/2]),
	)
	data := matroskaMetadataTestFile(
		t,
		source,
		matroskaPacketTestElement(ebml.IDTags, []byte{0x73, 0x73, 0x85}),
		false,
	)
	if _, err := ebml.ReadTags(t.Context(), bytes.NewReader(data), int64(len(data)), 0); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("malformed tags error = %v, want unexpected EOF", err)
	}
	registerMatroskaForTest()
	d, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if block, err := d.NextBlock(); err != nil || blockFrames(block) != 1536 {
		t.Fatalf("optional tag error affected PCM: %d frames, %v", blockFrames(block), err)
	}
}

func matroskaMetadataTestFile(t testing.TB, source, tail []byte, indexed bool) []byte {
	t.Helper()
	reader := bytes.NewReader(source)
	header, err := ebml.ReadElement(reader, 0, int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	segment, err := ebml.ReadElement(reader, header.EndOffset(), int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	body := source[segment.BodyOffset():segment.EndOffset()]
	if indexed {
		tracks, err := ebml.ReadElement(reader, segment.BodyOffset(), segment.EndOffset())
		if err != nil {
			t.Fatal(err)
		}
		cluster, err := ebml.ReadElement(reader, tracks.EndOffset(), segment.EndOffset())
		if err != nil {
			t.Fatal(err)
		}
		// An unknown-sized Cluster ends when the segment-level Tags begin.
		body = bytes.Join(
			[][]byte{source[segment.BodyOffset():tracks.EndOffset()], {0x1f, 0x43, 0xb6, 0x75, 0xff}, source[cluster.BodyOffset():cluster.EndOffset()]},
			nil,
		)
		entry := func(offset uint32) []byte {
			seek := append(matroskaPacketTestElement(ebml.IDSeekID, binary.BigEndian.AppendUint32(nil, ebml.IDTags)),
				matroskaPacketTestElement(ebml.IDSeekPosition, binary.BigEndian.AppendUint32(nil, offset))...)
			return matroskaPacketTestElement(ebml.IDSeekHead, matroskaPacketTestElement(ebml.IDSeek, seek))
		}
		body = append(entry(uint32(len(entry(0))+len(body))), body...)
	}
	return append(
		bytes.Clone(source[:header.EndOffset()]),
		matroskaPacketTestElement(ebml.IDSegment, bytes.Join([][]byte{body, tail}, nil))...,
	)
}

func matroskaMetadataTestTag(level, uid byte, fields ...[]byte) []byte {
	target := matroskaPacketTestElement(ebml.IDTargetType, []byte{level})
	if uid != 0 {
		target = append(target, matroskaPacketTestElement(ebml.IDTagTrackUID, []byte{uid})...)
	}
	return matroskaPacketTestElement(
		ebml.IDTag,
		append(matroskaPacketTestElement(ebml.IDTargets, target), bytes.Join(fields, nil)...),
	)
}

func matroskaMetadataTestText(name, value string, fields ...[]byte) []byte {
	data := append(
		matroskaPacketTestElement(ebml.IDTagName, []byte(name)),
		matroskaPacketTestElement(ebml.IDTagString, []byte(value))...,
	)
	return matroskaPacketTestElement(ebml.IDSimpleTag, append(data, bytes.Join(fields, nil)...))
}

type matroskaArtworkReadCounter struct {
	*bytes.Reader
	start, end int64
	touched    bool
}

func (r *matroskaArtworkReadCounter) ReadAt(dst []byte, offset int64) (int, error) {
	r.touched = r.touched || (len(dst) > 0 && offset < r.end && offset+int64(len(dst)) > r.start)
	return r.Reader.ReadAt(dst, offset)
}
