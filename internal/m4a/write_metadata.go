package m4a

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	metadataBudget = 8 << 20

	metadataHandlerBox    = "hdlr"
	metadataItemListBox   = "ilst"
	metadataBox           = "meta"
	metadataUserDataBox   = "udta"
	metadataDataBox       = "data"
	metadataCoverBox      = "covr"
	iTunesMetadataHandler = "\x00\x00\x00\x00\x00\x00\x00\x00mdirappl"
	iTunesTitle           = "\xa9nam"
	iTunesArtist          = "\xa9ART"
	iTunesAlbum           = "\xa9alb"
	iTunesAlbumArtist     = "aART"
	iTunesGenre           = "\xa9gen"
	iTunesDate            = "\xa9day"
	iTunesTrackNumber     = "trkn"
	iTunesDiscNumber      = "disk"
	mimeJPEG              = "image/jpeg"
	mimePNG               = "image/png"
)

// EncodeMetadata builds MP4 user data for the supported iTunes tags and artwork.
func EncodeMetadata(ctx context.Context, metadata tag.Metadata, strict bool) ([]byte, error) {
	var items []byte
	budget := metadataBudget
	artwork := metadata.Artwork()
	if strict {
		for _, field := range metadata.SourceTags() {
			if tagdata.IsReplayGainKey(field.Key) {
				continue // Written from the typed gain.
			}
			if _, ok := metadataAtom(field.Key); !ok {
				return nil, fmt.Errorf("%w: MP4 metadata %q", media.ErrUnsupportedOption, field.Name)
			}
		}
		for _, image := range artwork {
			if coverType(image.MIMEType) == 0 || image.Role == tag.ArtworkBack || image.Description != "" {
				return nil, fmt.Errorf("%w: MP4 cover artwork", media.ErrUnsupportedOption)
			}
		}
	}
	for _, key := range []tag.Key{tag.Title, tag.Artists, tag.Album, tag.AlbumArtists, tag.Genres, tag.Date} {
		name, _ := metadataAtom(key)
		for _, value := range metadata.Values(key) {
			if err := addMetadata(&items, &budget, name, 1, []byte(value)); err != nil {
				return nil, err
			}
		}
	}
	for _, pair := range []struct {
		key, total tag.Key
	}{
		{key: tag.TrackNumber, total: tag.TrackCount},
		{key: tag.DiscNumber, total: tag.DiscCount},
	} {
		if err := addIndexMetadata(&items, &budget, metadata, pair.key, pair.total); err != nil {
			return nil, err
		}
	}
	for _, field := range tagdata.ReplayGainFields(metadata.ReplayGain()) {
		if err := addFreeform(&items, &budget, strings.ToLower(field.Name), field.Value); err != nil {
			return nil, err
		}
	}
	for _, image := range artwork {
		if err := addCover(ctx, &items, &budget, image); err != nil {
			return nil, err
		}
	}
	if len(items) == 0 {
		return nil, nil
	}
	handler := AppendBox(nil, metadataHandlerBox, []byte(iTunesMetadataHandler), make([]byte, 9))
	list := AppendBox(nil, metadataItemListBox, items)
	meta := AppendBox(nil, metadataBox, make([]byte, 4), handler, list)
	return AppendBox(nil, metadataUserDataBox, meta), nil
}

func metadataAtom(key tag.Key) (string, bool) {
	switch key {
	case tag.Title:
		return iTunesTitle, true
	case tag.Artists:
		return iTunesArtist, true
	case tag.Album:
		return iTunesAlbum, true
	case tag.AlbumArtists:
		return iTunesAlbumArtist, true
	case tag.Genres:
		return iTunesGenre, true
	case tag.Date:
		return iTunesDate, true
	case tag.TrackNumber, tag.TrackCount:
		return iTunesTrackNumber, true
	case tag.DiscNumber, tag.DiscCount:
		return iTunesDiscNumber, true
	default:
		return "", false
	}
}

func addIndexMetadata(items *[]byte, budget *int, m tag.Metadata, key, total tag.Key) error {
	first, last := m.First(key), m.First(total)
	if first == "" && last == "" {
		return nil
	}

	var data [8]byte
	for i, value := range []string{first, last} {
		if value == "" {
			continue
		}
		number, err := strconv.ParseUint(value, 10, 16)
		if err != nil {
			return fmt.Errorf("%w: MP4 track or disc number %q", media.ErrUnsupportedOption, value)
		}
		binary.BigEndian.PutUint16(data[2+i*2:], uint16(number))
	}
	name, _ := metadataAtom(key)
	return addMetadata(items, budget, name, 0, data[:])
}

func coverType(mime string) uint32 {
	switch mime {
	case mimeJPEG:
		return 13
	case mimePNG:
		return 14
	default:
		return 0
	}
}

func addCover(ctx context.Context, items *[]byte, budget *int, image tag.Artwork) error {
	kind := coverType(image.MIMEType)
	if kind == 0 {
		return nil
	}
	if image.Size > int64(*budget) {
		return fmt.Errorf("%w: MP4 metadata exceeds %d bytes", media.ErrUnsupportedOption, metadataBudget)
	}
	reader, err := image.Open(ctx)
	if err != nil {
		return err
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, int64(*budget)+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return err
	}
	return addMetadata(items, budget, metadataCoverBox, kind, data)
}

// addFreeform adds a "----" item in the "com.apple.iTunes" namespace, the
// de facto home of the ReplayGain fields.
func addFreeform(items *[]byte, budget *int, name, value string) error {
	const overhead = 24 // Item header, data box header, data type and locale.
	const mean = "com.apple.iTunes"
	size := overhead + len(mean) + len(name) + len(value) + 24
	if size > *budget {
		return fmt.Errorf("%w: MP4 metadata exceeds %d bytes", media.ErrUnsupportedOption, metadataBudget)
	}
	*budget -= size
	var version [4]byte
	var kind [8]byte
	binary.BigEndian.PutUint32(kind[:], 1)
	payload := AppendBox(nil, "mean", version[:], []byte(mean))
	payload = AppendBox(payload, "name", version[:], []byte(name))
	payload = AppendBox(payload, metadataDataBox, kind[:], []byte(value))
	*items = AppendBox(*items, "----", payload)
	return nil
}

func addMetadata(items *[]byte, budget *int, name string, kind uint32, data []byte) error {
	const overhead = 24 // Item header, data box header, data type and locale.
	if len(data) > *budget-overhead {
		return fmt.Errorf("%w: MP4 metadata exceeds %d bytes", media.ErrUnsupportedOption, metadataBudget)
	}
	*budget -= len(data) + overhead
	var prefix [8]byte
	binary.BigEndian.PutUint32(prefix[:], kind)
	payload := AppendBox(nil, metadataDataBox, prefix[:], data)
	*items = AppendBox(*items, name, payload)
	return nil
}
