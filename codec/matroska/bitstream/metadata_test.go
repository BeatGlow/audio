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
	"github.com/BeatGlow/audio/tag"
)

func TestMatroskaMetadataSelectedTrackAndLazyArtwork(t *testing.T) {
	packets := matroskaFallbackFixture(t, "../../../internal/dolby/testdata/tones-5.1.ac3")
	bad := bytes.Clone(packets[:len(packets)/2])
	bad[len(bad)-1] ^= 1
	tracks := append(
		matroskaPacketTestTrack(1, 2, matroskaAC3, matroskaPacketTestElement(matroskaTrackUID, []byte{71})),
		matroskaPacketTestTrack(2, 2, matroskaAC3, []byte{0x88, 0x81, 0, 0x73, 0xc5, 0x81, 72})...,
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
			matroskaPacketTestElement(matroskaTagLanguage, []byte("eng")),
			matroskaPacketTestElement(matroskaTagLanguageBCP47, []byte("en-GB")),
			matroskaMetadataTestText("SORT_WITH", "Example")),
	)
	disc := matroskaMetadataTestTag(40, 0, matroskaMetadataTestText("PART_NUMBER", "2"))
	tags := matroskaPacketTestElement(matroskaTags, bytes.Join([][]byte{album, disc, primary, alternate}, nil))
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	attachment := matroskaPacketTestElement(matroskaAttachedFile, bytes.Join([][]byte{
		matroskaPacketTestElement(matroskaFileData, picture.Bytes()),
		matroskaPacketTestElement(matroskaFileName, []byte("cover.png")),
		matroskaPacketTestElement(matroskaFileMediaType, []byte("image/png")),
		matroskaPacketTestElement(matroskaFileDescription, []byte("Sleeve")),
		matroskaPacketTestElement(0x46ae, []byte{1}),
	}, nil))
	attachments := matroskaPacketTestElement(matroskaAttachments, attachment)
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
	result, err := ReadTags(t.Context(), reader, int64(len(data)), 0)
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
		matroskaPacketTestTrack(1, 2, matroskaAC3, nil),
		matroskaFallbackBlock(1, packets[:len(packets)/2]),
	)
	data := matroskaMetadataTestFile(
		t,
		source,
		matroskaPacketTestElement(matroskaTags, []byte{0x73, 0x73, 0x85}),
		false,
	)
	if _, err := ReadTags(t.Context(), bytes.NewReader(data), int64(len(data)), 0); !errors.Is(err, io.ErrUnexpectedEOF) {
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
	header, err := readMatroskaElement(reader, 0, int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	segment, err := readMatroskaElement(reader, header.end, int64(len(source)))
	if err != nil {
		t.Fatal(err)
	}
	body := source[segment.body:segment.end]
	if indexed {
		tracks, err := readMatroskaElement(reader, segment.body, segment.end)
		if err != nil {
			t.Fatal(err)
		}
		cluster, err := readMatroskaElement(reader, tracks.end, segment.end)
		if err != nil {
			t.Fatal(err)
		}
		// An unknown-sized Cluster ends when the segment-level Tags begin.
		body = bytes.Join(
			[][]byte{source[segment.body:tracks.end], {0x1f, 0x43, 0xb6, 0x75, 0xff}, source[cluster.body:cluster.end]},
			nil,
		)
		entry := func(offset uint32) []byte {
			seek := append(matroskaPacketTestElement(matroskaSeekID, binary.BigEndian.AppendUint32(nil, matroskaTags)),
				matroskaPacketTestElement(matroskaSeekPosition, binary.BigEndian.AppendUint32(nil, offset))...)
			return matroskaPacketTestElement(matroskaSeekHead, matroskaPacketTestElement(matroskaSeek, seek))
		}
		body = append(entry(uint32(len(entry(0))+len(body))), body...)
	}
	return append(
		bytes.Clone(source[:header.end]),
		matroskaPacketTestElement(matroskaSegment, bytes.Join([][]byte{body, tail}, nil))...,
	)
}

func matroskaMetadataTestTag(level, uid byte, fields ...[]byte) []byte {
	target := matroskaPacketTestElement(matroskaTargetType, []byte{level})
	if uid != 0 {
		target = append(target, matroskaPacketTestElement(matroskaTagTrackUID, []byte{uid})...)
	}
	return matroskaPacketTestElement(
		matroskaTag,
		append(matroskaPacketTestElement(matroskaTargets, target), bytes.Join(fields, nil)...),
	)
}

func matroskaMetadataTestText(name, value string, fields ...[]byte) []byte {
	data := append(
		matroskaPacketTestElement(matroskaTagName, []byte(name)),
		matroskaPacketTestElement(matroskaTagString, []byte(value))...,
	)
	return matroskaPacketTestElement(matroskaSimpleTag, append(data, bytes.Join(fields, nil)...))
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
