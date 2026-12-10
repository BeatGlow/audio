package audio

import (
	"encoding/binary"
	"io"
)

// DecodeFrom reads samples from r to s.
func (s Samples[T]) DecodeFrom(r io.Reader, order binary.ByteOrder) (n int, err error) {
	return s.DecodeFromChunked(r, order, len(s))
}

// DecodeFromChunked reads samples from r to s in chunks of at most chunkSize
// samples. It returns the number of complete samples decoded.
func (s Samples[T]) DecodeFromChunked(r io.Reader, order binary.ByteOrder, chunkSize int) (int, error) {
	if len(s) == 0 || chunkSize < 1 {
		return 0, io.ErrShortBuffer
	}

	bytesPerSample := s.BitsPerSample() / 8
	buf := make([]byte, bytesPerSample*min(len(s), chunkSize))

	n := 0
	for n < len(s) {
		chunk := min(chunkSize, len(s)-n)
		size, err := io.ReadFull(r, buf[:chunk*bytesPerSample])
		decoded := size / bytesPerSample
		s[n:n+decoded].Decode(buf[:decoded*bytesPerSample], order)
		n += decoded
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// EncodeTo writes samples contained in s to w.
func (s Samples[T]) EncodeTo(w io.Writer, order binary.ByteOrder) (int, error) {
	return s.EncodeToChunked(w, order, len(s))
}

// EncodeToChunked writes samples to w in chunks of at most chunkSize samples.
// It returns the number of complete samples written.
func (s Samples[T]) EncodeToChunked(w io.Writer, order binary.ByteOrder, chunkSize int) (int, error) {
	if len(s) == 0 || chunkSize < 1 {
		return 0, nil
	}

	bytesPerSample := s.BitsPerSample() / 8
	buf := make([]byte, bytesPerSample*min(len(s), chunkSize))

	n := 0
	for n < len(s) {
		chunk := min(chunkSize, len(s)-n)
		data := buf[:chunk*bytesPerSample]
		s[n:n+chunk].Encode(data, order)
		size, err := w.Write(data)
		n += size / bytesPerSample
		if err != nil {
			return n, err
		}
		if size < len(data) {
			return n, io.ErrShortWrite
		}
	}
	return n, nil
}
