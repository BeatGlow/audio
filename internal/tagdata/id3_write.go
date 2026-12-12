package tagdata

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BeatGlow/audio/tag"
)

// ErrUnsupportedID3 indicates a field or picture that cannot be represented in ID3.
var ErrUnsupportedID3 = errors.New("unsupported ID3 metadata")

const (
	id3TrackTotal = "TRACKTOTAL"
	id3DiscTotal  = "DISCTOTAL"
)

var id3EncodeText = [...]struct {
	key tag.Key
	id  id3FrameID
}{
	{key: tag.Title, id: id3Title},
	{key: tag.Artists, id: id3Artist},
	{key: tag.Album, id: id3Album},
	{key: tag.AlbumArtists, id: id3AlbumArtist},
	{key: tag.Genres, id: id3Genre},
	{key: tag.Date, id: id3RecordingDate},
	{key: tag.Composers, id: id3Composer},
	{key: tag.Conductors, id: id3Conductor},
	{key: tag.SortTitle, id: id3SortTitle},
	{key: tag.SortArtist, id: id3SortArtist},
	{key: tag.SortAlbumArtist, id: id3SortAlbumArt},
	{key: tag.Compilation, id: id3Compilation},
	{key: tag.OriginalDate, id: id3OriginalDate},
	{key: tag.DiscSubtitle, id: id3DiscSubtitle},
	{key: tag.Labels, id: id3Publisher},
	{key: tag.BPM, id: id3BPM},
	{key: tag.InitialKey, id: id3InitialKey},
}

// id3WritesKey reports whether EncodeID3 writes the key as a frame.
func id3WritesKey(key tag.Key) bool {
	for _, mapping := range id3EncodeText {
		if mapping.key == key {
			return true
		}
	}
	for _, mapping := range id3UserTexts {
		if mapping.key == key {
			return true
		}
	}
	switch key {
	case tag.Performers, tag.Comment, tag.MusicBrainzRecordingID:
		return true
	}
	return false
}

// EncodeID3 builds a bounded ID3v2.4 block, opening and closing selected
// artwork before the caller writes its container header.
func EncodeID3(ctx context.Context, metadata tag.Metadata, strict bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sourceTags := metadata.SourceTags()
	if strict {
		if err := validateID3Text(metadata, sourceTags); err != nil {
			return nil, err
		}
	}

	builder := id3Builder{data: []byte("ID3\x04\x00\x00\x00\x00\x00\x00")}
	for _, field := range id3EncodeText {
		values := metadata.Values(field.key)
		if field.key == tag.BPM && len(values) != 0 {
			text, err := id3BPMText(values[0], strict)
			if err != nil {
				return nil, err
			}
			values = nil
			if text != "" {
				values = []string{text}
			}
		}
		if len(values) == 0 {
			continue
		}
		if err := builder.addText(field.id, values); err != nil {
			return nil, err
		}
	}
	if err := builder.addPositions(id3TrackNumber, id3TrackTotal,
		id3PositionValues(sourceTags, tag.TrackNumber), metadata.Values(tag.TrackCount)); err != nil {
		return nil, err
	}
	if err := builder.addPositions(id3DiscNumber, id3DiscTotal,
		id3PositionValues(sourceTags, tag.DiscNumber), metadata.Values(tag.DiscCount)); err != nil {
		return nil, err
	}

	for _, field := range ReplayGainFields(metadata.ReplayGain()) {
		if err := builder.addUserText(field.Name, field.Value); err != nil {
			return nil, err
		}
	}

	for _, mapping := range id3UserTexts {
		if values := metadata.Values(mapping.key); len(values) != 0 {
			if err := builder.addText(id3UserText, append([]string{mapping.description}, values...)); err != nil {
				return nil, err
			}
		}
	}
	if err := builder.addExtended(metadata, strict); err != nil {
		return nil, err
	}

	if err := builder.addPictures(ctx, metadata.Artwork(), strict); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if builder.frames == 0 {
		return nil, nil
	}
	putID3Size(builder.data[6:], len(builder.data)-ID3HeaderSize)
	return builder.data, nil
}

// id3PositionValues follows the same source order and scope preference as
// Metadata.Values, keeping each position's paired total.
func id3PositionValues(fields []tag.SourceTag, key tag.Key) []string {
	var positions []string
	best := -1
	for _, field := range fields {
		if field.Key != key {
			continue
		}
		priority := id3PositionScopePriority(field.Scope)
		if priority < best {
			continue
		}
		values := field.Values
		if field.Normalized != nil {
			values = field.Normalized
		}
		for i, value := range values {
			position, total, _ := strings.Cut(value, "/")
			position = id3PositionNumber(position)
			if position == "" {
				continue
			}
			if priority > best {
				positions, best = positions[:0], priority
			}
			total = id3PositionNumber(total)
			if total == "" && field.Normalized != nil && len(values) == len(field.Values) {
				// A decoder may normalize just the position.
				rawPosition, rawTotal, _ := strings.Cut(field.Values[i], "/")
				if id3PositionNumber(rawPosition) == position {
					total = id3PositionNumber(rawTotal)
				}
			}
			if total != "" {
				position += "/" + total
			}
			positions = append(positions, position)
		}
	}
	return positions
}

