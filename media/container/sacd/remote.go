package sacd

import (
	"context"
	"errors"
	"io"

	"github.com/BeatGlow/audio/internal/dsd"
)

// Remote is a disc served by a compatible SACD Ripper server. It is an
// io.ReadSeeker over the disc's decrypted sectors, so media.NewReader
// recognizes it as an SACD input. The sector protocol is meant for a trusted
// local network. The caller closes the handle.
type Remote struct {
	disc *dsd.SACDRemote
	pos  int64
}

var (
	_ io.ReadSeeker = (*Remote)(nil)
	_ io.ReaderAt   = (*Remote)(nil)
	_ io.Closer     = (*Remote)(nil)
)

// OpenRemote connects to a server at address, host:port with port 2002
// usually, and opens its disc. Cancelling ctx closes the connection.
func OpenRemote(ctx context.Context, address string) (*Remote, error) {
	disc, err := dsd.DialSACDRemote(ctx, address)
	if err != nil {
		return nil, errorf("%w", err)
	}
	return &Remote{disc: disc}, nil
}

// Size is the length of the disc in bytes.
func (r *Remote) Size() int64 { return r.disc.Size() }

// ReadAt implements io.ReaderAt.
func (r *Remote) ReadAt(p []byte, off int64) (int, error) { return r.disc.ReadAt(p, off) }

// Read implements io.Reader.
func (r *Remote) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.pos >= r.Size() {
		return 0, io.EOF
	}
	n, err := r.disc.ReadAt(p, r.pos)
	r.pos += int64(n)
	if n > 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

// Seek implements io.Seeker.
func (r *Remote) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += r.pos
	case io.SeekEnd:
		offset += r.Size()
	case io.SeekStart:
	default:
		return 0, errorf("invalid whence %d", whence)
	}
	if offset < 0 {
		return 0, errorf("negative seek position")
	}
	r.pos = offset
	return offset, nil
}

// Close ends the session and closes the connection.
func (r *Remote) Close() error { return r.disc.Close() }
