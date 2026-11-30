package flac

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/mewkiz/flac/meta"

	"github.com/BeatGlow/audio"
	flacformat "github.com/BeatGlow/audio/internal/flac"
	"github.com/BeatGlow/audio/tag"
)

const (
	commentVendor   = "BeatGlow Audio"
	maxCommentSize  = 1 << 20
	maxComments     = 4096
	maxPictureSize  = 1<<24 - 1
	maxPictureText  = 64 << 10
	maxMetadataSize = 64 << 20
	maxBlocks       = 4096
)

var commentNames = [...]string{
	tag.Title: "TITLE", tag.Artists: "ARTIST", tag.Album: "ALBUM",
	tag.AlbumArtists: "ALBUMARTIST", tag.Genres: "GENRE", tag.Date: "DATE",
	tag.TrackNumber: "TRACKNUMBER", tag.TrackCount: "TRACKTOTAL",
	tag.DiscNumber: "DISCNUMBER", tag.DiscCount: "DISCTOTAL",
}

func encodeMetadata(ctx context.Context, metadata tag.Metadata, strict bool, layout audio.Layout) ([]*meta.Block, error) {
	comment, err := encodeComments(metadata, strict, layout)
	if err != nil {
		return nil, err
	}
	var blocks []*meta.Block
	const headerSize = 4
	used := streamInfoOffset + streamInfoSize
	if comment != nil {
		blocks = append(blocks, comment)
		used += headerSize + int(comment.Length)
	}

	// Validate all picture descriptors first so an unsupported item in strict
	// mode fails before opening any artwork.
	var pictures []tag.Artwork
	minSize := used
	for _, artwork := range metadata.Artwork() {
		overhead := pictureOverhead(artwork)
		size := max(int64(1), artwork.Size)
		room := min(maxPictureSize-overhead, maxMetadataSize-minSize-headerSize-overhead)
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
		limit := min(maxPictureSize-overhead, maxMetadataSize-used-headerSize-overhead)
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

func encodeComments(metadata tag.Metadata, strict bool, layout audio.Layout) (*meta.Block, error) {
	comment := &meta.VorbisComment{Vendor: commentVendor}
	size := 8 + len(commentVendor)
	appendComment := func(name, value string) error {
		room := maxCommentSize - size - 5 // Length prefix and the '=' delimiter.
		fits := len(name) <= room && len(value) <= room-len(name) && len(comment.Tags) < maxComments
		if !fits || !utf8.ValidString(value) {
			if strict {
				return fmt.Errorf("%w: FLAC comment %q is too large or invalid UTF-8", audio.ErrUnsupportedEncodeOption, name)
			}
			return nil
		}
		comment.Tags = append(comment.Tags, [2]string{name, value})
		size += 5 + len(name) + len(value)
		return nil
	}
	mask, mapped := audio.MaskFromLayout(layout)
	if !slices.Equal(layout, audio.LayoutFromMask(len(layout), 0)) {
		if err := appendComment(flacformat.ChannelMaskTag, fmt.Sprintf("0x%X", mask)); err != nil {
			return nil, err
		}
	}
	fields := metadata.SourceTags()
	for index, name := range commentNames {
		if name == "" {
			continue
		}
		key := tag.Key(index)
		switch key {
		case tag.TrackNumber, tag.DiscNumber:
			continue // Preserve the source value, including any combined total.
		case tag.TrackCount, tag.DiscCount:
			// A total already present in a number comment needs no separate field.
			if !slices.ContainsFunc(fields, func(field tag.SourceTag) bool { return field.Key == key }) {
				continue
			}
		}
		for _, value := range metadata.Values(key) {
			if err := appendComment(name, value); err != nil {
				return nil, err
			}
		}
	}
	for _, field := range fields {
		native := field.Namespace == "" || strings.EqualFold(field.Namespace, "vorbis")
		if field.Key == tag.TrackNumber || field.Key == tag.DiscNumber {
			name := commentNames[field.Key]
			if native && strings.EqualFold(field.Name, name) {
				name = field.Name
			}
			values := field.Values
			if values == nil {
				values = field.Normalized
			}
			for _, value := range values {
				if err := appendComment(name, value); err != nil {
					return nil, err
				}
			}
			continue
		}
		if field.Key > tag.Unknown && int(field.Key) < len(commentNames) && commentNames[field.Key] != "" {
			continue // Already written from the canonical metadata.
		}
		validName := printableASCII(field.Name) && !strings.Contains(field.Name, "=")
		layoutOverride := strings.EqualFold(field.Name, flacformat.ChannelMaskTag)
		for _, value := range field.Values {
			if native && layoutOverride {
				if supplied, ok := flacformat.ParseChannelMask(value); mapped && ok && supplied == mask {
					continue // The PCM layout already describes this mask.
				}
			}
			if field.Key == tag.Unknown && native && validName && !layoutOverride {
				if err := appendComment(field.Name, value); err != nil {
					return nil, err
				}
			} else if strict && value != "" {
				return nil, fmt.Errorf("%w: FLAC metadata field %q in namespace %q", audio.ErrUnsupportedEncodeOption, field.Name, field.Namespace)
			}
		}
	}
	if len(comment.Tags) == 0 {
		return nil, nil
	}
	return &meta.Block{
		Header: meta.Header{Type: meta.TypeVorbisComment, Length: int64(size)},
		Body:   comment,
	}, nil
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