func id3PositionScopePriority(scope tag.Scope) int {
	switch scope {
	case tag.ScopeStream:
		return 3
	case tag.ScopeTrack:
		return 2
	case tag.ScopeFile:
		return 1
	default:
		return 0
	}
}

func id3PositionNumber(value string) string {
	number, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
	if err != nil || number == 0 {
		return ""
	}
	return strconv.FormatUint(number, 10)
}

func validateID3Text(metadata tag.Metadata, fields []tag.SourceTag) error {
	for _, field := range fields {
		switch field.Key {
		case tag.TrackNumber, tag.TrackCount, tag.DiscNumber, tag.DiscCount:
			continue
		}
		if IsReplayGainKey(field.Key) {
			continue // Written from the typed gain.
		}
		if id3WritesKey(field.Key) {
			continue
		}
		values := field.Values
		if field.Key != tag.Unknown {
			values = metadata.Values(field.Key)
		}
		for _, value := range values {
			if value != "" {
				switch field.Key {
				case tag.NowPlaying:
					return fmt.Errorf("%w: ID3 metadata key NowPlaying", ErrUnsupportedID3)
				case tag.Station:
					return fmt.Errorf("%w: ID3 metadata key Station", ErrUnsupportedID3)
				case tag.Unknown:
					return fmt.Errorf("%w: ID3 field %q in namespace %q",
						ErrUnsupportedID3, field.Name, field.Namespace)
				default:
					return fmt.Errorf("%w: ID3 metadata key %d", ErrUnsupportedID3, field.Key)
				}
			}
		}
	}
	return nil
}

type id3Picture struct {
	artwork   tag.Artwork
	mediaType string
	kind      byte
}

func newID3Picture(item tag.Artwork) (id3Picture, bool) {
	mediaType, params, err := mime.ParseMediaType(item.MIMEType)
	if err != nil || len(params) != 0 || !strings.HasPrefix(mediaType, "image/") ||
		len(mediaType) > 255 || len(item.Description) > maxID3Text || !validID3String(item.Description) {
		return id3Picture{}, false
	}
	var role byte
	switch item.Role {
	case tag.ArtworkOther:
	case tag.ArtworkFront:
		role = 3
	case tag.ArtworkBack:
		role = 4
	default:
		return id3Picture{}, false
	}
	return id3Picture{artwork: item, mediaType: mediaType, kind: role}, true
}

type id3Builder struct {
	data   []byte
	frames int
}

func (b *id3Builder) addPositions(id id3FrameID, qualifier string, positions, totals []string) error {
	if len(positions) != 0 {
		position, total, _ := strings.Cut(positions[0], "/")
		if len(totals) != 0 {
			positions[0] = position + "/" + totals[0]
		} else if total != "" {
			totals = []string{total}
		}
		if err := b.addText(id, positions); err != nil {
			return err
		}
	}
	if len(totals) != 0 {
		return b.addText(id3UserText, append([]string{qualifier}, totals...))
	}
	return nil
}

// addExtended adds the frames that are not plain text or TXXX: the TMCL
// musician credits (ID3v2.4 section 4.2.2), one COMM frame without a
// description (section 4.10) and the MusicBrainz recording ID as a UFID frame
// (section 4.1, up to 64 bytes of identifier).
func (b *id3Builder) addExtended(metadata tag.Metadata, strict bool) error {
	if performers := metadata.Values(tag.Performers); len(performers) != 0 {
		pairs := make([]string, 0, 2*len(performers))
		for _, performer := range performers {
			role, name := id3PerformerPair(performer)
			pairs = append(pairs, role, name)
		}
		if err := b.addText(id3MusicianList, pairs); err != nil {
			return err
		}
	}
	if comment := metadata.Comment(); comment != "" {
		if !validID3String(comment) {
			return fmt.Errorf("%w: ID3 frame %s requires UTF-8 text without NUL", ErrUnsupportedID3, id3Comment)
		}
		if len(comment) > maxID3Text-6 {
			return fmt.Errorf("ID3 text frame %s exceeds metadata limit", id3Comment)
		}
		header := append([]byte{3}, id3UnknownLanguage...)
		header = append(header, 0) // Empty description.
		if err := b.addFrame(id3Comment, header, []byte(comment)); err != nil {
			return err
		}
	}
	if id := metadata.MusicBrainzRecordingID(); id != "" {
		if len(id) > 64 || !validID3String(id) || !isLatin1ASCII(id) {
			if strict {
				return fmt.Errorf("%w: ID3 UFID identifier of %d bytes", ErrUnsupportedID3, len(id))
			}
			return nil
		}
		return b.addFrame(id3UniqueFileID, append([]byte(id3MusicBrainzOwner), 0), []byte(id))
	}
	return nil
}

