package iffchunks

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

// PCMHeader describes the bytes before the first interleaved PCM frame.
// Both outer containers store their size at offset four.
type PCMHeader struct {
	Bytes        []byte
	DataSizeAt   int
	DataPrefix   int
	FrameCountAt int // Zero when the container has no frame-count field.
	MaxChunkSize int64
}

// ValidatePCMLayout checks the mono and stereo layouts implied by classic
// WAVE and AIFF headers.
func ValidatePCMLayout(pcm audio.Format) error {
	if !slices.Equal(pcm.Layout, audio.MonoLayout) && !slices.Equal(pcm.Layout, audio.StereoLayout) {
		return fmt.Errorf("%w: PCM file requires mono or front left/right stereo", audio.ErrFormat)
	}
	if pcm.RateHz <= 0 {
		return fmt.Errorf("%w: sample rate must be positive", audio.ErrFormat)
	}
	return nil
}

// AppendChunk appends a complete word-aligned chunk to a file header.
func AppendChunk(dst []byte, order binary.ByteOrder, id string, data []byte) []byte {
	var size [4]byte
	order.PutUint32(size[:], uint32(len(data)))
	dst = append(dst, id...)
	dst = append(dst, size[:]...)
	dst = append(dst, data...)
	if len(data)%2 != 0 {
		dst = append(dst, 0)
	}
	return dst
}

// OpenPCMEncoder writes the header and opens an interleaved PCM stream.
// A known count allows forward-only output. Otherwise Finish patches sizes
// relative to the writer's opening position.
func OpenPCMEncoder(w io.Writer, config audio.EncodeConfig, order binary.ByteOrder, header PCMHeader) (audio.EncodeBackend, error) {
	if err := checkPCMMetadata(config); err != nil {
		return nil, err
	}
	pcm := config.PCMFormat()
	enc := pcmEncoder{
		writer:     w,
		order:      order,
		header:     header,
		frameBytes: int64(len(pcm.Layout) * (pcm.Encoding.Bits / 8)),
	}
	frames, known := config.FrameCount()
	if !known {
		seeker, ok := w.(io.WriteSeeker)
		if !ok {
			return nil, audio.ErrEncodeSeekRequired
		}
		origin, err := seeker.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", audio.ErrEncodeSeekRequired, err)
		}
		if origin < 0 {
			return nil, fmt.Errorf("%w: negative writer position", audio.ErrEncodeSeekRequired)
		}
		enc.seeker, enc.origin = seeker, origin
	}
	// Round down to a whole word so there is room for any final pad byte.
	maxLength := min(header.MaxChunkSize+8, math.MaxInt64-enc.origin) &^ 1
	headLength := int64(len(header.Bytes))
	if headLength > maxLength {
		return nil, fmt.Errorf("%w: PCM file header exceeds size limit", audio.ErrEncodeFrameCount)
	}
	enc.maxFrames = (maxLength - headLength) / enc.frameBytes
	if frames > enc.maxFrames {
		return nil, fmt.Errorf("%w: %d frames exceed PCM file size limit", audio.ErrEncodeFrameCount, frames)
	}

	enc.setSizes(frames)
	if pcm.Encoding.Kind == audio.UnsignedPCM {
		return openPCMSink[uint32](&enc, pcm)
	}
	return openPCMSink[int32](&enc, pcm)
}

func checkPCMMetadata(config audio.EncodeConfig) error {
	if !config.StrictMetadata() {
		return nil
	}
	metadata := config.Metadata()
	for _, field := range metadata.SourceTags() {
		if field.Key != tag.Unknown {
			if len(metadata.Values(field.Key)) != 0 {
				return fmt.Errorf("%w: metadata key %s", audio.ErrUnsupportedEncodeOption, pcmTagKey(field.Key))
			}
			continue
		}
		for _, value := range field.Values {
			if value != "" {
				return fmt.Errorf("%w: metadata field %q in namespace %q",
					audio.ErrUnsupportedEncodeOption, field.Name, field.Namespace)
			}
		}
	}
	if images := metadata.Artwork(); len(images) != 0 {
		return fmt.Errorf("%w: artwork with MIME type %q", audio.ErrUnsupportedEncodeOption, images[0].MIMEType)
	}
	return nil
}

