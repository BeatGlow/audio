package sacd_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"math/rand/v2"
	"os"
	"testing"
)

const (
	sectorBytes = 2048
	frameBytes  = 4704 // Per channel.
)

// areaSpec describes one audio area of a synthetic disc.
type areaSpec struct {
	channels int
	dst      bool
	frames   int
	tracks   [][2]int // Start and length in frames.
	missing  map[int]bool
}

// imageSpec describes a synthetic disc. stored is the sector size: 2048,
// 2064 or 2054.
type imageSpec struct {
	areas  []areaSpec // Stereo first, then multichannel.
	stored int
}

func timecode(f int) []byte { return []byte{byte(f / 4500), byte(f / 75 % 60), byte(f % 75)} }

// frameData is the payload of a frame: bytes of a DSD frame, or a stand-in
// for a DST frame, which the container does not decode.
func frameData(a areaSpec, area, frame int) []byte {
	r := rand.New(rand.NewPCG(uint64(area*1000+frame), 7))
	n := a.channels * frameBytes
	if a.dst {
		n = 1500 + r.IntN(4000)
	}
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(r.Uint32())
	}
	return data
}

// sacdSectors packs the frames of an area into audio sectors.
func sacdSectors(a areaSpec, area int) [][]byte {
	var out [][]byte
	for f := 0; f < a.frames; f++ {
		if a.missing[f] {
			continue
		}
		data := frameData(a, area, f)
		var chunks [][]byte
		for first := true; len(data) > 0; first = false {
			limit := 2045
			if first {
				limit = 2042
			}
			n := min(limit, len(data))
			chunks = append(chunks, data[:n])
			data = data[n:]
		}
		for i, chunk := range chunks {
			sector := make([]byte, sectorBytes)
			header := byte(1 << 5)
			if a.dst {
				header |= 1
			}
			word := uint16(2<<11) | uint16(len(chunk))
			at := 3
			if i == 0 {
				header |= 1 << 2
				word |= 0x8000
				at = 3 + 3
				if a.dst {
					at++
				}
			}
			sector[0] = header
			binary.BigEndian.PutUint16(sector[1:], word)
			if i == 0 {
				copy(sector[3:], timecode(f))
				if a.dst {
					sector[6] = byte(len(chunks)) << 2
				}
			}
			copy(sector[at:], chunk)
			out = append(out, sector)
		}
	}
	return out
}

// buildImage assembles a disc: a master TOC at sector 510, an area TOC of
// three sectors per area, then the audio of each area.
func buildImage(spec imageSpec) []byte {
	var sectors [][]byte
	blank := func() []byte { return make([]byte, sectorBytes) }
	for len(sectors) < 510 {
		sectors = append(sectors, blank())
	}
	master := make([]byte, 10*sectorBytes)
	copy(master, "SACDMTOC")
	master[8] = 1
	next := 540
	var areaTOCs [][]byte
	var audio [][][]byte
	for i, a := range spec.areas {
		tocAt := 520 + 4*i
		audioSectors := sacdSectors(a, i)
		first := next
		last := next + len(audioSectors) - 1
		next += len(audioSectors) + 8
		binary.BigEndian.PutUint32(master[64+8*i:], uint32(tocAt))
		binary.BigEndian.PutUint16(master[84+2*i:], 3)

		toc := make([]byte, 3*sectorBytes)
		id := "TWOCHTOC"
		if i == 1 || len(spec.areas) == 1 && a.channels > 2 {
			id = "MULCHTOC"
		}
		copy(toc, id)
		toc[32] = byte(a.channels)
		copy(toc[64:], timecode(a.frames))
		toc[69] = byte(len(a.tracks))
		binary.BigEndian.PutUint32(toc[72:], uint32(first))
		binary.BigEndian.PutUint32(toc[76:], uint32(last))
		copy(toc[sectorBytes:], "SACDTRL1")
		copy(toc[2*sectorBytes:], "SACDTRL2")
		for k, tr := range a.tracks {
			copy(toc[2*sectorBytes+8+4*k:], timecode(tr[0]))
			copy(toc[2*sectorBytes+1028+4*k:], timecode(tr[1]))
		}
		areaTOCs = append(areaTOCs, toc)
		audio = append(audio, audioSectors)
		_ = tocAt
	}
	for s := 0; s < 10; s++ {
		sectors = append(sectors, master[s*sectorBytes:(s+1)*sectorBytes])
	}
	for len(sectors) < 520 {
		sectors = append(sectors, blank())
	}
	for i, toc := range areaTOCs {
		for len(sectors) < 520+4*i {
			sectors = append(sectors, blank())
		}
		for s := 0; s < 3; s++ {
			sectors = append(sectors, toc[s*sectorBytes:(s+1)*sectorBytes])
		}
		sectors = append(sectors, blank())
	}
	for len(sectors) < 540 {
		sectors = append(sectors, blank())
	}
	for _, a := range audio {
		sectors = append(sectors, a...)
		for range 8 {
			sectors = append(sectors, blank())
		}
	}
	stored := spec.stored
	if stored == 0 {
		stored = sectorBytes
	}
	pre := map[int]int{2048: 0, 2064: 12, 2054: 6}[stored]
	out := make([]byte, 0, len(sectors)*stored)
	for _, s := range sectors {
		out = append(out, make([]byte, pre)...)
		out = append(out, s...)
		out = append(out, make([]byte, stored-pre-sectorBytes)...)
	}
	return out
}

// fixtureImage is the repository's two-area disc with DST frames, in
// 2064-byte sectors.
func fixtureImage(t testing.TB) []byte {
	t.Helper()
	f, err := os.Open("../../../testdata/sacd-2064.iso.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// plainSectors strips the extra bytes of 2064-byte sectors.
func plainSectors(image []byte) []byte {
	var out bytes.Buffer
	for at := 0; at+2064 <= len(image); at += 2064 {
		out.Write(image[at+12 : at+12+2048])
	}
	return out.Bytes()
}
