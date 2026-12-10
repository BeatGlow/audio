package sacd_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/sacd"
)

// stubCodec stands in for the DSD and DST decoders: it turns every packet
// into silence of the matching length, at 44100 Hz.
type stubCodec struct{ id media.CodecID }

func (c stubCodec) ID() media.CodecID { return c.id }

func (stubCodec) NewDecoder(_ context.Context, s media.Stream) (media.PacketDecoder, error) {
	return &stubDecoder{layout: s.DSD.Layout}, nil
}

type stubDecoder struct {
	layout audio.Layout
	buf    audio.Buffer[int32]
}

func (d *stubDecoder) PCMFormat() audio.Format {
	return audio.Format{RateHz: 44100, Layout: d.layout, Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16}}
}

func (d *stubDecoder) Decode(p media.Packet, emit func(audio.Block) error) error {
	frames := int(p.Duration / 64)
	if d.buf == nil {
		d.buf = make(audio.Buffer[int32], len(d.layout))
	}
	for i := range d.buf {
		d.buf[i] = make([]int32, frames)
	}
	return emit(d.buf)
}

func (*stubDecoder) Flush(func(audio.Block) error) error { return nil }
func (*stubDecoder) Reset() error                        { return nil }
func (*stubDecoder) Close() error                        { return nil }

func init() {
	media.RegisterCodec(stubCodec{"dsd"})
	media.RegisterCodec(stubCodec{"dst"})
}

func TestReaderOpensImages(t *testing.T) {
	dir := t.TempDir()
	for _, dc := range discs(t)[:4] {
		path := filepath.Join(dir, dc.name+".iso")
		if err := os.WriteFile(path, dc.image, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, handle := range []string{"file", "bytes"} {
			t.Run(dc.name+"/"+handle, func(t *testing.T) {
				var r io.Reader = bytes.NewReader(dc.image)
				if handle == "file" {
					f, err := os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = f.Close() }()
					r = f
				}
				rd, err := media.NewReader[float32](t.Context(), r)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = rd.Close() }()
				local := open(t, sacd.Container{}, dc.image, media.DemuxOptions{})
				stream := local.Streams()[0]
				want := dsdBytes(t, stream, readAll(t, local, 0))
				frames := int64(len(want)) / int64(len(stream.DSD.Layout)) * 8 / 64
				count, ok := rd.(audio.FrameCounter).FrameCount()
				if !ok || count != frames {
					t.Fatalf("frame count = %d, %v; want %d", count, ok, frames)
				}
				total := 0
				buf := make(audio.Buffer[float32], 2)
				for i := range buf {
					buf[i] = make([]float32, 4096)
				}
				for {
					n, err := rd.ReadFrames(buf)
					total += n
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				if int64(total) != frames {
					t.Fatalf("read %d frames, want %d", total, frames)
				}
				// A seek reaches the same place the packet seek does.
				if err := rd.(audio.FrameSeeker).SeekFrame(frames / 2); err != nil {
					t.Fatal(err)
				}
				total = 0
				for {
					n, err := rd.ReadFrames(buf)
					total += n
					if errors.Is(err, io.EOF) {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
				}
				if int64(total) != frames-frames/2 {
					t.Fatalf("read %d frames after the seek, want %d", total, frames-frames/2)
				}
			})
		}
	}
}

func TestReaderSelectsTracks(t *testing.T) {
	image := fixtureImage(t)
	rd, err := media.NewReader[int32](t.Context(), bytes.NewReader(image), media.WithTrack(2))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rd.Close() }()
	if count, ok := rd.(audio.FrameCounter).FrameCount(); !ok || count != 4*588 {
		t.Fatalf("track 2 has %d frames, %v", count, ok)
	}
	if md := rd.Metadata(); md.TrackNumber() != 2 || md.TrackCount() != 2 {
		t.Fatalf("metadata %d of %d", md.TrackNumber(), md.TrackCount())
	}
	if _, err := media.NewReader[int32](t.Context(), bytes.NewReader(image), media.WithTrack(3)); !errors.Is(err, audio.ErrInvalidTrack) {
		t.Fatalf("track 3: %v", err)
	}
}

