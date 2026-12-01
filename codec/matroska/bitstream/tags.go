package bitstream

import (
	"context"
	"errors"
	"io"
	"math/bits"
	"path"
	"slices"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const (
	matroskaTrackUID         = 0x73C5
	matroskaInfo             = 0x1549A966
	matroskaTitle            = 0x7BA9
	matroskaSeekHead         = 0x114D9B74
	matroskaSeek             = 0x4DBB
	matroskaSeekID           = 0x53AB
	matroskaSeekPosition     = 0x53AC
	matroskaCues             = 0x1C53BB6B
	matroskaChapters         = 0x1043A770
	matroskaTags             = 0x1254C367
	matroskaTag              = 0x7373
	matroskaTargets          = 0x63C0
	matroskaTargetType       = 0x68CA
	matroskaTagTrackUID      = 0x63C5
	matroskaTagEditionUID    = 0x63C9
	matroskaTagChapterUID    = 0x63C4
	matroskaTagAttachmentUID = 0x63C6
	matroskaSimpleTag        = 0x67C8
	matroskaTagName          = 0x45A3
	matroskaTagString        = 0x4487
	matroskaTagLanguage      = 0x447A
	matroskaTagLanguageBCP47 = 0x447B

	matroskaAttachments     = 0x1941A469
	matroskaAttachedFile    = 0x61A7
	matroskaFileDescription = 0x467E
	matroskaFileName        = 0x466E
	matroskaFileMediaType   = 0x4660
	matroskaFileData        = 0x465C
)

const (
	matroskaTagNamespace                = "matroska"
	matroskaInfoNamespace               = "matroska:info"
	matroskaTagTitle                    = "TITLE"
	matroskaTagArtist                   = "ARTIST"
	matroskaTagAlbum                    = "ALBUM"
	matroskaTagAlbumArtist              = "ALBUMARTIST"
	matroskaTagAlbumArtistSpaced        = "ALBUM ARTIST"
	matroskaTagGenre                    = "GENRE"
	matroskaTagReleaseDate              = "DATE_RELEASED"
	matroskaTagRecordingDate            = "DATE_RECORDED"
	matroskaTagTrackNumber              = "TRACKNUMBER"
	matroskaTagDiscNumber               = "DISCNUMBER"
	matroskaTagPartNumber               = "PART_NUMBER"
	matroskaDiscTarget                  = 40
	matroskaAlbumTarget                 = 50
	matroskaTrackTarget                 = 30
	matroskaImagePrefix                 = "image/"
	matroskaCoverName                   = "cover"
	matroskaSmallCoverName              = "small_cover"
	matroskaLandscapeCoverName          = "cover_land"
	matroskaSmallLandscapeCoverName     = "small_cover_land"
	matroskaRearCoverName               = "back"
	matroskaSmallRearCoverName          = "small_back"
	matroskaRearLandscapeCoverName      = "back_land"
	matroskaSmallRearLandscapeCoverName = "small_back_land"

	maxMatroskaTagElements = 65536
	maxMatroskaTagText     = 1 << 20
	maxMatroskaTagDepth    = 8
)

type matroskaTagReader struct {
	source              io.ReaderAt
	header              [12]byte
	trackUID            uint64
	elements, textBytes int
	result              tagdata.Result
}

// ReadTags scans Matroska tags. A zero track number selects the preferred audio track.
func ReadTags(ctx context.Context, source io.ReaderAt, size int64, selected uint64) (tagdata.Result, error) {
	source = tagdata.WithReadContext(ctx, source)
	if selected == 0 {
		_, tracks, err := matroskaAudioTracks(ctx, io.NewSectionReader(source, 0, size))
		if err != nil {
			return tagdata.Result{}, err
		}
		selected = tracks[0].id
	}
	r := matroskaTagReader{source: source}
	sections := make(map[int64]matroskaElement)
	scanErr := r.scan(size, selected, sections)
	// The file index and the metadata payloads have separate element budgets.
	r.elements = 0
	var offsets []int64
	for offset := range sections {
		offsets = append(offsets, offset)
	}
	slices.Sort(offsets)
	for _, offset := range offsets {
		if err := r.readSection(sections[offset]); err != nil {
			return r.result, errors.Join(scanErr, err)
		}
	}
	return r.result, scanErr
}

func (r *matroskaTagReader) scan(size int64, selected uint64, sections map[int64]matroskaElement) error {
	header, err := r.element(0, size)
	if err != nil {
		return err
	}
	segment, err := r.element(header.end, size)
	if err != nil {
		return err
	}
	if header.id != matroskaEBML || header.unknown || segment.id != matroskaSegment {
		return audio.ErrUnsupportedFormat
	}
	for pos := segment.body; pos < segment.end; {
		el, err := r.element(pos, segment.end)
		if err != nil {
			return err
		}
		switch {
		case segment.unknown && matroskaRootElement(el.id):
			return nil
		case el.id == matroskaCluster && el.unknown:
			pos, err = r.skipCluster(el)
			if err != nil {
				return err
			}
			continue
		case el.unknown:
			return audio.ErrUnsupportedFormat
		case el.id == matroskaTracks:
			if err := r.readTrackUID(el, selected); err != nil {
				return err
			}
		case el.id == matroskaSeekHead:
			// An index is optional. Ignore stale offsets and keep scanning.
			if err := r.readSeekHead(segment, el, sections); err != nil {
				return err
			}
		case el.id == matroskaTags || el.id == matroskaAttachments || el.id == matroskaInfo:
			sections[pos] = el
		}
		pos = el.end
	}
	return nil
}

func (r *matroskaTagReader) readTrackUID(table matroskaElement, selected uint64) error {
	return r.children(table, func(entry matroskaElement) error {
		if entry.id != matroskaTrack || r.trackUID != 0 {
			return nil
		}
		var number uint64
		var uid matroskaElement
		if err := r.children(entry, func(field matroskaElement) error {
			var err error
			switch field.id {
			case matroskaTrackNumber:
				number, err = readMatroskaPacketUint(r.source, field)
			case matroskaTrackUID:
				uid = field
			}
			return err
		}); err != nil {
			return err
		}
		if number != selected {
			return nil
		}
		var err error
		r.trackUID, err = readMatroskaPacketUint(r.source, uid)
		return err
	})
}

func (r *matroskaTagReader) skipCluster(cluster matroskaElement) (int64, error) {
	pos := cluster.body
	for pos < cluster.end {
		el, err := r.clusterElement(pos, cluster.end)
		if err != nil {
			return 0, err
		}
		if matroskaSegmentChild(el.id) || matroskaRootElement(el.id) {
			return pos, nil
		}
		if el.unknown {
			return 0, audio.ErrUnsupportedFormat
		}
		pos = el.end
	}
	return pos, nil
}

func (r *matroskaTagReader) readSeekHead(segment, head matroskaElement, sections map[int64]matroskaElement) error {
	return r.children(head, func(el matroskaElement) error {
		if el.id != matroskaSeek {
			return nil
		}
		var id, position uint64
		if err := r.children(el, func(field matroskaElement) error {
			var err error
			switch field.id {
			case matroskaSeekID:
				id, err = readMatroskaPacketUint(r.source, field)
			case matroskaSeekPosition:
				position, err = readMatroskaPacketUint(r.source, field)
			}
			return err
		}); err != nil {
			return err
		}
		if position >= uint64(segment.end-segment.body) || (id != matroskaTags && id != matroskaAttachments) {
			return nil
		}
		offset := segment.body + int64(position)
		section, err := r.element(offset, segment.end)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return err
		}
		if err == nil && section.id == id && !section.unknown {
			sections[offset] = section
		}
		return nil
	})
}

