package ape_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/ape"
	"github.com/BeatGlow/audio/codec/ape/header"
)

func TestAPERecoversVendorEncodedPCM(t *testing.T) {
	for _, tc := range []struct {
		name            string
		depth, channels int
		frames          int64
		digest          string
	}{
		{name: "fast8", depth: 8, channels: 2, frames: 47, digest: "79e26680f8ffcfe8fb276f452bcbdda5d36d2c606e4d7b8f2c9fc5e291f9d474"},
		{name: "normal16-seek", depth: 16, channels: 2, frames: 73759, digest: "114ca16d279fc45daa19bc005eb242aaee456f83595901b8a3746261707beee3"},
		{name: "high24", depth: 24, channels: 1, frames: 93, digest: "8c1c5de34f452a55b28b31897d38002fb83810b17845ccc612b5ef14280975a7"},
		{name: "extra-high24", depth: 24, channels: 2, frames: 143, digest: "d75c89a3f85f59aa1d321a3011f29ceaf2dfcb69761ab8604ccbf143e7c2752a"},
		{name: "insane32", depth: 32, channels: 2, frames: 1320, digest: "e2ca5f1b0cc65e1b217b05fc74d5550b42d87d4216812fab16e49e67edd29df7"},
		{name: "archive2100-fast-seek", depth: 16, channels: 1, frames: 9228, digest: "ae5a8ffaa235d54f3c7748d227edb9437afeabca22580123aaadfd07710cb35f"},
		{name: "archive2100-normal16", depth: 16, channels: 1, frames: 1024, digest: "dfd2cf87771d965a89dd10c87123fbea1acd3b90e54e37e1268a979f83dbdba5"},
		{name: "archive2100-high16", depth: 16, channels: 1, frames: 1024, digest: "dfd2cf87771d965a89dd10c87123fbea1acd3b90e54e37e1268a979f83dbdba5"},
		{name: "archive3510-fast8", depth: 8, channels: 1, frames: 1024, digest: "e482a047c3054255b2198142ed3c698f182866fb2e24fd7580fbb6e69f70bc86"},
		{name: "archive3510-normal16", depth: 16, channels: 1, frames: 1024, digest: "dfd2cf87771d965a89dd10c87123fbea1acd3b90e54e37e1268a979f83dbdba5"},
		{name: "archive3510-high16", depth: 16, channels: 1, frames: 1024, digest: "dfd2cf87771d965a89dd10c87123fbea1acd3b90e54e37e1268a979f83dbdba5"},
		{name: "archive3510-extra16", depth: 16, channels: 1, frames: 512, digest: "70bbc331dd488aacae6896481ad606818dc23baa4b249081f84556a3fcb26932"},
		{name: "archive3800-fast-seek", depth: 16, channels: 1, frames: 9228, digest: "ae5a8ffaa235d54f3c7748d227edb9437afeabca22580123aaadfd07710cb35f"},
		{name: "archive3880-normal16", depth: 16, channels: 2, frames: 1024, digest: "9a47de234e3f9e4bfdad41af63f6494117bd6fe83a35ea58376c5a28c74a1911"},
		{name: "archive3920-normal16", depth: 16, channels: 2, frames: 1024, digest: "9a47de234e3f9e4bfdad41af63f6494117bd6fe83a35ea58376c5a28c74a1911"},
		{name: "archive3920-high-short", depth: 16, channels: 2, frames: 19, digest: "4f940e77f718462e0a9f6365d7f6381c9b68d3a71f0daf16ec342779301aa44e"},
		{name: "archive3800-high16", depth: 16, channels: 1, frames: 1024, digest: "dfd2cf87771d965a89dd10c87123fbea1acd3b90e54e37e1268a979f83dbdba5"},
		{name: "archive3920-normal-tail", depth: 16, channels: 1, frames: 512, digest: "70bbc331dd488aacae6896481ad606818dc23baa4b249081f84556a3fcb26932"},
		{name: "archive3800-extra16", depth: 16, channels: 1, frames: 512, digest: "70bbc331dd488aacae6896481ad606818dc23baa4b249081f84556a3fcb26932"},
		{name: "archive3920-extra16", depth: 16, channels: 1, frames: 512, digest: "70bbc331dd488aacae6896481ad606818dc23baa4b249081f84556a3fcb26932"},
		{name: "synthetic0000-fast16", depth: 16, channels: 1, frames: 96, digest: "161526cb5d7c3442ecaeae0562f326765542a020ed997d1544b3015a37a07b3a"},
		{name: "synthetic2700-extra16", depth: 16, channels: 1, frames: 113, digest: "55343c93fea754db8b097f6f7f1b00f51c14be26f3c99e130ff60787fa7b5335"},
		{name: "synthetic3600-high16", depth: 16, channels: 1, frames: 96, digest: "fdf1ca67e23d3d78ca6b3629c532f1dafc8b3a7a36da62f2d1e60415ab766ea5"},
		{name: "synthetic3600-extra16", depth: 16, channels: 1, frames: 113, digest: "9f888fd41951bc4c88743a8394e79bc1119a7e02fb8ac1d0fe43379a31ce3a03"},
		{name: "synthetic3700-high-seek", depth: 16, channels: 1, frames: 9228, digest: "ae5a8ffaa235d54f3c7748d227edb9437afeabca22580123aaadfd07710cb35f"},
		{name: "synthetic3700-extra16", depth: 16, channels: 1, frames: 113, digest: "2762ae1f397b6a312acce79ae70f09013dac9b1747e950531021498542f30fcd"},
		{name: "synthetic3821-unsigned-zero", depth: 8, channels: 1, frames: 19, digest: "d6fd62f5ce537d90ea3ea45841b17f34d727bcbc4128748cba14fb87c0ffd9d1"},
		{name: "synthetic3900-normal24", depth: 24, channels: 1, frames: 96, digest: "38804999827387ad1fa7c2bfd455892468d75cb3ff026a86f422e054132a0c40"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := readAPEFixture(t, tc.name)
			source := bytes.NewReader(data)
			wantFormatCodec, wantFormatRate := header.Identifier, 44100
			if gotCodec, gotRate := audio.ReadSourceFormat(source); gotCodec != wantFormatCodec || gotRate != wantFormatRate {
				t.Fatalf("source format = %q at %d Hz, want %q at %d Hz", gotCodec, gotRate, wantFormatCodec, wantFormatRate)
			}
			decoder := newDecoder(t, source)
			format := decoder.PCMFormat()
			if len(format.Layout) != tc.channels || format.RateHz != 44100 ||
				format.Encoding != (audio.Encoding{Kind: audio.SignedPCM, Bits: tc.depth}) {
				t.Fatalf("PCM format = %+v, want %d channels of signed %d-bit PCM at 44100 Hz", format, tc.channels, tc.depth)
			}
			counter, ok := decoder.(audio.FrameCounter)
			if !ok {
				t.Fatal("APE decoder does not report its PCM extent")
			}
			if frames, known := counter.FrameCount(); !known || frames != tc.frames {
				t.Fatalf("frame count = (%d, %t), want (%d, true)", frames, known, tc.frames)
			}

			sum := sha256.New()
			var decoded int64
			var scratch []byte
			for {
				block, err := decoder.NextBlock()
				if err != nil {
					if !errors.Is(err, io.EOF) {
						t.Fatal(err)
					}
					break
				}
				decoded += int64(block.Frames())
				scratch = appendPCM(scratch[:0], block, tc.depth)
				_, _ = sum.Write(scratch)
			}
			if digest := fmt.Sprintf("%x", sum.Sum(nil)); digest != tc.digest || decoded != tc.frames {
				t.Fatalf("decoded %d frames, PCM SHA-256 %s, want %d frames and %s", decoded, digest, tc.frames, tc.digest)
			}
		})
	}
}

