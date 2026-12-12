package box

import (
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	movieAtom         = "moov"
	trackAtom         = "trak"
	mediaAtom         = "mdia"
	userDataAtom      = "udta"
	metadataAtom      = "meta"
	keysAtom          = "keys"
	itemListAtom      = "ilst"
	dataAtom          = "data"
	freeformAtom      = "----"
	meanAtom          = "mean"
	nameAtom          = "name"
	itunesNamespace   = "itunes"
	quickTimeUser     = "quicktime-udta"
	itunesTitle       = "\xa9nam"
	itunesArtists     = "\xa9ART"
	itunesAlbum       = "\xa9alb"
	itunesAlbumArt    = "aART"
	itunesCover       = "covr"
	itunesGenre       = "\xa9gen"
	itunesGenreLegacy = "gnre"
	itunesDate        = "\xa9day"
	itunesTrackNumber = "trkn"
	itunesDiscNumber  = "disk"
	quickTimeTitle    = "com.apple.quicktime.title"
	quickTimeArtists  = "com.apple.quicktime.artist"
	quickTimeAlbum    = "com.apple.quicktime.album"
	quickTimeArtwork  = "com.apple.quicktime.artwork"
	quickTimeGenre    = "com.apple.quicktime.genre"
	quickTimeDate     = "com.apple.quicktime.creationdate"
	mp4ImageJPEG      = "image/jpeg"
	mp4ImagePNG       = "image/png"
	mp4Implicit       = 0
	mp4UTF8           = 1
	mp4UTF16          = 2
	mp4JPEG           = 13
	mp4PNG            = 14
	maxTagAtoms       = 8192
	maxTagValue       = 1 << 20
	maxTagPayload     = 16 << 20
)

// ReadTags reads file metadata and metadata on the selected audio track.
// selectedTrack is the offset of its trak box, or zero when unknown.
// Artwork refers to the original file bytes.
func ReadTags(source io.ReaderAt, size, selectedTrack int64) (tagdata.Result, error) {
	reader := mp4TagReader{
		source: source,
		atoms:  maxTagAtoms,
		bytes:  maxTagPayload,
	}
	for pos := int64(0); pos < size; {
		movie, err := reader.readBox(pos, size)
		if err != nil {
			return reader.result, err
		}
		if movie.Type.String() == movieAtom {
			err := reader.readContainer(movie, tag.ScopeFile, selectedTrack)
			return reader.result, err
		}
		pos = movie.End
	}
	return reader.result, io.ErrUnexpectedEOF
}

type mp4TagReader struct {
	source io.ReaderAt
	result tagdata.Result
	atoms  int
	bytes  int64
}

func (r *mp4TagReader) walk(pos, end int64, visit func(FileBox) error) error {
	for pos < end {
		child, err := r.readBox(pos, end)
		if err != nil {
			return err
		}
		if err := visit(child); err != nil {
			return err
		}
		pos = child.End
	}
	return nil
}

func (r *mp4TagReader) readBox(pos, end int64) (FileBox, error) {
	if r.atoms == 0 {
		return FileBox{}, fmt.Errorf("MP4 metadata atom limit exceeded")
	}
	r.atoms--
	var scratch [16]byte
	return ReadFileBox(r.source, pos, end, &scratch)
}

func (r *mp4TagReader) readContainer(parent FileBox, scope tag.Scope, selectedTrack int64) error {
	return r.walk(parent.Body, parent.End, func(box FileBox) error {
		switch box.Type.String() {
		case trackAtom:
			if parent.Type.String() == movieAtom && box.Start == selectedTrack {
				return r.readContainer(box, tag.ScopeTrack, 0)
			}
		case mediaAtom:
			if parent.Type.String() == trackAtom {
				return r.readContainer(box, scope, 0)
			}
		case userDataAtom:
			if parent.Type.String() != userDataAtom {
				return r.readContainer(box, scope, 0)
			}
		case metadataAtom:
			return r.readMeta(box, scope)
		default:
			if parent.Type.String() == userDataAtom && legacyTextKey(box.Type.String()) != tag.Unknown {
				return r.readLegacyText(box, scope)
			}
		}
		return nil
	})
}

