package flac_test

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/container/flac"
)

// Metadata block types, from RFC 9639 section 8.1.
const (
	paddingBlock     = 1
	applicationBlock = 2
	commentBlock     = 4
	pictureBlock     = 6
	maxBlockLength   = 1<<24 - 1
)

// sparseBlock is a metadata block whose body is head and then zeros.
type sparseBlock struct {
	kind byte
	size int
	head []byte
}

// sparseFile is a file with large zero runs that it does not keep in memory.
type sparseFile struct {
	parts []struct {
		data  []byte
		zeros int
	}
	size int64
}

func (f *sparseFile) add(data []byte, zeros int) {
	f.parts = append(f.parts, struct {
		data  []byte
		zeros int
	}{data, zeros})
	f.size += int64(len(data) + zeros)
}

// withBlocks puts the blocks after the STREAMINFO block of file, which has no
// other blocks marked as last before its audio.
func withBlocks(t *testing.T, blocks ...sparseBlock) *sparseFile {
	t.Helper()
	file := sampleFile(t, 5000)
	end := 4
	for last := false; !last; {
		last = file[end]&0x80 != 0
		end += 4 + int(binary.BigEndian.Uint32(file[end:])&0xffffff)
	}
	f := &sparseFile{}
	head := bytes.Clone(file[:42])
	head[4] &^= 0x80
	f.add(head, 0)
	for i, b := range blocks {
		header := []byte{b.kind, byte(b.size >> 16), byte(b.size >> 8), byte(b.size)}
		if i == len(blocks)-1 {
			header[0] |= 0x80
		}
		f.add(append(header, b.head...), b.size-len(b.head))
	}
	f.add(file[end:], 0)
	return f
}

func (f *sparseFile) ReadAt(p []byte, offset int64) (int, error) {
	n := 0
	for _, part := range f.parts {
		length := int64(len(part.data) + part.zeros)
		if offset >= length {
			offset -= length
			continue
		}
		count := int(min(int64(len(p)-n), length-offset))
		chunk := p[n : n+count]
		clear(chunk)
		if offset < int64(len(part.data)) {
			copy(chunk, part.data[offset:])
		}
		n, offset = n+count, 0
		if n == len(p) {
			return n, nil
		}
	}
	return n, io.EOF
}

func (f *sparseFile) open(t *testing.T, forward bool, mode media.MetadataMode) media.Demuxer {
	t.Helper()
	in := media.Input{Reader: io.NewSectionReader(f, 0, f.size), At: f, Size: f.size}
	if forward {
		in.At, in.Size = nil, -1
	}
	d, err := flac.Container{}.NewDemuxer(t.Context(), in, media.DemuxOptions{Metadata: mode})
	if err != nil {
		t.Fatalf("forward %v: %v", forward, err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func comment(field string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, 0) // Vendor.
	b = binary.LittleEndian.AppendUint32(b, 1)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(field)))
	return append(b, field...)
}

// picture is a front cover that fills a metadata block.
func picture() sparseBlock {
	const mime = "image/png"
	head := binary.BigEndian.AppendUint32(nil, 3)
	head = binary.BigEndian.AppendUint32(head, uint32(len(mime)))
	head = append(head, mime...)
	head = append(head, make([]byte, 4+16)...) // Description and dimensions.
	head = binary.BigEndian.AppendUint32(head, uint32(maxBlockLength-len(head)-4))
	return sparseBlock{pictureBlock, maxBlockLength, head}
}

func countPackets(t *testing.T, d media.Demuxer) int {
	t.Helper()
	frames := 0
	for {
		p, err := d.ReadPacket()
		if err == io.EOF {
			return frames
		}
		if err != nil {
			t.Fatal(err)
		}
		frames += int(p.Duration)
	}
}

// TestSkippedBlocksAreNotLimited puts more than the metadata budget into
// blocks the demuxer does not keep.
func TestSkippedBlocksAreNotLimited(t *testing.T) {
	tags := comment("TITLE=past the limit")
	f := withBlocks(t,
		sparseBlock{kind: paddingBlock, size: maxBlockLength},
		sparseBlock{kind: applicationBlock, size: maxBlockLength},
		sparseBlock{kind: paddingBlock, size: maxBlockLength},
		sparseBlock{kind: applicationBlock, size: maxBlockLength},
		sparseBlock{kind: commentBlock, size: maxBlockLength},
		sparseBlock{kind: paddingBlock, size: maxBlockLength},
		sparseBlock{commentBlock, len(tags), tags},
		picture(),
	)
	for _, forward := range []bool{false, true} {
		d := f.open(t, forward, media.MetadataAll)
		meta := d.(media.MetadataSource).Metadata()
		if meta.Title() != "past the limit" || len(meta.Artwork()) != 1 {
			t.Errorf("forward %v: title %q, %d pictures", forward, meta.Title(), len(meta.Artwork()))
		}
		if n := countPackets(t, d); n != 5000 {
			t.Errorf("forward %v: %d frames", forward, n)
		}
	}
}

// TestForwardArtworkBudget gives a forward-only reader more artwork than it
// keeps in memory. Random access only refers to the pictures.
func TestForwardArtworkBudget(t *testing.T) {
	f := withBlocks(t, picture(), picture(), picture(), picture(), picture())
	for forward, want := range map[bool]int{false: 5, true: 4} {
		d := f.open(t, forward, media.MetadataAll)
		if n := len(d.(media.MetadataSource).Metadata().Artwork()); n != want {
			t.Errorf("forward %v: %d pictures, want %d", forward, n, want)
		}
		if n := countPackets(t, d); n != 5000 {
			t.Errorf("forward %v: %d frames", forward, n)
		}
	}
}
