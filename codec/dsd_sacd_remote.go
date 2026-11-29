package codec

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/BeatGlow/audio"
)

const (
	sacdSectorBytes    = 2048
	sacdNetworkTimeout = 60 * time.Second
	sacdMaxSectors     = 1 << 22
	sacdReadWindow     = 32
	sacdOpenCommand    = 1
	sacdCloseCommand   = 2
	sacdReadCommand    = 3
	sacdSizeCommand    = 4
)

// OpenSACDRemote plays a disc from a compatible SACD Ripper server at
// address (host:port, normally port 2002). The source owns its connection.
// The sector protocol is intended for a trusted local network.
// Use [audio.WithTrack] for the same selection as [OpenSACD].
func OpenSACDRemote(ctx context.Context, address string, options SACDOptions, decodeOptions ...audio.DecodeOption) (audio.DSDSource, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selection, err := sacdTrackFromOptions(options, decodeOptions)
	if err != nil {
		return nil, err
	}
	if _, err := loadScarletBook(); err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: sacdNetworkTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	remote := &sacdRemoteReader{conn: conn, wire: bufio.NewReader(conn)}
	remote.stop = context.AfterFunc(ctx, func() { _ = conn.Close() })
	source, err := remote.open(ctx, options, selection)
	if err != nil {
		_ = remote.close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if remote.failed != nil {
			return nil, remote.failed
		}
		return nil, err
	}
	return &remoteSACDSource{sacdSource: source, remote: remote}, nil
}

type remoteSACDSource struct {
	*sacdSource
	remote *sacdRemoteReader
}

func (s *remoteSACDSource) Read(p []byte) (int, error) {
	n, err := s.sacdSource.Read(p)
	if err != nil && s.remote.failed != nil {
		return n, errors.Join(err, s.remote.failed)
	}
	return n, err
}

func (s *remoteSACDSource) Close() error {
	return errors.Join(s.sacdSource.Close(), s.remote.close())
}

type sacdRemoteReader struct {
	mu                  sync.Mutex
	conn                net.Conn
	wire                *bufio.Reader
	stop                func() bool
	sectors, cacheStart int64
	cache               []byte
	failed              error
	closed              bool
}

func (r *sacdRemoteReader) open(ctx context.Context, options SACDOptions, selection sacdTrackSelection) (*sacdSource, error) {
	result, _, err := r.request(sacdOpenCommand, 0, 0)
	if err != nil {
		return nil, err
	}
	if result != 0 {
		return nil, fmt.Errorf("SACD server could not open disc: %d", result)
	}
	size, _, err := r.request(sacdSizeCommand, 0, 0)
	if err != nil {
		return nil, err
	}
	if size < 520 || size > sacdMaxSectors {
		return nil, fmt.Errorf("invalid SACD server disc size %d sectors", size)
	}
	r.sectors = size
	if _, _, err := r.request(sacdReadCommand, 0, 1); err != nil {
		return nil, err
	}
	return openSACD(ctx, r, size*sacdSectorBytes, options, selection)
}

func (r *sacdRemoteReader) ReadAt(p []byte, offset int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if offset < 0 {
		return 0, fmt.Errorf("invalid SACD sector offset %d", offset)
	}
	var done int
	for len(p) > 0 && offset < r.sectors*sacdSectorBytes {
		start := r.cacheStart * sacdSectorBytes
		if offset < start || offset-start >= int64(len(r.cache)) {
			sector := offset / sacdSectorBytes
			_, data, err := r.request(sacdReadCommand, sector, min(sacdReadWindow, r.sectors-sector))
			if err != nil {
				return done, err
			}
			r.cacheStart = sector
			r.cache = data
			start = sector * sacdSectorBytes
		}
		n := copy(p, r.cache[offset-start:])
		done += n
		offset += int64(n)
		p = p[n:]
	}
	if len(p) != 0 {
		return done, io.EOF
	}
	return done, nil
}

func sacdRequest(command, offset, count int64) []byte {
	data := binary.AppendUvarint([]byte{8}, uint64(command))
	data = binary.AppendUvarint(append(data, 16), uint64(offset))
	data = binary.AppendUvarint(append(data, 24), uint64(count))
	return append(data, 0)
}

