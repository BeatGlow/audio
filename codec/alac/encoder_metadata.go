package alac

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/Eyevinn/mp4ff/mp4"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/tag"
)

const metadataBudget = 8 << 20

func rawBox(kind string, payload []byte) (mp4.Box, error) {
	header := mp4.BoxHeader{Name: kind, Size: uint64(len(payload)) + 8, Hdrlen: 8}
	return mp4.DecodeUnknown(header, 0, bytes.NewReader(payload))
}

func encodeMetadata(ctx context.Context, metadata tag.Metadata, strict bool) (mp4.Box, error) {
	items := &mp4.IlstBox{}
	budget := metadataBudget
	artwork := metadata.Artwork()
	if strict {
		for _, field := range metadata.SourceTags() {
			if _, ok := metadataAtom(field.Key); !ok {
				return nil, fmt.Errorf("%w: ALAC metadata %q", audio.ErrUnsupportedEncodeOption, field.Name)
			}
		}
		for _, image := range artwork {
			if coverType(image.MIMEType) == 0 || image.Role == tag.ArtworkBack || image.Description != "" {
				return nil, fmt.Errorf("%w: ALAC cover artwork", audio.ErrUnsupportedEncodeOption)
			}
		}
	}
	for _, key := range []tag.Key{tag.Title, tag.Artists, tag.Album, tag.AlbumArtists, tag.Genres, tag.Date} {
		name, _ := metadataAtom(key)
		for _, value := range metadata.Values(key) {
			if err := addMetadata(items, &budget, name, 1, []byte(value)); err != nil {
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
		if err := addIndexMetadata(items, &budget, metadata, pair.key, pair.total); err != nil {
			return nil, err
		}
	}
	for _, image := range artwork {
		if err := addCover(ctx, items, &budget, image); err != nil {
			return nil, err
		}
	}
	if len(items.Children) == 0 {
		return nil, nil
	}
	handler := &mp4.HdlrBox{HandlerType: "mdir"}
	meta := mp4.CreateMetaBox(0, handler)
	meta.AddChild(items)
	udta := &mp4.UdtaBox{}
	udta.AddChild(meta)
	return udta, nil
}

func metadataAtom(key tag.Key) (string, bool) {
	switch key {
	case tag.Title:
		return "\xa9nam", true
	case tag.Artists:
		return "\xa9ART", true
	case tag.Album:
		return "\xa9alb", true
	case tag.AlbumArtists:
		return "aART", true
	case tag.Genres:
		return "\xa9gen", true
	case tag.Date:
		return "\xa9day", true
	case tag.TrackNumber, tag.TrackCount:
		return "trkn", true
	case tag.DiscNumber, tag.DiscCount:
		return "disk", true
	default:
		return "", false
	}
}

func addIndexMetadata(items *mp4.IlstBox, budget *int, m tag.Metadata, key, total tag.Key) error {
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
			return fmt.Errorf("%w: ALAC track or disc number %q", audio.ErrUnsupportedEncodeOption, value)
		}
		binary.BigEndian.PutUint16(data[2+i*2:], uint16(number))
	}
	name, _ := metadataAtom(key)
	return addMetadata(items, budget, name, 0, data[:])
}

func coverType(mime string) uint32 {
	switch mime {
	case "image/jpeg":
		return 13
	case "image/png":
		return 14
	default:
		return 0
	}
}

func addCover(ctx context.Context, items *mp4.IlstBox, budget *int, image tag.Artwork) error {
	kind := coverType(image.MIMEType)
	if kind == 0 {
		return nil
	}
	if image.Size > int64(*budget) {
		return fmt.Errorf("%w: ALAC metadata exceeds %d bytes", audio.ErrUnsupportedEncodeOption, metadataBudget)
	}
	reader, err := image.Open(ctx)
	if err != nil {
		return err
	}
	data, readErr := io.ReadAll(io.LimitReader(reader, int64(*budget)+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return err
	}
	return addMetadata(items, budget, "covr", kind, data)
}

func addMetadata(items *mp4.IlstBox, budget *int, name string, kind uint32, data []byte) error {
	const overhead = 24 // Item header, data box header, data type and locale.
	if len(data) > *budget-overhead {
		return fmt.Errorf("%w: ALAC metadata exceeds %d bytes", audio.ErrUnsupportedEncodeOption, metadataBudget)
	}
	*budget -= len(data) + overhead
	payload := binary.BigEndian.AppendUint32(nil, uint32(len(data)+16))
	payload = append(payload, "data"...)
	payload = binary.BigEndian.AppendUint32(payload, kind)
	payload = binary.BigEndian.AppendUint32(payload, 0)
	payload = append(payload, data...)
	item, err := rawBox(name, payload)
	if err != nil {
		return err
	}
	items.AddChild(item)
	return nil
}
