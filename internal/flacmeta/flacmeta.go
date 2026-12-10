package flacmeta

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tag/vorbis"
)

const (
	maxPictureSize     = 1<<24 - 1
	maxPictureText     = 64 << 10
	maxMetadataSize    = 64 << 20
	maxBlocks          = 4096
	metadataHeaderSize = 4
)

const (
	vorbisMetadata  = 4
	pictureMetadata = 6
)

// Sizes of the signature and the STREAMINFO block, which opens every file.
const (
	streamInfoOffset = 8 // Signature and STREAMINFO block header.
	streamInfoSize   = flac.StreamInfoSize
)

// A metadata block carries its wire header so it can be written as is.
type metadataBlock []byte

func newMetadataBlock(kind byte, capacity int) metadataBlock {
	block := make(metadataBlock, metadataHeaderSize, metadataHeaderSize+capacity)
	block[0] = kind
	return block
}

func (b metadataBlock) setBodyLength() {
	size := len(b) - metadataHeaderSize
	b[1], b[2], b[3] = byte(size>>16), byte(size>>8), byte(size)
}

type channelComments struct {
	mask      uint32
	writeMask bool
	order     string
}

func newChannelComments(layout, fileLayout audio.Layout, mask uint32) (channelComments, error) {
	channels := len(layout)
	comments := channelComments{
		mask:      mask,
		writeMask: !slices.Equal(fileLayout, audio.LayoutFromMask(channels, 0)),
	}
	if comments.writeMask && bits.OnesCount32(mask) < channels &&
		!slices.Equal(layout, flac.LayoutFromChannelMask(channels, mask)) {
		order, err := json.Marshal(layout)
		if err != nil {
			return channelComments{}, err
		}
		comments.order = string(order)
	}
	return comments, nil
}

// Blocks encodes the metadata blocks for a stream with the given channel
// layout. Each block carries its 4-byte header, and the last one has the
// last-block flag set. With strict set, metadata the blocks cannot hold is an
// error, and otherwise it is left out. With ogg set, the Ogg FLAC rules apply.
func Blocks(ctx context.Context, layout audio.Layout, metadata tag.Metadata, strict, ogg bool) ([][]byte, error) {
	fileLayout, mask, err := flac.FileChannelLayout(layout)
	if err != nil {
		return nil, err
	}
	comments, err := newChannelComments(layout, fileLayout, mask)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	blocks, err := encodeMetadata(ctx, metadata, strict, comments, ogg)
	if err != nil {
		return nil, err
	}
	out := make([][]byte, len(blocks))
	for i, b := range blocks {
		out[i] = b
	}
	return out, nil
}

func encodeMetadata(ctx context.Context, metadata tag.Metadata, strict bool, layout channelComments, ogg bool) ([]metadataBlock, error) {
	mask := vorbis.ReservedField{
		Name: flac.ChannelMaskTag,
		Accept: func(value string) bool {
			supplied, ok := flac.ParseChannelMask(value)
			return ok && supplied == layout.mask && (layout.mask != 0 || layout.writeMask)
		},
	}
	if layout.writeMask {
		mask.Value = fmt.Sprintf("0x%X", layout.mask)
	}
	order := vorbis.ReservedField{
		Name: flac.ChannelLayoutTag, Value: layout.order,
		Accept: func(value string) bool { return value == layout.order },
	}
	comment, err := vorbis.Encode(ctx, metadata, vorbis.Options{
		Strict: strict, NoArtwork: true, Reserved: []vorbis.ReservedField{mask, order},
	})
	if err != nil {
		return nil, err
	}
	var blocks []metadataBlock
	used := streamInfoOffset + streamInfoSize
	if ogg || commentCount(comment) != 0 {
		block := newMetadataBlock(vorbisMetadata, len(comment))
		block = append(block, comment...)
		block.setBodyLength()
		blocks = append(blocks, block)
		used += len(block)
	}
	pictureLimit, metadataLimit := maxPictureSize, maxMetadataSize
	if ogg {
		// Keep packet bodies within the Ogg reader limits, with room for
		// the metadata block header, Ogg page headers, and lacing.
		pictureLimit, metadataLimit = 4<<20-metadataHeaderSize, 7<<20
	}

	// Validate all picture descriptors first so an unsupported item in strict
	// mode fails before opening any artwork.
	var pictures []tag.Artwork
	minSize := used
	for _, artwork := range metadata.Artwork() {
		overhead := pictureOverhead(artwork)
		size := max(int64(1), artwork.Size)
		room := min(pictureLimit-overhead, metadataLimit-minSize-metadataHeaderSize-overhead)
		if !validPicture(artwork) || size > int64(room) || len(blocks)+len(pictures)+1 >= maxBlocks {
			if strict {
				return nil, fmt.Errorf("%w: FLAC artwork with MIME type %q", media.ErrUnsupportedOption, artwork.MIMEType)
			}
			continue
		}
		pictures = append(pictures, artwork)
		minSize += metadataHeaderSize + overhead + int(size)
	}

	for _, artwork := range pictures {
		overhead := pictureOverhead(artwork)
		limit := min(pictureLimit-overhead, metadataLimit-used-metadataHeaderSize-overhead)
		if limit < 1 || artwork.Size > int64(limit) {
			if strict {
				return nil, fmt.Errorf("%w: FLAC artwork exceeds the metadata limit", media.ErrUnsupportedOption)
			}
			continue
		}
		block, err := readPictureBlock(ctx, artwork, int64(limit))
		if err != nil {
			return nil, err
		}
		if block == nil {
			if strict {
				return nil, fmt.Errorf("%w: FLAC artwork is empty or too large", media.ErrUnsupportedOption)
			}
			continue
		}
		used += len(block)
		blocks = append(blocks, block)
	}
	if len(blocks) != 0 {
		blocks[len(blocks)-1][0] |= 0x80
	}
	return blocks, nil
}

