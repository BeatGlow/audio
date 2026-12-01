package truehd_test

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/codec/truehd/header"
	"github.com/BeatGlow/audio/internal/truehd"
)

func TestDecoderReconstructsNativePCMBitForBit(t *testing.T) {
	for _, tc := range []struct {
		fixture string
		rate    int
		layout  audio.Layout
		frames  int
		hash    string
	}{
		{
			fixture: "48000-2.1.thd",
			rate:    48000,
			frames:  1152,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.Subwoofer,
			},
			hash: "f1f7980977dcc92b1605f95beca68d6a6266431f58bf0f7fc59ba8a80f6ea611",
		},
		{
			fixture: "48000-3.0.thd",
			rate:    48000,
			frames:  1152,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
			},
			hash: "ec3c2f5b32b8f87e870b90e01463743cadb4eeddaf9cf43b0969438cb9dc1589",
		},
		{
			fixture: "48000-3.1.thd",
			rate:    48000,
			frames:  1536,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
			},
			hash: "20285a81137c8a6d055101181247e82f91f14ba1062aa1df547bd557893496a0",
		},
		{
			fixture: "48000-4.0.thd",
			rate:    48000,
			frames:  1536,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.BackCenter,
			},
			hash: "1488ab238d922ee6901ac785fa943915405345cd4761aa2ba75fc367037d340f",
		},
		{
			fixture: "48000-4.1.thd",
			rate:    48000,
			frames:  1920,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.BackCenter,
			},
			hash: "84672158558dcd7dcd70735b993ea2a0e24fc340501383893717a0e9c6e7c429",
		},
		{
			fixture: "48000-5.0-side.thd",
			rate:    48000,
			frames:  1920,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.SideLeft,
				audio.SideRight,
			},
			hash: "2288a54b1bab0de6f4e2eab0777b4c56f99c84ab3eb4ce4db9c1252f872863cf",
		},
		{
			fixture: "48000-51.thd",
			rate:    48000,
			frames:  2880,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.SideLeft,
				audio.SideRight,
			},
			hash: "6d8a5e3035f0f1c68172a5a801d6e3aa5bf496c66e884c0fe4b5fddafbc6e1d2",
		},
		{
			fixture: "48000-71.thd",
			rate:    48000,
			frames:  800,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.SideLeft,
				audio.SideRight,
				audio.BackLeft,
				audio.BackRight,
			},
			hash: "fbfa5bac4e6a60223e704aeeb7b9284079cf8cb09c209087f6aa1c1975757017",
		},
		{
			fixture: "48000-71-objects.thd",
			rate:    48000,
			frames:  800,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
				audio.FrontCenter,
				audio.Subwoofer,
				audio.SideLeft,
				audio.SideRight,
				audio.BackLeft,
				audio.BackRight,
			},
			hash: "fbfa5bac4e6a60223e704aeeb7b9284079cf8cb09c209087f6aa1c1975757017",
		},
		{
			fixture: "96000-stereo.thd",
			rate:    96000,
			frames:  2016,
			layout: audio.Layout{
				audio.FrontLeft,
				audio.FrontRight,
			},
			hash: "3782d860c1d165f7b0b428cd2efc25178504aab0f481b144119258b15922621f",
		},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			data := fixture(t, tc.fixture)
			var d truehd.Decoder
			hash := sha256.New()
			frames := 0
			for len(data) > 0 {
				unit := firstUnit(t, data)
				block, err := d.Decode(unit)
				if err != nil {
					t.Fatalf("decoded %d frames before error: %v", frames, err)
				}
				if len(block) != len(tc.layout) {
					t.Fatalf("decoded %d channels, want %d", len(block), len(tc.layout))
				}
				for i := range block.Frames() {
					for _, plane := range block {
						sample := plane[i]
						hash.Write([]byte{byte(sample), byte(sample >> 8), byte(sample >> 16)})
					}
				}
				frames += block.Frames()
				data = data[len(unit):]
			}
			wantFormat := audio.Format{
				RateHz: tc.rate,
				Layout: tc.layout,
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 24,
				},
			}
			if got := d.PCMFormat(); !got.Equal(wantFormat) {
				t.Fatalf("decoded format = %+v, want %+v", got, wantFormat)
			}
			if got := hex.EncodeToString(hash.Sum(nil)); frames != tc.frames || got != tc.hash {
				t.Fatalf(
					"decoded %d frames and PCM SHA256 %s, want %d frames and %s",
					frames,
					got,
					tc.frames,
					tc.hash,
				)
			}
		})
	}
}

func TestDecoderChecksObjectSubstreamBoundsAndChecksums(t *testing.T) {
	unit := firstUnit(t, fixture(t, "48000-71-objects.thd"))
	// The generated first unit has a four-byte header, a 28-byte major
	// sync, and four two-byte entries. The final segment ends at EOF.
	const directoryStart = 32
	const objectEntry = directoryStart + 6
	const payloadStart = directoryStart + 8
	setEntry := func(data []byte, offset int, value uint16) {
		delta := binary.BigEndian.Uint16(data[offset:]) ^ value
		binary.BigEndian.PutUint16(data[offset:], value)
		// Preserve access-unit parity so the substream check is what fails.
		delta ^= delta >> 8
		data[0] ^= byte((delta ^ (delta >> 4)) << 4)
	}
	for _, tc := range []struct {
		name   string
		damage func([]byte)
	}{
		{
			"object segment extends past access unit",
			func(data []byte) {
				entry := binary.BigEndian.Uint16(data[objectEntry:])
				setEntry(data, objectEntry, entry|0x0fff)
			},
		},
		{
			"object segment checksum is invalid",
			func(data []byte) {
				data[len(data)-1] ^= 1
			},
		},
		{
			"channel segment checksum is invalid",
			func(data []byte) {
				end := payloadStart + 2*int(binary.BigEndian.Uint16(data[directoryStart:])&0x0fff)
				data[end-1] ^= 1
			},
		},
		{
			"object restart is in a channel substream",
			func(data []byte) {
				channelEntry := binary.BigEndian.Uint16(data[objectEntry-2:])
				channelStart := payloadStart + 2*int(binary.BigEndian.Uint16(data[objectEntry-4:])&0x0fff)
				objectStart := payloadStart + 2*int(channelEntry&0x0fff)
				channel := slices.Clone(data[channelStart:objectStart])
				object := data[objectStart:]
				newEnd := channelStart + copy(data[channelStart:], object)
				copy(data[newEnd:], channel)
				setEntry(data, objectEntry-2, channelEntry&0xf000|uint16((newEnd-payloadStart)/2))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corrupt := slices.Clone(unit)
			tc.damage(corrupt)
			var decoder truehd.Decoder
			block, err := decoder.Decode(corrupt)
			if block.Frames() != 0 || !errors.Is(err, header.ErrMalformed) {
				t.Fatalf(
					"damaged object-bearing unit returned %d frames and %v, want malformed error",
					block.Frames(),
					err,
				)
			}
		})
	}
}