func pcmTagKey(key tag.Key) string {
	names := [...]string{
		tag.Title: "Title", tag.Artists: "Artists", tag.Album: "Album",
		tag.AlbumArtists: "AlbumArtists", tag.NowPlaying: "NowPlaying", tag.Station: "Station",
		tag.Genres: "Genres", tag.Date: "Date", tag.TrackNumber: "TrackNumber",
		tag.DiscNumber: "DiscNumber", tag.TrackCount: "TrackCount",
	}
	if key > tag.Unknown && int(key) < len(names) && names[key] != "" {
		return names[key]
	}
	return fmt.Sprintf("tag.Key(%d)", key)
}

type pcmEncoder struct {
	writer     io.Writer
	seeker     io.WriteSeeker
	origin     int64
	order      binary.ByteOrder
	header     PCMHeader
	frameBytes int64
	maxFrames  int64
	frames     int64
}

type pcmStream[T audio.Sample] struct {
	encoder *pcmEncoder
	sink    audio.Sink[T]
}

func openPCMSink[T audio.Sample](enc *pcmEncoder, pcm audio.Format) (audio.EncodeStream[T], error) {
	sink, err := audio.NewRawSink[T](enc.writer, pcm, enc.order)
	if err != nil {
		return nil, err
	}
	if err := writePCMBytes(enc.writer, enc.header.Bytes); err != nil {
		return nil, err
	}
	return &pcmStream[T]{encoder: enc, sink: sink}, nil
}

func (s *pcmStream[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	enc := s.encoder
	if int64(src.Frames()) > enc.maxFrames-enc.frames {
		return 0, fmt.Errorf("%w: PCM file size limit exceeded", audio.ErrEncodeFrameCount)
	}
	n, err := s.sink.WriteFrames(src)
	enc.frames += int64(n)
	return n, err
}

func (s *pcmStream[T]) Finish() error { return s.encoder.finish() }

func (s *pcmStream[T]) Release() error {
	s.encoder, s.sink = nil, nil
	return nil
}

func (e *pcmEncoder) setSizes(frames int64) {
	dataSize := frames * e.frameBytes
	fileSize := int64(len(e.header.Bytes)) + dataSize + dataSize%2
	e.order.PutUint32(e.header.Bytes[4:], uint32(fileSize-8))
	e.order.PutUint32(e.header.Bytes[e.header.DataSizeAt:], uint32(dataSize+int64(e.header.DataPrefix)))
	if e.header.FrameCountAt != 0 {
		e.order.PutUint32(e.header.Bytes[e.header.FrameCountAt:], uint32(frames))
	}
}

func (e *pcmEncoder) finish() error {
	dataSize := e.frames * e.frameBytes
	if dataSize%2 != 0 {
		if err := writePCMBytes(e.writer, []byte{0}); err != nil {
			return err
		}
	}
	if e.seeker == nil {
		return nil
	}
	if err := seekPCM(e.seeker, e.origin); err != nil {
		return err
	}
	e.setSizes(e.frames)
	if err := writePCMBytes(e.writer, e.header.Bytes); err != nil {
		return err
	}
	end := e.origin + int64(len(e.header.Bytes)) + dataSize + dataSize%2
	return seekPCM(e.seeker, end)
}

func seekPCM(seeker io.Seeker, offset int64) error {
	got, err := seeker.Seek(offset, io.SeekStart)
	if err == nil && got != offset {
		err = fmt.Errorf("seek to PCM file offset %d reached %d", offset, got)
	}
	return err
}

func writePCMBytes(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	return err
}
