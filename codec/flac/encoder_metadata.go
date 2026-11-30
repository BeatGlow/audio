package flac

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	flacformat "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	maxPictureSize  = 1<<24 - 1
	maxPictureText  = 64 << 10
	maxMetadataSize = 64 << 20
	maxBlocks       = 4096
)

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
		!slices.Equal(layout, flacformat.LayoutFromChannelMask(channels, mask)) {
		order, err := json.Marshal(layout)
		if err != nil {
			return channelComments{}, err
		}
		comments.order = string(order)
	}
	return comments, nil
}

func encodeMetadata(ctx context.Context, metadata tag.Metadata, strict bool, layout channelComments, ogg bool) ([]*meta.Block, error) {
	mask := tagdata.ReservedVorbisField{
		Name: flacformat.ChannelMaskTag,
		Accept: func(value string) bool {
			supplied, ok := flacformat.ParseChannelMask(value)
			return ok && supplied == layout.mask && (layout.mask != 0 || layout.writeMask)
		},
	}
	if layout.writeMask {
		mask.Value = fmt.Sprintf("0x%X", layout.mask)
	}
	order := tagdata.ReservedVorbisField{
		Name: flacformat.ChannelLayoutTag, Value: layout.order,
		Accept: func(value string) bool { return value == layout.order },
	}
	comment, err := tagdata.BuildVorbisComments(metadata, tagdata.VorbisCommentOptions{
		Strict: strict, Reserved: []tagdata.ReservedVorbisField{mask, order},
	})
	if err != nil {
		return nil, err
	}
	var blocks []*meta.Block
	const headerSize = 4
	used := streamInfoOffset + streamInfoSize
	if ogg || len(comment.Fields) != 0 {
		blocks = append(blocks, &meta.Block{
			Header: meta.Header{Type: meta.TypeVorbisComment, Length: int64(comment.Size)},
			Body:   &meta.VorbisComment{Vendor: comment.Vendor, Tags: comment.Fields},
		})
		used += headerSize + comment.Size
	}
	pictureLimit, metadataLimit := maxPictureSize, maxMetadataSize
	if ogg {
		// Keep packet bodies within the Ogg reader limits, with room for
		// the metadata block header, Ogg page headers, and lacing.
		pictureLimit, metadataLimit = 4<<20-headerSize, 7<<20
	}

	// Validate all picture descriptors first so an unsupported item in strict
	// mode fails before opening any artwork.
	var pictures []tag.Artwork
	minSize := used
	for _, artwork := range metadata.Artwork() {
		overhead := pictureOverhead(artwork)
		size := max(int64(1), artwork.Size)
		room := min(pictureLimit-overhead, metadataLimit-minSize-headerSize-overhead)
		if !validPicture(artwork) || size > int64(room) || len(blocks)+len(pictures)+1 >= maxBlocks {
			if strict {
				return nil, fmt.Errorf("%w: FLAC artwork with MIME type %q", audio.ErrUnsupportedEncodeOption, artwork.MIMEType)
			}
			continue
		}
		pictures = append(pictures, artwork)
		minSize += headerSize + overhead + int(size)
	}

	for _, artwork := range pictures {
		overhead := pictureOverhead(artwork)
		limit := min(pictureLimit-overhead, metadataLimit-used-headerSize-overhead)
		if limit < 1 || artwork.Size > int64(limit) {
			if strict {
				return nil, fmt.Errorf("%w: FLAC artwork exceeds the metadata limit", audio.ErrUnsupportedEncodeOption)
			}
			continue
		}
		picture, err := readPicture(ctx, artwork, int64(limit))
		if err != nil {
			return nil, err
		}
		if picture == nil {
			if strict {
				return nil, fmt.Errorf("%w: FLAC artwork is empty or too large", audio.ErrUnsupportedEncodeOption)
			}
			continue
		}
		size := overhead + len(picture.Data)
		used += headerSize + size
		blocks = append(blocks, &meta.Block{
			Header: meta.Header{Type: meta.TypePicture, Length: int64(size)},
			Body:   picture,
		})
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

func readPicture(ctx context.Context, artwork tag.Artwork, limit int64) (*meta.Picture, error) {
	r, err := artwork.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open FLAC artwork: %w", err)
	}
	readLimit := limit
	if artwork.Size >= 0 {
		readLimit = artwork.Size
	}
	data, readErr := io.ReadAll(io.LimitReader(r, readLimit+1))
	if err := errors.Join(readErr, r.Close()); err != nil {
		return nil, fmt.Errorf("read FLAC artwork: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	size := int64(len(data))
	if artwork.Size >= 0 && size != artwork.Size {
		return nil, fmt.Errorf("FLAC artwork size differs from declared %d bytes", artwork.Size)
	}
	if size == 0 || size > limit {
		return nil, nil
	}
	picture := &meta.Picture{MIME: artwork.MIMEType, Desc: artwork.Description, Data: data}
	switch artwork.Role {
	case tag.ArtworkFront:
		picture.Type = 3
	case tag.ArtworkBack:
		picture.Type = 4
	}
	return picture, nil
}

func printableASCII(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return s != ""
}
