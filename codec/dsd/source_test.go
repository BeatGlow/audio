package dsd_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/dsd/bitstream"
	"github.com/BeatGlow/audio/codec/dsd/header"
	"github.com/BeatGlow/audio/tag"
)

func TestRawDSDFeedsDoPAndThePCMDecoder(t *testing.T) {
	wantDoP := []byte{0x34, 0x80, 0x05, 0xa5, 0x12, 0x05, 0x69, 0xe9, 0xfa, 0x69, 0x09, 0xfa}
	packed := []byte{0x80, 0x12, 0x34, 0xa5, 0xf1, 0x00}
	lsb := slices.Clone(packed)
	for i := range lsb {
		lsb[i] = bits.Reverse8(lsb[i])
	}
	format := audio.DSDFormat{RateHz: 2822400, Layout: audio.StereoLayout, SampleCount: 19}
	raw, err := bitstream.OpenRawDSD(t.Context(), bytes.NewReader(lsb), format, bitstream.DSDLSBFirst)
	if err != nil {
		t.Fatal(err)
	}
	defer func(source audio.DSDSource) { _ = source.Close() }(raw)
	dop, err := audio.NewDoPReader(raw)
	if err != nil {
		t.Fatal(err)
	}
	if dop.PCMFormat().RateHz != 176400 {
		t.Fatalf("DoP carrier rate = %d", dop.PCMFormat().RateHz)
	}
	buf := make([]byte, 3)
	var got []byte
	for {
		n, err := dop.Read(buf)
		got = append(got, buf[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(got, wantDoP) {
		t.Fatalf("DoP words = %x, want %x", got, wantDoP)
	}
	raw, err = bitstream.OpenRawDSD(t.Context(), bytes.NewReader(packed), format, bitstream.DSDMSBFirst)
	if err != nil {
		t.Fatal(err)
	}
	pcm, err := bitstream.DecodeDSD[float64](t.Context(), raw, 768000)
	if err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	defer func() { _ = pcm.Close() }()
	if frames := len(readAllDSD(t, pcm)[0]); frames != 6 {
		t.Fatalf("raw PCM produced %d frames, want 6", frames)
	}
}

func TestWavPackDSDAndDSDIFFDSTPreserveTheOriginalBits(t *testing.T) {
	tests := []struct {
		name, file    string
		samples       int64
		channelHashes []string
	}{
		{
			name: "WavPack", file: "../testdata/stereo-dsd.wv", samples: 32768,
			channelHashes: []string{
				dsdHash(bytes.Repeat([]byte{0x19, 0xb3, 0xc6, 0xd4}, 1024)),
				dsdHash(bytes.Repeat([]byte{0xd5, 0xe4, 0x96, 0x87}, 1024)),
			},
		},
		{
			name: "DST DFF", file: "../testdata/stereo-dst.dff", samples: 2 * 37632,
			channelHashes: []string{
				"799f7b5f26caf6f213c167627a7b736d55b1b62a38c9f6fa9b5b981c9d21fa0a",
				"c1c5fe61e696df7b40d008aba1b1b944bb076df3b9cabf49fcf7a0c43ff8200f",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			wantCodec, wantRate := header.Identifier, 2822400
			if gotCodec, gotRate := audio.ReadSourceFormat(bytes.NewReader(data)); gotCodec != wantCodec || gotRate != wantRate {
				t.Fatalf("source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantCodec, wantRate)
			}
			source, err := bitstream.OpenDSD(t.Context(), bytes.NewBuffer(data))
			if err != nil {
				t.Fatal(err)
			}
			assertPackedDSD(t, source, tc.samples, tc.channelHashes)
			filePCM := openTestDSD(t, bytes.NewReader(data), 176400)
			streamPCM := openTestDSD(t, bytes.NewBuffer(data), 176400)
			file, stream := readAllDSD(t, filePCM), readAllDSD(t, streamPCM)
			if int64(len(file[0])) != tc.samples/16 || !slices.Equal(file[0], stream[0]) || !slices.Equal(file[1], stream[1]) {
				t.Fatal("PCM from the file and forward-only reader differ")
			}
		})
	}
}

func TestOpenDSDUsesPureGoForMultichannelWavPack(t *testing.T) {
	data, err := os.ReadFile("../testdata/wavpack-dsd-6ch.wv")
	if err != nil {
		t.Fatal(err)
	}
	source, err := bitstream.OpenDSD(t.Context(), bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	format := source.DSDFormat()
	if format.RateHz != 2822400 || format.SampleCount != 8192*8 || len(format.Layout) != 6 {
		t.Fatalf("WavPack DSD format = %+v, want six-channel DSD64 with 8192 samples", format)
	}
	packed, err := io.ReadAll(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != 8192*6 {
		t.Fatalf("decoded %d packed bytes, want %d", len(packed), 8192*6)
	}
}

func TestSACDReadsTheSelectedTrackAndArea(t *testing.T) {
	image := readSACDTestImage(t)
	for _, tc := range []struct {
		name    string
		options bitstream.SACDOptions
		frames  int64
		hashes  []string
	}{
		{
			name: "stereo track 2", options: bitstream.SACDOptions{Track: 2}, frames: 4,
			hashes: []string{
				"c4456dced78b7da9ea089173372eea42e4d7204ff9f87a5e94e39634ae5c39c4",
				"047f747d322a53fe110033c618d08e555128744495b505a0977948cd51061359",
			},
		},
		{
			name: "multichannel area", options: bitstream.SACDOptions{Multichannel: true}, frames: 4,
			hashes: []string{
				"1bb78f914cd38cf17592224df4f65ad1ecfdfbd3b72eecb1f2563a003a210bfe",
				"af451a7644a34db331b3bae03aa849ba7056d59c2c56e9eb1c6016f152a0a799",
				"624438b1ba8a25c075d1ed20efda0c0f38444dce06d161d9753b63bde2f5b121",
				"4e0b5cfcab8c9ecdd74f9104fe569e8013518c280aa1add14a0b8748f0fe7d75",
				"fb815909f776107b8a8cb1d38c7df83b489777262cc97877b85d50c7ea1d9d25",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, err := bitstream.OpenSACD(t.Context(), bytes.NewReader(image), int64(len(image)), tc.options)
			if err != nil {
				t.Fatal(err)
			}
			assertPackedDSD(t, source, tc.frames*37632, tc.hashes)
		})
	}
}

func TestSACDTrackSelectionMatchesAudioCDSemantics(t *testing.T) {
	image := readSACDTestImage(t)
	pregap := slices.Clone(image)
	// Move the first track's start from frame 0 to frame 1 and shorten it
	// accordingly. The recorded audio before track 1 remains in the area.
	toc := bytes.Index(pregap, []byte("SACDTRL2"))
	if toc < 0 || pregap[toc+10] != 0 || pregap[toc+1030] != 2 {
		t.Fatal("unexpected stereo track timecodes in the SACD fixture")
	}
	pregap[toc+10], pregap[toc+1030] = 1, 1

	for _, tc := range []struct {
		name    string
		image   []byte
		options []audio.DecodeOption
		track   string
		frames  int
		wantErr error
	}{
		{name: "whole area", image: pregap, frames: 6},
		{name: "first numbered track", image: pregap, options: []audio.DecodeOption{audio.WithTrack(1)}, track: "1", frames: 1},
		{name: "second numbered track", image: image, options: []audio.DecodeOption{audio.WithTrack(2)}, track: "2", frames: 4},
		{name: "first pregap", image: pregap, options: []audio.DecodeOption{audio.WithTrack(0)}, track: "0", frames: 1},
		{name: "missing pregap", image: image, options: []audio.DecodeOption{audio.WithTrack(0)}, wantErr: audio.ErrInvalidTrack},
		{name: "missing track", image: image, options: []audio.DecodeOption{audio.WithTrack(3)}, wantErr: audio.ErrInvalidTrack},
		{name: "negative track", image: image, options: []audio.DecodeOption{audio.WithTrack(-1)}, wantErr: audio.ErrInvalidTrack},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Probe from the input's current position, even inside a larger file.
			r := bytes.NewReader(append([]byte("prefix"), tc.image...))
			if _, err := r.Seek(6, io.SeekStart); err != nil {
				t.Fatal(err)
			}
			options := append(slices.Clone(tc.options), audio.WithSampleRate(48000))
			dec, err := audio.NewDecoder[float64](t.Context(), r, options...)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("open returned %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = dec.Close() }()
			assertSACDTrackMetadata(t, dec.Metadata(), tc.track)
			want := int64(tc.frames * 48000 / 75)
			if count, ok := dec.(audio.FrameCounter).FrameCount(); !ok || count != want {
				t.Fatalf("frame count = %d, %v, want %d", count, ok, want)
			}
			rate := dec.PCMFormat().RateHz
			block := readAllDSD(t, dec)
			if rate != 48000 || int64(len(block[0])) != want {
				t.Fatalf("decoded %d frames at %d Hz, want %d frames at 48000 Hz", len(block[0]), rate, want)
			}
		})
	}

	t.Run("packed selection reaches PCM", func(t *testing.T) {
		// The shared option overrides the former SACD-specific selector.
		source, err := bitstream.OpenSACD(t.Context(), bytes.NewReader(pregap), int64(len(pregap)),
			bitstream.SACDOptions{Track: 2}, audio.WithTrack(0))
		if err != nil {
			t.Fatal(err)
		}
		dec, err := bitstream.DecodeDSD[float64](t.Context(), source, 48000)
		if err != nil {
			_ = source.Close()
			t.Fatal(err)
		}
		defer func() { _ = dec.Close() }()
		assertSACDTrackMetadata(t, dec.Metadata(), "0")
		if got := len(readAllDSD(t, dec)[0]); got != 48000/75 {
			t.Fatalf("decoded pregap length = %d", got)
		}
	})
}

func assertSACDTrackMetadata(t *testing.T, metadata tag.Metadata, track string) {
	t.Helper()
	normalized := track
	if track == "0" {
		// As with CD-DA, zero is retained in the source tag. The normalized
		// TrackNumber API only reports positive numbers.
		normalized = ""
	}
	if metadata.TrackNumber() != normalized || metadata.TrackCount() != 2 {
		t.Fatalf("SACD track metadata = %q of %d, want %q and count 2",
			metadata.TrackNumber(), metadata.TrackCount(), normalized)
	}
	for _, field := range metadata.SourceTags() {
		if field.Key == tag.TrackNumber {
			if !slices.Equal(field.Values, []string{track}) {
				t.Fatalf("SACD source track values = %v, want %q", field.Values, track)
			}
			return
		}
	}
	if track != "" {
		t.Fatalf("missing SACD source track tag %q", track)
	}
}

func TestSACDRemoteReadsPhysicalDiscProtocolWithShortSectorReplies(t *testing.T) {
	image := readSACDTestImage(t)
	const storedBytes, sectorBytes = 2064, 2048
	sectors := len(image) / storedBytes
	plain := make([]byte, sectors*sectorBytes)
	for sector := range sectors {
		start := sector*storedBytes + 12
		copy(plain[sector*sectorBytes:], image[start:start+sectorBytes])
	}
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
		if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
			finished <- err
			return
		}
		finished <- serveSACDTestDisc(conn, plain)
	}()
	source, err := bitstream.OpenSACDRemote(t.Context(), server.Addr().String(), bitstream.SACDOptions{}, audio.WithTrack(2))
	if err != nil {
		t.Fatal(err)
	}
	assertSACDTrackMetadata(t, source.(interface{ Metadata() tag.Metadata }).Metadata(), "2")
	assertPackedDSD(t, source, 4*37632, []string{
		"c4456dced78b7da9ea089173372eea42e4d7204ff9f87a5e94e39634ae5c39c4",
		"047f747d322a53fe110033c618d08e555128744495b505a0977948cd51061359",
	})
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func serveSACDTestDisc(conn net.Conn, image []byte) error {
	const sectorSize = 2048
	reader := bufio.NewReader(conn)
	sectors := uint64(len(image) / sectorSize)
	for request := 0; ; request++ {
		var values [3]uint64
		for i, wantKey := range []byte{8, 16, 24} {
			key, err := reader.ReadByte()
			if err != nil {
				return err
			}
			if key != wantKey {
				return fmt.Errorf("SACD request key %d, want %d", key, wantKey)
			}
			values[i], err = binary.ReadUvarint(reader)
			if err != nil {
				return err
			}
		}
		if end, err := reader.ReadByte(); end != 0 || err != nil {
			return fmt.Errorf("invalid SACD request terminator: %d, %v", end, err)
		}
		command, offset, count := values[0], values[1], values[2]
		if request == 0 && command != 1 || request == 1 && command != 4 ||
			request == 2 && (command != 3 || offset != 0 || count != 1) {
			return fmt.Errorf("invalid SACD session setup: %v", values)
		}
		reply := []byte{8, byte(command), 16}
		switch command {
		case 1:
			reply = append(reply, 0)
		case 2:
			return nil
		case 3:
			if offset >= sectors || count < 1 || count > sectors-offset {
				return fmt.Errorf("SACD client read outside its advertised disc")
			}
			served := min(count, 3)
			reply = binary.AppendUvarint(reply, served)
			reply = binary.AppendUvarint(append(reply, 26), served*sectorSize)
			reply = append(reply, image[offset*sectorSize:(offset+served)*sectorSize]...)
		case 4:
			reply = binary.AppendUvarint(reply, sectors)
		default:
			return fmt.Errorf("unexpected SACD command %d", command)
		}
		reply = append(reply, 0)
		if _, err := conn.Write(reply); err != nil {
			return err
		}
	}
}

func readSACDTestImage(t *testing.T) []byte {
	t.Helper()
	input, err := os.Open("../testdata/sacd-2064.iso.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = input.Close() }()
	compressed, err := gzip.NewReader(input)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = compressed.Close() }()
	image, err := io.ReadAll(compressed)
	if err != nil {
		t.Fatal(err)
	}
	return image
}

func assertPackedDSD(t *testing.T, source audio.DSDSource, samples int64, hashes []string) {
	t.Helper()
	defer func() { _ = source.Close() }()
	format := source.DSDFormat()
	if format.RateHz != 2822400 || format.SampleCount != samples || len(format.Layout) != len(hashes) {
		t.Fatalf("DSD format = %+v, expected DSD64 with %d samples and %d channels", format, samples, len(hashes))
	}
	packed, err := io.ReadAll(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(packed) != int(samples/8)*len(hashes) {
		t.Fatalf("packed length = %d, want %d", len(packed), int(samples/8)*len(hashes))
	}
	for ch, want := range hashes {
		plane := make([]byte, samples/8)
		for i := range plane {
			plane[i] = packed[i*len(hashes)+ch]
		}
		if got := dsdHash(plane); got != want {
			t.Fatalf("channel %d hash = %s, want %s", ch, got, want)
		}
	}
}

func dsdHash(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
