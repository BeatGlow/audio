package sacd_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/container/all"
	"github.com/BeatGlow/audio/media/container/sacd"
)

// countingAt records the ReadAt calls on an input.
type countingAt struct {
	*bytes.Reader
	mu    sync.Mutex
	calls []string
	bytes int64
	far   int // Calls at or past 64 KiB.
}

func (c *countingAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.Reader.ReadAt(p, off)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, fmt.Sprintf("%d@%d", len(p), off))
	c.bytes += int64(n)
	if off >= 64<<10 {
		c.far++
	}
	return n, err
}

// The master TOC signature sits at sector 510 (Scarlet Book part 2, master
// TOC area at sectors 510 to 519). Probe looks there only after every other
// format: the three candidate offsets lie within 8180 bytes, so they cost one
// cached read, and the input container does not read the caller's handle.
func TestProbeReadsOfAnImage(t *testing.T) {
	// The rest of the reads are the demuxer's: the master TOC, the area TOCs
	// and the first audio sectors, each through a 16 KiB cached read.
	reads := map[string]int{
		"fixture": 8, "fixture-plain": 7, "dsd-2048": 6, "dsd-2064": 7, "dsd-2054": 6,
		"dst": 5, "dsd-two-areas": 11, "multichannel-only": 8,
	}
	for _, dc := range discs(t) {
		in := &countingAt{Reader: bytes.NewReader(dc.image)}
		info, err := media.Probe(t.Context(), in)
		if err != nil || info.Container != sacd.Name {
			t.Fatalf("%s: %q, %v", dc.name, info.Container, err)
		}
		// The head of the input, then one read for the signature at every
		// sector size.
		if len(in.calls) != reads[dc.name] || in.calls[0] != "65536@0" || in.calls[1] != fmt.Sprintf("16384@%d", 510*2048) {
			t.Errorf("%s: %d reads %v, want %d", dc.name, len(in.calls), in.calls, reads[dc.name])
		}
	}
}

// A file of another format that is larger than sector 510 costs no read
// there: here a 2 MiB WAVE file (RIFF header, fmt and data chunks) is
// recognized from the head of the input alone.
func TestProbeOfOtherFormatsSkipsSector510(t *testing.T) {
	const data = 2 << 20
	var b bytes.Buffer
	le := binary.LittleEndian
	b.WriteString("RIFF")
	_ = binary.Write(&b, le, uint32(4+8+16+8+data))
	b.WriteString("WAVEfmt ")
	_ = binary.Write(&b, le, []uint32{16})
	_ = binary.Write(&b, le, []uint16{1, 2})
	_ = binary.Write(&b, le, []uint32{44100, 44100 * 4})
	_ = binary.Write(&b, le, []uint16{4, 16})
	b.WriteString("data")
	_ = binary.Write(&b, le, uint32(data))
	b.Write(make([]byte, data))

	in := &countingAt{Reader: bytes.NewReader(b.Bytes())}
	info, err := media.Probe(t.Context(), in)
	if err != nil || info.Container != "wave" {
		t.Fatalf("%q, %v", info.Container, err)
	}
	if in.far != 0 {
		t.Errorf("reads past the head: %v", in.calls)
	}
}