func (r *sacdRemoteReader) request(command, offset, count int64) (result int64, data []byte, err error) {
	if r.failed != nil {
		return 0, nil, r.failed
	}
	defer func() {
		if err != nil {
			r.failed = err
			_ = r.conn.Close()
		}
	}()
	if err := r.conn.SetWriteDeadline(time.Now().Add(sacdNetworkTimeout)); err != nil {
		return 0, nil, err
	}
	request := sacdRequest(command, offset, count)
	if n, err := r.conn.Write(request); err != nil || n != len(request) {
		if err == nil {
			err = io.ErrShortWrite
		}
		return 0, nil, err
	}
	if err := r.conn.SetReadDeadline(time.Now().Add(sacdNetworkTimeout)); err != nil {
		return 0, nil, err
	}
	kind, result, data, err := readSACDReply(r.wire)
	if err != nil {
		return 0, nil, err
	}
	if kind != command || (kind == sacdReadCommand && (result < 1 || result > count || int64(len(data)) != result*sacdSectorBytes)) {
		return 0, nil, fmt.Errorf("invalid SACD server reply for command %d: type %d, result %d, %d bytes", command, kind, result, len(data))
	}
	return result, data, nil
}

func readSACDReply(wire *bufio.Reader) (kind, result int64, payload []byte, err error) {
	for fields := 0; ; fields++ {
		first, err := wire.Peek(1)
		if err != nil {
			return 0, 0, nil, err
		}
		if first[0] == 0 {
			_, err := wire.ReadByte()
			return kind, result, payload, err
		}
		if fields == 16 {
			return 0, 0, nil, fmt.Errorf("SACD server reply exceeds 16 fields")
		}
		key, err := binary.ReadUvarint(wire)
		if err != nil {
			return 0, 0, nil, err
		}
		field, wireType := key>>3, key&7
		switch field {
		case 0:
			return 0, 0, nil, fmt.Errorf("invalid SACD server reply field")
		case 1, 2:
			if wireType != 0 {
				return 0, 0, nil, fmt.Errorf("invalid SACD server reply integer")
			}
			value, err := binary.ReadUvarint(wire)
			if err != nil {
				return 0, 0, nil, err
			}
			if field == 1 {
				if value < 1 || value > 4 {
					return 0, 0, nil, fmt.Errorf("invalid SACD server reply type %d", value)
				}
				kind = int64(value)
			} else {
				result = int64(value)
			}
		case 3:
			if wireType != 2 {
				return 0, 0, nil, fmt.Errorf("invalid SACD server reply data field")
			}
			size, err := sacdReplyLength(wire)
			if err != nil {
				return 0, 0, nil, err
			}
			payload = make([]byte, size)
			if _, err := io.ReadFull(wire, payload); err != nil {
				return 0, 0, nil, err
			}
		default:
			if err := skipSACDReplyField(wire, wireType); err != nil {
				return 0, 0, nil, err
			}
		}
	}
}

func sacdReplyLength(wire *bufio.Reader) (int64, error) {
	size, err := binary.ReadUvarint(wire)
	if err != nil {
		return 0, err
	}
	if size > 512*sacdSectorBytes+1024 {
		return 0, fmt.Errorf("SACD server reply field too large: %d", size)
	}
	return int64(size), nil
}

func skipSACDReplyField(wire *bufio.Reader, wireType uint64) error {
	var size int64
	switch wireType {
	case 0:
		_, err := binary.ReadUvarint(wire)
		return err
	case 1:
		size = 8
	case 2:
		length, err := sacdReplyLength(wire)
		if err != nil {
			return err
		}
		size = length
	case 5:
		size = 4
	default:
		return fmt.Errorf("invalid SACD server reply wire type %d", wireType)
	}
	_, err := io.CopyN(io.Discard, wire, size)
	return err
}

func (r *sacdRemoteReader) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	r.stop()
	if r.failed == nil && r.sectors > 0 {
		_ = r.conn.SetWriteDeadline(time.Now().Add(time.Second))
		_, _ = r.conn.Write(sacdRequest(sacdCloseCommand, 0, 0))
	}
	err := r.conn.Close()
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