func isLatin1ASCII(value string) bool {
	for i := range len(value) {
		if value[i] >= 0x80 {
			return false
		}
	}
	return true
}

// addUserText adds a TXXX frame with the description and one value.
func (b *id3Builder) addUserText(description, value string) error {
	return b.addText(id3UserText, []string{description, value})
}

func (b *id3Builder) addText(id id3FrameID, values []string) error {
	payload := []byte{3} // UTF-8
	for i, value := range values {
		if !validID3String(value) {
			return fmt.Errorf("%w: ID3 frame %s requires UTF-8 text without NUL", ErrUnsupportedID3, id)
		}
		if len(value) > maxID3Text-len(payload)-min(i, 1) {
			return fmt.Errorf("ID3 text frame %s exceeds metadata limit", id)
		}
		if i != 0 {
			payload = append(payload, 0)
		}
		payload = append(payload, value...)
	}
	return b.addFrame(id, payload, nil)
}

func validID3String(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func (b *id3Builder) addPictures(ctx context.Context, artwork []tag.Artwork, strict bool) error {
	pictures := make([]id3Picture, 0, min(len(artwork), maxID3Frames))
	descriptions := make(map[string]int)
	for _, item := range artwork {
		picture, ok := newID3Picture(item)
		if !ok {
			if strict {
				return fmt.Errorf("%w: ID3 artwork MIME type %q, role %d or description",
					ErrUnsupportedID3, item.MIMEType, item.Role)
			}
			continue
		}
		if len(pictures) == maxID3Frames-b.frames {
			return fmt.Errorf("ID3 artwork exceeds metadata limit")
		}
		pictures = append(pictures, picture)
		// Reserve every original description before generating any suffixes.
		descriptions[item.Description] = 0
	}
	for _, picture := range pictures {
		description := uniqueID3Description(picture.artwork.Description, descriptions)
		header := append([]byte{3}, picture.mediaType...)
		header = append(header, 0, picture.kind)
		header = append(header, description...)
		header = append(header, 0)
		if err := b.addArtwork(ctx, picture.artwork, header); err != nil {
			return err
		}
	}
	return nil
}

// uniqueID3Description retains the first use of each original description.
// A repeated description gets a suffix that avoids existing and generated names.
func uniqueID3Description(description string, descriptions map[string]int) string {
	ordinal := descriptions[description] + 1
	if ordinal == 1 {
		descriptions[description] = ordinal
		return description
	}
	base := description
	if base == "" {
		base = "Artwork"
	}
	for ; ; ordinal++ {
		suffix := " (" + strconv.Itoa(ordinal) + ")"
		end := min(len(base), maxID3Text-len(suffix))
		for end < len(base) && !utf8.RuneStart(base[end]) {
			end--
		}
		candidate := base[:end] + suffix
		if _, reserved := descriptions[candidate]; !reserved {
			descriptions[candidate] = 1
			descriptions[description] = ordinal
			return candidate
		}
	}
}

func (b *id3Builder) addArtwork(ctx context.Context, item tag.Artwork, header []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.Size < -1 {
		return fmt.Errorf("invalid ID3 artwork size %d", item.Size)
	}
	remaining := int64(maxID3Tag - len(b.data) - 10 - len(header))
	if b.frames == maxID3Frames || remaining < 1 || item.Size > remaining {
		return fmt.Errorf("ID3 artwork exceeds metadata limit")
	}
	reader, err := item.Open(ctx)
	if err != nil {
		return fmt.Errorf("open ID3 artwork: %w", err)
	}
	if reader == nil {
		return fmt.Errorf("open ID3 artwork: nil reader")
	}
	if item.Size >= 0 {
		remaining = item.Size
	}
	image, readErr := io.ReadAll(io.LimitReader(id3ArtworkReader{ctx: ctx, reader: reader}, remaining+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return fmt.Errorf("read ID3 artwork: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.Size >= 0 && int64(len(image)) != item.Size {
		return fmt.Errorf("ID3 artwork length %d differs from declared size %d", len(image), item.Size)
	}
	if len(image) == 0 || int64(len(image)) > remaining {
		return fmt.Errorf("ID3 artwork is empty or exceeds metadata limit")
	}
	return b.addFrame(id3PictureID, header, image)
}

type id3ArtworkReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r id3ArtworkReader) Read(dst []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(dst)
}

func (b *id3Builder) addFrame(id id3FrameID, first, second []byte) error {
	length := len(first) + len(second)
	if b.frames == maxID3Frames || length > maxID3Tag-len(b.data)-10 {
		return fmt.Errorf("ID3 metadata limit exceeded")
	}
	b.data = append(b.data, id...)
	offset := len(b.data)
	b.data = append(b.data, 0, 0, 0, 0, 0, 0)
	putID3Size(b.data[offset:], length)
	b.data = append(b.data, first...)
	b.data = append(b.data, second...)
	b.frames++
	return nil
}

func putID3Size(dst []byte, size int) {
	for i := 3; i >= 0; i-- {
		dst[i] = byte(size & 0x7f)
		size >>= 7
	}
}
