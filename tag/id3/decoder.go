// Package id3 registers the leading ID3v2 metadata wrapper.
package id3

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/mp3"
	"github.com/BeatGlow/audio/internal/tagdata"
)

const (
	maxLeadingTags = 8
	maxStreamTags  = 16 << 20
	maxStreamScan  = 1<<28 + 2*mp3.ID3HeaderSize
	mp3Lookahead   = 64 << 10
)

func init() {
	audio.Register(audio.Registration{
		Name: "ID3",
		Probe: audio.PrefixProbe(len(mp3.ID3Signature), func(prefix []byte) bool {
			return string(prefix) == mp3.ID3Signature
		}),
		OpenDecoder: open,
	})
}

func open(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	if cfg.ICYInterval == 0 {
		if seeker, ok := input.(io.ReadSeeker); ok {
			if start, err := seeker.Seek(0, io.SeekCurrent); err == nil {
				return openFile(ctx, seeker, start, cfg)
			}
		}
	}
	return openStream(ctx, input, cfg)
}

func openFile(ctx context.Context, input io.ReadSeeker, start int64, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	end, err := input.Seek(0, io.SeekEnd)
	_, restoreErr := input.Seek(start, io.SeekStart)
	if err := errors.Join(err, restoreErr); err != nil {
		return audio.DecodeBackend{}, err
	}
	if start < 0 || end < start {
		return audio.DecodeBackend{}, io.ErrUnexpectedEOF
	}
	source := tagdata.ReaderAt(input)
	file := tagdata.WithReadContext(ctx, io.NewSectionReader(source, start, end-start))
	var tags tagdata.Result
	var offset int64
	var header [mp3.ID3HeaderSize]byte
	for count := 0; ; count++ {
		n, err := file.ReadAt(header[:len(mp3.ID3Signature)], offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return audio.DecodeBackend{}, err
		}
		if string(header[:n]) != mp3.ID3Signature {
			break
		}
		if count == maxLeadingTags {
			return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
		}
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return audio.DecodeBackend{}, tagEOF(err)
		}
		size, ok := mp3.LeadingID3v2Size(header[:])
		if !ok {
			return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
		}
		if size > end-start-offset {
			return audio.DecodeBackend{}, io.ErrUnexpectedEOF
		}
		readTags(&tags, io.NewSectionReader(file, offset, size), size)
		offset += size
	}
	leading := tags.Metadata()
	payload := io.NewSectionReader(source, start+offset, end-start-offset)
	backend, err := audio.OpenDecoder(ctx, payload, cfg, leading)
	if err != audio.ErrUnsupportedFormat || !cfg.FormatRegistered("MP3") {
		return backend, err
	}
	pos, rate, scanErr := mp3.ProbeAfterID3(tagdata.WithReadContext(ctx, payload), payload.Size(), 0)
	if scanErr != nil || rate == 0 {
		return audio.DecodeBackend{}, mp3FallbackError(ctx, scanErr)
	}
	if _, err := payload.Seek(pos, io.SeekStart); err != nil {
		return audio.DecodeBackend{}, err
	}
	return audio.OpenDecoder(ctx, payload, cfg, leading)
}

func openStream(ctx context.Context, input io.Reader, cfg audio.DecodeConfig) (audio.DecodeBackend, error) {
	var icy *tagdata.ICYReader
	if cfg.ICYInterval > 0 {
		icy = tagdata.NewICYReader(ctx, input, cfg.ICYInterval)
		input = icy
		cfg.ICYInterval = 0
	}
	stream := bufio.NewReader(contextReader{ctx, input})
	var tags tagdata.Result
	var offset int64
	for count := 0; ; count++ {
		prefix, err := stream.Peek(len(mp3.ID3Signature))
		if err != nil && !errors.Is(err, io.EOF) {
			return audio.DecodeBackend{}, err
		}
		if string(prefix) != mp3.ID3Signature {
			break
		}
		if count == maxLeadingTags {
			return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
		}
		header, err := stream.Peek(mp3.ID3HeaderSize)
		if err != nil {
			return audio.DecodeBackend{}, tagEOF(err)
		}
		size, ok := mp3.LeadingID3v2Size(header)
		if !ok || size > maxStreamScan-offset {
			return audio.DecodeBackend{}, audio.ErrUnsupportedFormat
		}
		if size <= maxStreamTags-offset {
			data := make([]byte, int(size))
			if _, err := io.ReadFull(stream, data); err != nil {
				return audio.DecodeBackend{}, tagEOF(err)
			}
			readTags(&tags, tagdata.WithReadContext(ctx, bytes.NewReader(data)), size)
		} else if _, err := io.CopyN(io.Discard, stream, size); err != nil {
			return audio.DecodeBackend{}, tagEOF(err)
		}
		offset += size
	}
	if icy != nil {
		ctx = tagdata.WithICYContinuation(ctx, icy, offset)
	}
	leading := tags.Metadata()
	if !cfg.FormatRegistered("MP3") {
		return audio.OpenDecoder(ctx, stream, cfg, leading)
	}
	var captured replayPrefix
	backend, err := audio.OpenDecoder(ctx, io.TeeReader(stream, &captured), cfg, leading)
	if err != audio.ErrUnsupportedFormat || captured.overflow {
		captured.data = nil
		captured.overflow = true
		return backend, err
	}
	replayed := bufio.NewReaderSize(io.MultiReader(bytes.NewReader(captured.data), stream), mp3Lookahead)
	pos, rate, scanErr := mp3.ProbeAfterID3(prefixReaderAt{replayed}, mp3Lookahead, 0)
	if scanErr != nil || rate == 0 {
		return audio.DecodeBackend{}, mp3FallbackError(ctx, scanErr)
	}
	if _, err := replayed.Discard(int(pos)); err != nil {
		return audio.DecodeBackend{}, err
	}
	if icy != nil {
		ctx = tagdata.WithICYContinuation(ctx, icy, offset+pos)
	}
	return audio.OpenDecoder(ctx, replayed, cfg, leading)
}

func readTags(out *tagdata.Result, source io.ReaderAt, size int64) {
	// A malformed optional frame can leave usable fields from earlier frames.
	fields, _ := mp3.ReadTags(source, size)
	out.Texts = append(out.Texts, fields.Texts...)
	out.Pictures = append(out.Pictures, fields.Pictures...)
}

func tagEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func mp3FallbackError(ctx context.Context, err error) error {
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return audio.ErrUnsupportedFormat
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

type replayPrefix struct {
	data     []byte
	overflow bool
}

func (r *replayPrefix) Write(p []byte) (int, error) {
	if r.overflow {
		return len(p), nil
	}
	n := min(len(p), mp3Lookahead-len(r.data))
	r.data = append(r.data, p[:n]...)
	r.overflow = r.overflow || n < len(p)
	return len(p), nil
}

type prefixReaderAt struct{ *bufio.Reader }

func (r prefixReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	data, err := r.Peek(int(offset) + len(p))
	if int64(len(data)) <= offset {
		return 0, err
	}
	return copy(p, data[offset:]), err
}
