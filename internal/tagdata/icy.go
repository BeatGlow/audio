package tagdata

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
)

const (
	icyStreamTitle    = "StreamTitle"
	icyMetadataUnit   = 16
	icyMaxMetadata    = 255 * icyMetadataUnit
	maxPendingICYTags = 128
)

type icyTag struct {
	offset int64
	title  string
}

// ICYReader forwards audio bytes and holds metadata at their original logical
// byte positions until the decoder consumes that portion of the stream.
type ICYReader struct {
	ctx       context.Context
	source    io.Reader
	interval  int
	remaining int
	offset    int64
	pending   []icyTag
	scratch   [icyMaxMetadata]byte
	err       error
}

func (r *ICYReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if r.err != nil {
		return 0, r.err
	}
	if r.remaining == 0 {
		if err := r.readMetadata(); err != nil {
			r.err = err
			return 0, err
		}
		r.remaining = r.interval
	}
	n, err := r.source.Read(p[:min(len(p), r.remaining)])
	r.remaining -= n
	r.offset += int64(n)
	return n, err
}

func (r *ICYReader) readMetadata() error {
	var length [1]byte
	if _, err := io.ReadFull(r.source, length[:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read ICY metadata length: %w", err)
	}
	if length[0] == 0 {
		return nil
	}
	data := r.scratch[:int(length[0])*icyMetadataUnit]
	if _, err := io.ReadFull(r.source, data); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return fmt.Errorf("read ICY metadata payload: %w", err)
	}
	title, found := parseICYTitle(bytes.TrimRight(data, "\x00"))
	if !found {
		return nil
	}
	update := icyTag{
		offset: r.offset,
		title:  title,
	}
	if len(r.pending) == maxPendingICYTags {
		r.pending[len(r.pending)-1] = update
	} else {
		r.pending = append(r.pending, update)
	}
	return nil
}

func parseICYTitle(data []byte) (string, bool) {
	for len(data) != 0 {
		key, value, found := bytes.Cut(data, []byte{'='})
		if !found || len(value) == 0 || value[0] != '\'' {
			return "", false
		}
		text, rest, found := bytes.Cut(value[1:], []byte("';"))
		if !found {
			return "", false
		}
		if bytes.EqualFold(bytes.TrimSpace(key), []byte(icyStreamTitle)) {
			return strings.ToValidUTF8(string(text), "\uFFFD"), true
		}
		data = rest
	}
	return "", false
}

// NewICYReader unwraps a raw ICY stream and preserves update byte positions.
func NewICYReader(ctx context.Context, source io.Reader, interval int) *ICYReader {
	return &ICYReader{ctx: ctx, source: source, interval: interval, remaining: interval}
}

// NextTitle returns the next pending title at or before boundary.
func (r *ICYReader) NextTitle(boundary int64) (string, bool) {
	if len(r.pending) == 0 || r.pending[0].offset > boundary {
		return "", false
	}
	title := r.pending[0].title
	r.pending = r.pending[1:]
	return title, true
}

type icyContinuationKey struct{}

type icyContinuation struct {
	reader *ICYReader
	offset int64
}

// WithICYContinuation carries the transport and logical offset to an opener
// which will receive audio bytes with the ICY framing already removed.
func WithICYContinuation(ctx context.Context, reader *ICYReader, offset int64) context.Context {
	return context.WithValue(ctx, icyContinuationKey{}, icyContinuation{reader, offset})
}

// ICYContinuation returns an existing transport and its payload offset.
func ICYContinuation(ctx context.Context) (*ICYReader, int64) {
	state, _ := ctx.Value(icyContinuationKey{}).(icyContinuation)
	return state.reader, state.offset
}
