package audio_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/aac"
	"github.com/BeatGlow/audio/codec/aiff"
	"github.com/BeatGlow/audio/codec/mp3"
	"github.com/BeatGlow/audio/codec/wave"
	"github.com/BeatGlow/audio/tag"
)

func TestLeadingID3EncodersRoundTripArtwork(t *testing.T) {
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewNRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	cover := tag.NewArtwork("image/png", tag.ArtworkFront, "Cover", int64(imageData.Len()),
		func(context.Context) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(imageData.Bytes())), nil
		})
	metadata := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Tagged audio"}}}, []tag.Artwork{cover})
	pcm := streamFormat(44100, audio.MonoLayout, audio.FloatPCM, 32)
	samples := audio.Buffer[float32]{{0}}
	for _, format := range []struct {
		name string
		spec audio.EncoderSpec
	}{
		{name: "AAC ADTS", spec: aac.ADTS{}},
		{name: "MP3", spec: mp3.CBR{}},
	} {
		t.Run(format.name, func(t *testing.T) {
			var dst bytes.Buffer
			encodeTestPCM(t, &dst, format.spec, pcm, samples, audio.WithEncodeFrameCount(1),
				audio.WithEncodeMetadata(metadata), audio.WithStrictEncodeMetadata())
			if !bytes.HasPrefix(dst.Bytes(), []byte("ID3\x04")) {
				t.Fatal("missing leading ID3v2.4 tag")
			}
			decoder, err := audio.NewDecoder[float32](t.Context(), bytes.NewReader(dst.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = decoder.Close() })
			got := decoder.Metadata()
			if got.Title() != metadata.Title() {
				t.Errorf("decoded title = %q, want %q", got.Title(), metadata.Title())
			}
			pictures := got.Artwork()
			if len(pictures) != 1 || pictures[0].MIMEType != cover.MIMEType ||
				pictures[0].Role != cover.Role || pictures[0].Description != cover.Description {
				t.Fatalf("decoded artwork = %+v, want the front cover", pictures)
			}
			reader, err := pictures[0].Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			imageBytes, err := io.ReadAll(reader)
			if err := errors.Join(err, reader.Close()); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(imageBytes, imageData.Bytes()) {
				t.Fatal("decoded cover bytes differ from the original")
			}
		})
	}
}

func TestID3EncoderMetadataAndWriteFailures(t *testing.T) {
	pcm := streamFormat(44100, audio.MonoLayout, audio.FloatPCM, 32)
	station := []tag.SourceTag{{Key: tag.Station, Values: []string{"Live station"}}}
	artworkErr := errors.New("artwork read failed")
	writeErr := errors.New("destination write failed")
	for _, format := range []struct {
		name string
		spec audio.EncoderSpec
	}{
		{name: "AAC ADTS", spec: aac.ADTS{}},
		{name: "MP3", spec: mp3.CBR{}},
		{name: "WAVE", spec: wave.PCM{}},
		{name: "AIFF-C", spec: aiff.AIFC{Compression: aiff.Float32}},
	} {
		t.Run(format.name, func(t *testing.T) {
			for _, test := range []struct {
				name    string
				strict  bool
				cancel  bool
				wantErr error
			}{
				{name: "strict rejects unsupported metadata before opening artwork", strict: true, wantErr: audio.ErrUnsupportedEncodeOption},
				{name: "default still reports artwork read errors", wantErr: artworkErr},
				{name: "cancellation during artwork preparation", cancel: true, wantErr: context.Canceled},
			} {
				t.Run(test.name, func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					cover := tag.NewArtwork("image/png", tag.ArtworkFront, "", -1, func(context.Context) (io.ReadCloser, error) {
						if test.strict {
							t.Error("artwork opened before strict metadata validation")
						}
						if test.cancel {
							cancel()
							return io.NopCloser(bytes.NewReader(nil)), nil
						}
						return io.NopCloser(iotest.ErrReader(artworkErr)), nil
					})
					options := []audio.EncodeOption{audio.WithEncodeFrameCount(1),
						audio.WithEncodeMetadata(tag.NewMetadata(station, []tag.Artwork{cover}))}
					if test.strict {
						options = append(options, audio.WithStrictEncodeMetadata())
					}
					var dst bytes.Buffer
					_, err := audio.NewEncoder[float32](ctx, &dst, format.spec, pcm, options...)
					if !errors.Is(err, test.wantErr) || dst.Len() != 0 {
						t.Fatalf("open returned %v with %d bytes written, want %v and empty output", err, dst.Len(), test.wantErr)
					}
				})
			}
			t.Run("default omits empty or unsupported metadata", func(t *testing.T) {
				var plain, unsupported bytes.Buffer
				samples := audio.Buffer[float32]{{0}}
				encodeTestPCM(t, &plain, format.spec, pcm, samples, audio.WithEncodeFrameCount(1))
				encodeTestPCM(t, &unsupported, format.spec, pcm, samples, audio.WithEncodeFrameCount(1),
					audio.WithEncodeMetadata(tag.NewMetadata(station, nil)))
				if !bytes.Equal(plain.Bytes(), unsupported.Bytes()) || bytes.Contains(plain.Bytes(), []byte("ID3\x04")) {
					t.Fatal("empty or unsupported metadata produced an ID3 tag")
				}
			})
			t.Run("reports destination write errors", func(t *testing.T) {
				dst := id3FailingWriter{err: writeErr}
				metadata := tag.NewMetadata([]tag.SourceTag{{Key: tag.Title, Values: []string{"Tagged audio"}}}, nil)
				enc, err := audio.NewEncoder[float32](t.Context(), dst, format.spec, pcm,
					audio.WithEncodeFrameCount(1), audio.WithEncodeMetadata(metadata))
				if err == nil {
					t.Cleanup(func() { _ = enc.Abort() })
					_, err = enc.WriteFrames(audio.Buffer[float32]{{0}})
					if err == nil {
						err = enc.Close()
					}
				}
				if !errors.Is(err, writeErr) {
					t.Fatalf("encoding returned %v, want %v", err, writeErr)
				}
			})
		})
	}
}

type id3FailingWriter struct{ err error }

func (w id3FailingWriter) Write([]byte) (int, error) { return 0, w.err }
