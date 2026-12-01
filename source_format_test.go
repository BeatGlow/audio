package audio_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
)

func TestReadSourceFormatProbesStreamsAndPreservesSeekablePosition(t *testing.T) {
	flac := make([]byte, 42)
	copy(flac, "fLaC\x80\x00\x00\x22")
	binary.BigEndian.PutUint16(flac[8:], 4096)
	binary.BigEndian.PutUint16(flac[10:], 4096)
	binary.BigEndian.PutUint32(flac[18:], (48_000<<12)|(1<<9)|(23<<4))
	wantCodec, wantRate := "FLAC", 48_000
	t.Run("buffer consumes only the header", func(t *testing.T) {
		tail := "untouched samples"
		stream := bytes.NewBuffer(append(append([]byte(nil), flac...), tail...))
		if gotCodec, gotRate := audio.ReadSourceFormat(stream); gotCodec != wantCodec || gotRate != wantRate || stream.String() != tail {
			t.Fatalf("source format = %q at %d Hz, remaining buffer = %q, want %q at %d Hz and %q", gotCodec, gotRate, stream, wantCodec, wantRate, tail)
		}
	})
	t.Run("seekable source restores the position", func(t *testing.T) {
		stream := bytes.NewReader(append([]byte("prefix data "), flac...))
		if _, err := stream.Seek(12, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if gotCodec, gotRate := audio.ReadSourceFormat(stream); gotCodec != wantCodec || gotRate != wantRate {
			t.Fatalf("source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantCodec, wantRate)
		}
		if offset, err := stream.Seek(0, io.SeekCurrent); offset != 12 || err != nil {
			t.Fatalf("position after probe = %d, %v, want 12", offset, err)
		}
	})
	t.Run("pipe that cannot seek", func(t *testing.T) {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := reader.Close(); err != nil {
				t.Error(err)
			}
		})
		if _, err := writer.Write(flac); err != nil {
			_ = writer.Close()
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if gotCodec, gotRate := audio.ReadSourceFormat(reader); gotCodec != wantCodec || gotRate != wantRate {
			t.Fatalf("pipe source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantCodec, wantRate)
		}
	})
}