func (r *matroskaTagReader) readSection(el matroskaElement) error {
	switch el.id {
	case matroskaTags:
		return r.children(el, r.readTag)
	case matroskaAttachments:
		return r.children(el, r.readAttachment)
	case matroskaInfo:
		return r.children(el, func(field matroskaElement) error {
			if field.id != matroskaTitle {
				return nil
			}
			value, err := r.text(field)
			if err != nil {
				return err
			}
			r.result.Texts = append(r.result.Texts, tagdata.Text{
				Key: tag.Title,
				SourceTag: tagdata.SourceTag{
					Namespace: matroskaInfoNamespace,
					Name:      matroskaTagTitle,
					Values:    []string{value},
					Scope:     tagdata.File,
				},
			})
			return nil
		})
	default:
		return nil
	}
}

type matroskaTagTarget struct {
	level                 uint64
	track, matched, other bool
}

func (r *matroskaTagReader) readTag(el matroskaElement) error {
	if el.id != matroskaTag {
		return nil
	}
	target := matroskaTagTarget{level: matroskaAlbumTarget}
	var simple []matroskaElement
	if err := r.children(el, func(field matroskaElement) error {
		switch field.id {
		case matroskaTargets:
			return r.readTagTarget(field, &target)
		case matroskaSimpleTag:
			simple = append(simple, field)
		}
		return nil
	}); err != nil {
		return err
	}
	if target.other || (target.track && !target.matched) {
		return nil
	}
	scope := tagdata.File
	switch {
	case target.level == matroskaAlbumTarget:
		scope = tagdata.AlbumScope
	case target.track || target.level == matroskaTrackTarget:
		scope = tagdata.SelectedTrack
	}
	for _, field := range simple {
		if err := r.readSimpleTag(field, scope, target.level, "", 0); err != nil {
			return err
		}
	}
	return nil
}