func (r *mp4TagReader) readMeta(meta FileBox, scope tag.Scope) error {
	var flags [4]byte
	if meta.End-meta.Body < int64(len(flags)) {
		return io.ErrUnexpectedEOF
	}
	if _, err := r.source.ReadAt(flags[:], meta.Body); err != nil {
		return err
	}
	start := meta.Body
	if binary.BigEndian.Uint32(flags[:]) == 0 {
		start += int64(len(flags))
	}
	var keys []metadataName
	var items []FileBox
	if err := r.walk(start, meta.End, func(box FileBox) error {
		switch box.Type.String() {
		case keysAtom:
			var err error
			keys, err = r.readKeys(box)
			return err
		case itemListAtom:
			items = append(items, box)
		}
		return nil
	}); err != nil {
		return err
	}
	for _, list := range items {
		if err := r.walk(list.Body, list.End, func(item FileBox) error {
			return r.readItem(item, keys, scope)
		}); err != nil {
			return err
		}
	}
	return nil
}

type metadataName struct {
	namespace string
	name      string
}

func (r *mp4TagReader) readKeys(keys FileBox) ([]metadataName, error) {
	var head [8]byte
	if keys.End-keys.Body < int64(len(head)) {
		return nil, io.ErrUnexpectedEOF
	}
	if _, err := r.source.ReadAt(head[:], keys.Body); err != nil {
		return nil, err
	}
	count := binary.BigEndian.Uint32(head[4:])
	if count > maxTagAtoms {
		return nil, fmt.Errorf("MP4 metadata key limit exceeded")
	}
	names := make([]metadataName, 0, int(count))
	err := r.walk(keys.Body+int64(len(head)), keys.End, func(entry FileBox) error {
		if len(names) == int(count) {
			return fmt.Errorf("MP4 metadata key count does not match its table")
		}
		name, err := r.readText(entry.Body, entry.End)
		if err != nil {
			return err
		}
		names = append(names, metadataName{
			namespace: entry.Type.String(),
			name:      name,
		})
		return nil
	})
	if err == nil && len(names) != int(count) {
		err = io.ErrUnexpectedEOF
	}
	return names, err
}

func (r *mp4TagReader) readItem(item FileBox, keys []metadataName, scope tag.Scope) error {
	native := item.Type.String()
	name := metadataName{
		namespace: itunesNamespace,
		name:      displayName(native),
	}
	index := binary.BigEndian.Uint32(item.Type[:])
	switch {
	case index > 0 && uint64(index) <= uint64(len(keys)):
		name = keys[index-1]
	case item.Type[0] == 0:
		return nil // An indexed item without a corresponding key has no stable name.
	}
	var values []FileBox
	if err := r.walk(item.Body, item.End, func(child FileBox) error {
		switch child.Type.String() {
		case meanAtom, nameAtom:
			if native == freeformAtom {
				field, err := r.readText(child.Body+4, child.End)
				if err != nil {
					return err
				}
				if child.Type.String() == meanAtom {
					name.namespace = field
				} else {
					name.name = field
				}
			}
		case dataAtom:
			values = append(values, child)
		}
		return nil
	}); err != nil {
		return err
	}
	key := mp4MetadataKey(native, name)
	for _, value := range values {
		if err := r.readValue(value, native, name, key, scope, native == itunesCover || name.name == quickTimeArtwork); err != nil {
			return err
		}
	}
	return nil
}

func (r *mp4TagReader) readValue(value FileBox, native string, name metadataName, key tag.Key, scope tag.Scope, cover bool) error {
	var head [8]byte
	if value.End-value.Body < int64(len(head)) {
		return io.ErrUnexpectedEOF
	}
	if _, err := r.source.ReadAt(head[:], value.Body); err != nil {
		return err
	}
	start := value.Body + int64(len(head))
	kind := binary.BigEndian.Uint32(head[:4])
	if cover {
		var mime string
		switch kind {
		case mp4JPEG:
			mime = mp4ImageJPEG
		case mp4PNG:
			mime = mp4ImagePNG
		}
		if mime != "" && start < value.End {
			r.result.Pictures = append(
				r.result.Pictures,
				tagdata.NewArtwork(r.source, start, value.End-start, mime, tag.ArtworkFront, ""),
			)
		}
		return nil
	}
	var text string
	var normalized []string
	switch kind {
	case mp4Implicit:
		if native == itunesGenreLegacy {
			var code [2]byte
			if value.End-start != int64(len(code)) {
				return nil
			}
			if _, err := r.source.ReadAt(code[:], start); err != nil {
				return err
			}
			index := uint64(binary.BigEndian.Uint16(code[:]))
			text = strconv.FormatUint(index, 10)
			normalized = []string{""}
			if index > 0 {
				normalized[0] = tagdata.ID3GenreName(index - 1)
			}
			break
		}
		if key != tag.TrackNumber && key != tag.DiscNumber {
			return nil
		}
		// iTunes stores a reserved uint16, the index, and the total.
		var position [4]byte
		if value.End-start < 2+int64(len(position)) {
			return io.ErrUnexpectedEOF
		}
		if _, err := r.source.ReadAt(position[:], start+2); err != nil {
			return err
		}
		text = strconv.FormatUint(uint64(binary.BigEndian.Uint16(position[:2])), 10)
		if total := binary.BigEndian.Uint16(position[2:]); total != 0 {
			text += "/" + strconv.FormatUint(uint64(total), 10)
		}
	case mp4UTF8:
		var err error
		text, err = r.readText(start, value.End)
		if err != nil {
			return err
		}
	case mp4UTF16:
		raw, err := r.readBytes(start, value.End)
		if err != nil {
			return err
		}
		if len(raw)%2 != 0 {
			return io.ErrUnexpectedEOF
		}
		text = mp4UTF16Text(raw)
	default:
		return nil
	}
	r.result.Texts = append(r.result.Texts, tag.SourceTag{
		Key:        key,
		Normalized: normalized,
		Namespace:  name.namespace,
		Name:       name.name,
		Scope:      scope,
		Locale:     binary.BigEndian.Uint32(head[4:]),
		Values:     []string{text},
	})
	return nil
}