func TestAPESeekUsesSamplePositionsAndKeepsTags(t *testing.T) {
	data := readAPEFixture(t, "normal16-seek")
	source := bytes.NewReader(data)
	decoder := newDecoder(t, source)
	metadata, err := audio.ReadMetadata(t.Context(), source, source.Size())
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{metadata.Title(), decoder.Metadata().Title()} {
		if title != "APE fixture" {
			t.Fatalf("title = %q, want APE fixture", title)
		}
	}
	seeker, ok := decoder.(audio.FrameSeeker)
	if !ok {
		t.Fatal("APE decoder cannot seek")
	}
	for _, tc := range []struct {
		frame       int64
		left, right int32
	}{
		{frame: 73728, left: 17025, right: -25998},
		{frame: 73727},
		{frame: 73729, left: 23113, right: -8937},
	} {
		if err := seeker.SeekFrame(tc.frame); err != nil {
			t.Fatal(err)
		}
		pcm := audio.Buffer[int32]{make([]int32, 1), make([]int32, 1)}
		n, err := decoder.ReadFrames(pcm)
		if err != nil || n != 1 || pcm[0][0] != tc.left || pcm[1][0] != tc.right {
			t.Fatalf("frame %d = (%d, %d), %d frames, %v, want (%d, %d)", tc.frame, pcm[0][0], pcm[1][0], n, err, tc.left, tc.right)
		}
	}
	if err := seeker.SeekFrame(73759); err != nil {
		t.Fatal(err)
	}
	if _, err := decoder.NextBlock(); !errors.Is(err, io.EOF) {
		t.Fatalf("read at end returned %v, want EOF", err)
	}
}

func TestAPERejectsCorruptPCMBeforeReturningIt(t *testing.T) {
	data := readAPEFixture(t, "fast8")
	seekTable := binary.LittleEndian.Uint32(data[8:]) + binary.LittleEndian.Uint32(data[12:])
	frame := binary.LittleEndian.Uint32(data[seekTable:])
	data[frame] ^= 1 // Flip the low byte of the stored checksum.
	decoder := newDecoder(t, bytes.NewReader(data))
	block, err := decoder.NextBlock()
	if err == nil || errors.Is(err, io.EOF) || block.Frames() != 0 {
		t.Fatalf("corrupted checksum returned %d PCM frames and %v", block.Frames(), err)
	}
}

func newDecoder(t *testing.T, source io.Reader) audio.Decoder[int32] {
	t.Helper()
	decoder, err := audio.NewDecoder[int32](t.Context(), source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = decoder.Close() })
	return decoder
}

func readAPEFixture(t *testing.T, name string) []byte {
	t.Helper()
	text, err := os.ReadFile(filepath.Join("..", "..", "testdata", "ape", name+".b64"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(string(text))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func appendPCM(dst []byte, block audio.Buffer[int32], depth int) []byte {
	for i := range block.Frames() {
		for _, plane := range block {
			sample := plane[i]
			if depth == 8 {
				sample += 128
			}
			for shift := 0; shift < depth; shift += 8 {
				dst = append(dst, byte(sample>>shift))
			}
		}
	}
	return dst
}