func (r *matroskaTagReader) readTagTarget(el matroskaElement, target *matroskaTagTarget) error {
	return r.children(el, func(field matroskaElement) error {
		switch field.id {
		case matroskaTargetType, matroskaTagTrackUID:
			value, err := readMatroskaPacketUint(r.source, field)
			if err != nil {
				return err
			}
			if field.id == matroskaTargetType {
				target.level = value
			} else {
				target.track = true
				target.matched = target.matched || value == 0 || value == r.trackUID
			}
		case matroskaTagEditionUID, matroskaTagChapterUID, matroskaTagAttachmentUID:
			target.other = true
		}
		return nil
	})
}

func (r *matroskaTagReader) readSimpleTag(el matroskaElement, scope tagdata.Scope, level uint64, parent string, depth int) error {
	if depth == maxMatroskaTagDepth {
		return errPacketLimit
	}
	var name, value, language, bcp47 string
	var hasValue bool
	var nested []matroskaElement
	if err := r.children(el, func(field matroskaElement) error {
		var err error
		switch field.id {
		case matroskaTagName:
			name, err = r.text(field)
		case matroskaTagString:
			hasValue = true
			value, err = r.text(field)
		case matroskaTagLanguage:
			language, err = r.text(field)
		case matroskaTagLanguageBCP47:
			bcp47, err = r.text(field)
		case matroskaSimpleTag:
			nested = append(nested, field)
		}
		return err
	}); err != nil {
		return err
	}
	if name == "" {
		return nil
	}
	if hasValue {
		key := tag.Unknown
		if parent == "" {
			key = matroskaCanonicalTag(name, scope, level)
		}
		if bcp47 != "" {
			language = bcp47
		}
		r.result.Texts = append(r.result.Texts, tagdata.Text{
			Key: key,
			SourceTag: tagdata.SourceTag{
				Namespace: matroskaTagNamespace,
				Name:      name,
				Qualifier: parent,
				Values:    []string{value},
				Language:  language,
				Scope:     scope,
			},
		})
	}
	if parent != "" {
		name = parent + "/" + name
	}
	for _, field := range nested {
		if err := r.readSimpleTag(field, scope, level, name, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func matroskaCanonicalTag(name string, scope tagdata.Scope, level uint64) tag.Key {
	switch strings.ToUpper(name) {
	case matroskaTagGenre:
		return tag.Genres
	case matroskaTagReleaseDate, matroskaTagRecordingDate:
		return tag.Date
	case matroskaTagTrackNumber:
		return tag.TrackNumber
	case matroskaTagDiscNumber:
		return tag.DiscNumber
	case matroskaTagPartNumber:
		switch level {
		case matroskaTrackTarget:
			return tag.TrackNumber
		case matroskaDiscTarget:
			return tag.DiscNumber
		}
		return tag.Unknown
	case matroskaTagTitle:
		if scope == tagdata.AlbumScope {
			return tag.Album
		}
		return tag.Title
	case matroskaTagArtist:
		if scope == tagdata.AlbumScope {
			return tag.AlbumArtists
		}
		return tag.Artists
	case matroskaTagAlbum:
		return tag.Album
	case matroskaTagAlbumArtist, matroskaTagAlbumArtistSpaced:
		return tag.AlbumArtists
	default:
		return tag.Unknown
	}
}

func (r *matroskaTagReader) readAttachment(el matroskaElement) error {
	if el.id != matroskaAttachedFile {
		return nil
	}
	var fileData matroskaElement
	var name, mimeType, description string
	if err := r.children(el, func(field matroskaElement) error {
		var err error
		switch field.id {
		case matroskaFileName:
			name, err = r.text(field)
		case matroskaFileMediaType:
			mimeType, err = r.text(field)
		case matroskaFileDescription:
			description, err = r.text(field)
		case matroskaFileData:
			fileData = field
		}
		return err
	}); err != nil {
		return err
	}
	if !strings.HasPrefix(strings.ToLower(mimeType), matroskaImagePrefix) || fileData.end == fileData.body {
		return nil
	}
	var role tagdata.ArtworkRole
	base := path.Base(name)
	switch strings.TrimSuffix(base, path.Ext(base)) {
	case matroskaCoverName, matroskaSmallCoverName, matroskaLandscapeCoverName, matroskaSmallLandscapeCoverName:
		role = tagdata.FrontCover
	case matroskaRearCoverName, matroskaSmallRearCoverName, matroskaRearLandscapeCoverName, matroskaSmallRearLandscapeCoverName:
		role = tagdata.BackCover
	}
	r.result.Pictures = append(r.result.Pictures, tagdata.NewArtwork(r.source,
		fileData.body, fileData.end-fileData.body, mimeType, role, description))
	return nil
}

func (r *matroskaTagReader) children(parent matroskaElement, consume func(matroskaElement) error) error {
	for pos := parent.body; pos < parent.end; {
		el, err := r.element(pos, parent.end)
		if err != nil {
			return err
		}
		if el.unknown {
			return audio.ErrUnsupportedFormat
		}
		if err := consume(el); err != nil {
			return err
		}
		pos = el.end
	}
	return nil
}

func (r *matroskaTagReader) text(el matroskaElement) (string, error) {
	size := el.end - el.body
	if size > int64(maxMatroskaTagText-r.textBytes) {
		return "", errPacketLimit
	}
	r.textBytes += int(size)
	if size == 0 {
		return "", nil
	}
	value := make([]byte, size)
	if _, err := r.source.ReadAt(value, el.body); err != nil {
		return "", err
	}
	return strings.ToValidUTF8(strings.TrimRight(string(value), "\x00"), "�"), nil
}

// Five bytes cover common Block headers. When the cluster ends, the
// segment-level element uses a four-byte ID, so the read ends at its size.
func (r *matroskaTagReader) clusterElement(offset, limit int64) (matroskaElement, error) {
	header := r.header[:5]
	if limit-offset < int64(len(header)) || r.elements == maxMatroskaTagElements {
		return r.element(offset, limit)
	}
	if _, err := r.source.ReadAt(header, offset); err != nil {
		return matroskaElement{}, err
	}
	el, err := parseMatroskaElement(header, offset, limit)
	if err != nil {
		// Larger headers cross the prefix and need exact reads.
		return r.element(offset, limit)
	}
	r.elements++
	return el, nil
}

// element reads only the EBML header so an attachment's payload stays lazy.
func (r *matroskaTagReader) element(offset, limit int64) (matroskaElement, error) {
	if r.elements == maxMatroskaTagElements {
		return matroskaElement{}, errPacketLimit
	}
	r.elements++
	if offset < 0 || limit-offset < 2 {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	header := r.header[:]
	if _, err := r.source.ReadAt(header[:2], offset); err != nil {
		return matroskaElement{}, err
	}
	idWidth := 1 + bits.LeadingZeros8(header[0])
	if idWidth > 4 || int64(idWidth+1) > limit-offset {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	if idWidth > 1 {
		if _, err := r.source.ReadAt(header[2:idWidth+1], offset+2); err != nil {
			return matroskaElement{}, err
		}
	}
	sizeWidth := 1 + bits.LeadingZeros8(header[idWidth])
	width := idWidth + sizeWidth
	if sizeWidth > 8 || int64(width) > limit-offset {
		return matroskaElement{}, io.ErrUnexpectedEOF
	}
	if sizeWidth > 1 {
		if _, err := r.source.ReadAt(header[idWidth+1:width], offset+int64(idWidth+1)); err != nil {
			return matroskaElement{}, err
		}
	}
	return parseMatroskaElement(header[:width], offset, limit)
}