func (r *mp4TagReader) readLegacyText(value FileBox, scope tag.Scope) error {
	var head [4]byte
	if value.End-value.Body < int64(len(head)) {
		return io.ErrUnexpectedEOF
	}
	if _, err := r.source.ReadAt(head[:], value.Body); err != nil {
		return err
	}
	start := value.Body + int64(len(head))
	length := int64(binary.BigEndian.Uint16(head[:2]))
	if length > value.End-start {
		return io.ErrUnexpectedEOF
	}
	text, err := r.readText(start, start+length)
	if err != nil {
		return err
	}
	name := value.Type.String()
	r.result.Texts = append(r.result.Texts, tag.SourceTag{
		Key:       legacyTextKey(name),
		Namespace: quickTimeUser,
		Name:      displayName(name),
		Scope:     scope,
		Locale:    uint32(binary.BigEndian.Uint16(head[2:])),
		Values:    []string{text},
	})
	return nil
}

func (r *mp4TagReader) readBytes(start, end int64) ([]byte, error) {
	size := end - start
	if size < 0 || size > maxTagValue || size > r.bytes {
		return nil, fmt.Errorf("MP4 metadata text limit exceeded")
	}
	r.bytes -= size
	value := make([]byte, int(size))
	if size == 0 {
		return value, nil
	}
	_, err := r.source.ReadAt(value, start)
	return value, err
}

func (r *mp4TagReader) readText(start, end int64) (string, error) {
	data, err := r.readBytes(start, end)
	return strings.ToValidUTF8(string(data), "\uFFFD"), err
}

func displayName(native string) string {
	if len(native) > 0 && native[0] == 0xa9 {
		return "©" + native[1:]
	}
	return native
}

func legacyTextKey(native string) tag.Key {
	switch native {
	case itunesGenre, itunesGenreLegacy:
		return tag.Genres
	case itunesDate:
		return tag.Date
	case itunesTrackNumber:
		return tag.TrackNumber
	case itunesDiscNumber:
		return tag.DiscNumber
	case itunesTitle:
		return tag.Title
	case itunesArtists:
		return tag.Artists
	case itunesAlbum:
		return tag.Album
	case itunesAlbumArt:
		return tag.AlbumArtists
	default:
		return tag.Unknown
	}
}

func mp4MetadataKey(native string, name metadataName) tag.Key {
	switch name.name {
	case quickTimeGenre:
		return tag.Genres
	case quickTimeDate:
		return tag.Date
	case quickTimeTitle:
		return tag.Title
	case quickTimeArtists:
		return tag.Artists
	case quickTimeAlbum:
		return tag.Album
	default:
		if native == freeformAtom && strings.EqualFold(name.namespace, "com.apple.iTunes") {
			return tagdata.ReplayGainKey(name.name)
		}
		return legacyTextKey(native)
	}
}

func mp4UTF16Text(raw []byte) string {
	order := binary.ByteOrder(binary.BigEndian)
	if len(raw) >= 2 {
		switch binary.BigEndian.Uint16(raw) {
		case 0xfeff:
			raw = raw[2:]
		case 0xfffe:
			raw = raw[2:]
			order = binary.LittleEndian
		}
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = order.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(units))
}
