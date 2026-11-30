package iffchunks

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/BeatGlow/audio"
)

// PCMHeader describes the bytes before the first interleaved frame.
type PCMHeader struct {
	Bytes       []byte
	MaxFileSize int64
	SetSizes    func(header []byte, fileSize, dataSize, frames int64)
}

// PCMStorage describes how input samples are stored in the container.
type PCMStorage struct {
	Order        binary.ByteOrder
	Bits         int
	ChannelOrder []int // File channel index to input plane index, nil for identity.
	Compand      func(int32) byte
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

// OpenPCMEncoder writes the header and opens an interleaved stream.
// A known count allows forward-only output. Otherwise Finish patches sizes
// relative to the writer's opening position.
func OpenPCMEncoder(w io.Writer, config audio.EncodeConfig, storage PCMStorage, header PCMHeader) (audio.EncodeBackend, error) {
	pcm := config.PCMFormat()
	frameBytes := len(pcm.Layout) * (storage.Bits / 8)
	enc, err := openPCMContainer(w, config, header, frameBytes, 1)
	if err != nil {
		return nil, err
	}
	shift := storage.Bits - pcm.Encoding.Bits
	pcm.Encoding.Bits = storage.Bits
	if storage.Compand != nil {
		pcm.Encoding.Kind = audio.UnsignedPCM
		sink, err := audio.NewRawSink[uint32](w, pcm, storage.Order)
		if err != nil {
			return nil, err
		}
		convert := func(v int32) uint32 { return uint32(storage.Compand(v)) }
		return openPCMStream(enc, storage.ChannelOrder, convertPCMFrames(sink, convert, frameBytes))
	}
	switch pcm.Encoding.Kind {
	case audio.UnsignedPCM:
		return openIntPCMSink[uint32](enc, pcm, storage, shift)
	case audio.SignedPCM:
		return openIntPCMSink[int32](enc, pcm, storage, shift)
	default:
		if storage.Bits == 32 {
			return openPCMSink[float32](enc, pcm, storage, nil)
		}
		return openPCMSink[float64](enc, pcm, storage, nil)
	}
}

type pcmEncoder struct {
	writer       io.Writer
	seeker       io.WriteSeeker
	origin       int64
	header       PCMHeader
	packetBytes  int64
	packetFrames int64
	maxFrames    int64
	frames       int64
}

func openPCMContainer(w io.Writer, config audio.EncodeConfig, header PCMHeader, packetBytes, packetFrames int) (*pcmEncoder, error) {
	enc := &pcmEncoder{
		writer:       w,
		header:       header,
		packetBytes:  int64(packetBytes),
		packetFrames: int64(packetFrames),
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
	// The file ends on a word boundary after any final pad byte.
	maxLength := min(header.MaxFileSize, math.MaxInt64-enc.origin) &^ 1
	headLength := int64(len(header.Bytes))
	if headLength > maxLength {
		return nil, fmt.Errorf("%w: PCM file header exceeds size limit", audio.ErrEncodeFrameCount)
	}
	packets := (maxLength - headLength) / enc.packetBytes
	enc.maxFrames = min(packets, math.MaxInt64/enc.packetFrames) * enc.packetFrames
	if frames > enc.maxFrames {
		return nil, fmt.Errorf("%w: %d frames exceed PCM file size limit", audio.ErrEncodeFrameCount, frames)
	}
	enc.setSizes(frames)
	return enc, nil
}

type pcmStream[T audio.Sample] struct {
	encoder *pcmEncoder
	write   func(audio.Buffer[T]) (int, error)
}

func openIntPCMSink[T int32 | uint32](
	enc *pcmEncoder, pcm audio.Format, storage PCMStorage, shift int,
) (audio.EncodeStream[T], error) {
	var convert func(T) T
	if shift != 0 {
		convert = func(v T) T { return v << shift }
	}
	return openPCMSink(enc, pcm, storage, convert)
}

func openPCMSink[T audio.Sample](
	enc *pcmEncoder, pcm audio.Format, storage PCMStorage, convert func(T) T,
) (audio.EncodeStream[T], error) {
	sink, err := audio.NewRawSink[T](enc.writer, pcm, storage.Order)
	if err != nil {
		return nil, err
	}
	write := sink.WriteFrames
	if convert != nil {
		write = convertPCMFrames(sink, convert, int(enc.packetBytes))
	}
	return openPCMStream(enc, storage.ChannelOrder, write)
}

func openPCMStream[T audio.Sample](
	enc *pcmEncoder, order []int, write func(audio.Buffer[T]) (int, error),
) (audio.EncodeStream[T], error) {
	if err := writePCMBytes(enc.writer, enc.header.Bytes); err != nil {
		return nil, err
	}
	if order != nil {
		write = reorderPCMFrames(write, order)
	}
	return &pcmStream[T]{encoder: enc, write: write}, nil
}

func convertPCMFrames[T, U audio.Sample](
	sink audio.Sink[U], convert func(T) U, frameBytes int,
) func(audio.Buffer[T]) (int, error) {
	var samples []U
	var planes audio.Buffer[U]
	return func(src audio.Buffer[T]) (int, error) {
		frames := min(src.Frames(), max(1, (32<<10)/frameBytes))
		needed := frames * len(src)
		if cap(samples) < needed {
			samples = make([]U, needed)
		}
		if planes == nil {
			planes = make(audio.Buffer[U], len(src))
		}
		audio.BufferPlanes(planes, samples[:needed], frames, frames)
		for ch, plane := range src {
			for i, value := range plane[:frames] {
				planes[ch][i] = convert(value)
			}
		}
		return sink.WriteFrames(planes)
	}
}

func reorderPCMFrames[T audio.Sample](
	write func(audio.Buffer[T]) (int, error), order []int,
) func(audio.Buffer[T]) (int, error) {
	planes := make(audio.Buffer[T], len(order))
	return func(src audio.Buffer[T]) (int, error) {
		for i, index := range order {
			planes[i] = src[index]
		}
		return write(planes)
	}
}

func (s *pcmStream[T]) WriteFrames(src audio.Buffer[T]) (int, error) {
	enc := s.encoder
	if int64(src.Frames()) > enc.maxFrames-enc.frames {
		return 0, fmt.Errorf("%w: PCM file size limit exceeded", audio.ErrEncodeFrameCount)
	}
	n, err := s.write(src)
	enc.frames += int64(n)
	return n, err
}

func (s *pcmStream[T]) Finish() error { return s.encoder.finish() }

func (s *pcmStream[T]) Release() error {
	s.encoder, s.write = nil, nil
	return nil
}

func (e *pcmEncoder) setSizes(frames int64) {
	dataSize := e.dataSize(frames)
	fileSize := int64(len(e.header.Bytes)) + dataSize + dataSize%2
	e.header.SetSizes(e.header.Bytes, fileSize, dataSize, frames)
}

func (e *pcmEncoder) dataSize(frames int64) int64 {
	packets := frames / e.packetFrames
	if frames%e.packetFrames != 0 {
		packets++
	}
	return packets * e.packetBytes
}

func (e *pcmEncoder) finish() error {
	dataSize := e.dataSize(e.frames)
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