func pictureOverhead(artwork tag.Artwork) int {
	return 32 + len(artwork.MIMEType) + len(artwork.Description)
}

func validPicture(artwork tag.Artwork) bool {
	return artwork.Size >= -1 && artwork.Size != 0 &&
		len(artwork.MIMEType) > len("image/") && len(artwork.MIMEType) <= maxPictureText &&
		strings.HasPrefix(artwork.MIMEType, "image/") && printableASCII(artwork.MIMEType) &&
		len(artwork.Description) <= maxPictureText && utf8.ValidString(artwork.Description) &&
		(artwork.Role == tag.ArtworkOther || artwork.Role == tag.ArtworkFront || artwork.Role == tag.ArtworkBack)
}

func readPictureBlock(ctx context.Context, artwork tag.Artwork, limit int64) (metadataBlock, error) {
	r, err := artwork.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open FLAC artwork: %w", err)
	}
	readLimit := limit
	capacity := pictureOverhead(artwork) + bytes.MinRead
	if artwork.Size >= 0 {
		readLimit = artwork.Size
		// Read one extra byte to detect inaccurate sizes. Reserve the
		// minimum growth requested by Buffer.ReadFrom to avoid a tail copy.
		capacity += int(readLimit) + 1
	}
	block := newMetadataBlock(pictureMetadata, capacity)
	block = appendPictureFields(block, artwork)
	imageOffset := len(block)
	var readErr error
	data := io.LimitReader(r, readLimit+1)
	if artwork.Size >= 0 {
		buffer := bytes.NewBuffer(block)
		_, readErr = buffer.ReadFrom(data)
		block = buffer.Bytes()
	} else {
		// ReadAll collects the prefix and unknown-length image without
		// copying the accumulated image on each buffer growth.
		block, readErr = io.ReadAll(io.MultiReader(bytes.NewReader(block), data))
	}
	if err := errors.Join(readErr, r.Close()); err != nil {
		return nil, fmt.Errorf("read FLAC artwork: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	size := int64(len(block) - imageOffset)
	if artwork.Size >= 0 && size != artwork.Size {
		return nil, fmt.Errorf("FLAC artwork size differs from declared %d bytes", artwork.Size)
	}
	if size == 0 || size > limit {
		return nil, nil
	}
	binary.BigEndian.PutUint32(block[imageOffset-4:imageOffset], uint32(size))
	block.setBodyLength()
	return block, nil
}

func appendPictureFields(dst []byte, artwork tag.Artwork) []byte {
	var role uint32
	switch artwork.Role {
	case tag.ArtworkFront:
		role = 3
	case tag.ArtworkBack:
		role = 4
	}
	dst = binary.BigEndian.AppendUint32(dst, role)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(artwork.MIMEType)))
	dst = append(dst, artwork.MIMEType...)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(artwork.Description)))
	dst = append(dst, artwork.Description...)
	// Width, height, depth and palette size are unknown. Fill in the image
	// length once its bytes have been read.
	return append(dst, make([]byte, 20)...)
}

func printableASCII(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return s != ""
}

// commentCount reads the number of fields from a comment payload.
func commentCount(payload []byte) uint32 {
	if len(payload) < 4 {
		return 0
	}
	at := 4 + int(binary.LittleEndian.Uint32(payload))
	if at < 4 || len(payload) < at+4 {
		return 0
	}
	return binary.LittleEndian.Uint32(payload[at:])
}
