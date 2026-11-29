package audio_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"testing"

	_ "github.com/BeatGlow/audio/codec/all"

	"github.com/BeatGlow/audio"
)

func TestReadSourceFormatProbesStreamsAndPreservesSeekablePosition(t *testing.T) {
	flac := make([]byte, 42)
	copy(flac, "fLaC\x80\x00\x00\x22")
	binary.BigEndian.PutUint16(flac[8:], 4096)
	binary.BigEndian.PutUint16(flac[10:], 4096)
	binary.BigEndian.PutUint32(flac[18:], (48_000<<12)|(1<<9)|(23<<4))
	want := audio.SourceFormat{
		Codec:        "FLAC",
		SampleRateHz: 48_000,
	}
	t.Run("buffer consumes only the header", func(t *testing.T) {
		tail := "untouched samples"
		stream := bytes.NewBuffer(append(append([]byte(nil), flac...), tail...))
		if got := audio.ReadSourceFormat(stream); got != want || stream.String() != tail {
			t.Fatalf("quality = %+v, remaining buffer = %q, want %+v and %q", got, stream, want, tail)
		}
	})
	t.Run("seekable source restores the position", func(t *testing.T) {
		stream := bytes.NewReader(flac)
		if _, err := stream.Seek(12, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		if got := audio.ReadSourceFormat(stream); got != want {
			t.Fatalf("quality = %+v, want %+v", got, want)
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
		if got := audio.ReadSourceFormat(reader); got != want {
			t.Fatalf("pipe quality = %+v, want %+v", got, want)
		}
	})
}