func TestRemote(t *testing.T) {
	image := plainSectors(fixtureImage(t))
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback listener unavailable: %v", err)
	}
	defer func() { _ = server.Close() }()
	finished := make(chan error, 1)
	go func() {
		conn, err := server.Accept()
		if err != nil {
			finished <- err
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		finished <- serveDisc(conn, image)
	}()
	remote, err := sacd.OpenRemote(t.Context(), server.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if remote.Size() != int64(len(image)) {
		t.Fatalf("size %d, want %d", remote.Size(), len(image))
	}
	if !(sacd.Container{}).MatchInput(remote) {
		t.Fatal("the remote handle is not matched")
	}
	rd, err := media.NewReader[int32](t.Context(), remote, media.WithTrack(2))
	if err != nil {
		t.Fatal(err)
	}
	if count, ok := rd.(audio.FrameCounter).FrameCount(); !ok || count != 4*588 {
		t.Fatalf("frames %d, %v", count, ok)
	}
	// The DSD bytes match what a local read of the same image yields.
	d, err := (sacd.Container{}).NewDemuxer(t.Context(), mediaInput(remote), media.DemuxOptions{Track: 2, TrackSelected: true})
	if err != nil {
		t.Fatal(err)
	}
	packets := readAll(t, d, 0)
	_ = d.Close()
	got := dsdBytes(t, d.Streams()[0], packets)
	localDemuxer := open(t, sacd.Container{}, fixtureImage(t), media.DemuxOptions{Track: 2, TrackSelected: true})
	want := dsdBytes(t, localDemuxer.Streams()[0], readAll(t, localDemuxer, 0))
	if !bytes.Equal(got, want) {
		t.Fatalf("remote bytes differ: %d vs %d", len(got), len(want))
	}
	_ = rd.Close()
	if err := remote.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func mediaInput(r *sacd.Remote) media.Input {
	return media.Input{Reader: io.NewSectionReader(r, 0, r.Size()), At: r, Size: r.Size()}
}

func TestRemoteErrors(t *testing.T) {
	//lint:ignore SA1012 a nil context is the case under test
	if _, err := sacd.OpenRemote(nil, "127.0.0.1:1"); !errors.Is(err, audio.ErrNilContext) { //nolint:staticcheck
		t.Errorf("nil context: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := sacd.OpenRemote(ctx, "127.0.0.1:1"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	if _, err := sacd.OpenRemote(t.Context(), address); err == nil {
		t.Error("no server: no error")
	}
}

// serveDisc speaks the SACD Ripper sector protocol over image, with at most
// three sectors per reply.
func serveDisc(conn net.Conn, image []byte) error {
	const sectorSize = 2048
	reader := bufio.NewReader(conn)
	sectors := uint64(len(image) / sectorSize)
	for {
		var values [3]uint64
		for i, wantKey := range []byte{8, 16, 24} {
			key, err := reader.ReadByte()
			if err != nil {
				return err
			}
			if key != wantKey {
				return fmt.Errorf("request key %d, want %d", key, wantKey)
			}
			values[i], err = binary.ReadUvarint(reader)
			if err != nil {
				return err
			}
		}
		if end, err := reader.ReadByte(); end != 0 || err != nil {
			return fmt.Errorf("request terminator %d, %v", end, err)
		}
		command, offset, count := values[0], values[1], values[2]
		reply := []byte{8, byte(command), 16}
		switch command {
		case 1:
			reply = append(reply, 0)
		case 2:
			return nil
		case 3:
			if offset >= sectors || count < 1 || count > sectors-offset {
				return fmt.Errorf("read outside the disc")
			}
			served := min(count, 3)
			reply = binary.AppendUvarint(reply, served)
			reply = binary.AppendUvarint(append(reply, 26), served*sectorSize)
			reply = append(reply, image[offset*sectorSize:(offset+served)*sectorSize]...)
		case 4:
			reply = binary.AppendUvarint(reply, sectors)
		default:
			return fmt.Errorf("command %d", command)
		}
		reply = append(reply, 0)
		if _, err := conn.Write(reply); err != nil {
			return err
		}
	}
}
