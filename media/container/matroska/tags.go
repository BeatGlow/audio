package matroska

import (
	"context"
	"errors"
	"io"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

// Target levels of Matroska tags.
const (
	targetTrack = 30
	targetDisc  = 40
	targetAlbum = 50
)

const (
	tagNamespace  = "matroska"
	infoNamespace = "matroska:info"
	docNamespace  = "matroska:ebml"
)

// tagGroup is one Tag element: the tags of one target.
type tagGroup struct {
	uids  []uint64 // TagTrackUID values, when the target names tracks.
	named bool     // The target has a TagTrackUID.
	texts []tag.SourceTag
}

// all reports whether the group applies to every track, which a UID of zero
// asks for.
func (g tagGroup) all() bool { return !g.named || slices.Contains(g.uids, 0) }

type tagBudget struct{ elements, text int }

// parseTagBody appends the tag groups of a Tags element. A malformed tag
// keeps the groups read before it.
func (f *file) parseTagBody(body []byte) error {
	budget := &tagBudget{}
	return children(body, func(id uint64, data []byte) error {
		if id != idTag {
			return nil
		}
		g, ok, err := parseTag(data, budget)
		if ok {
			f.groups = append(f.groups, g)
		}
		return err
	})
}

func parseTag(body []byte, budget *tagBudget) (tagGroup, bool, error) {
	var g tagGroup
	level := uint64(targetAlbum)
	other := false
	var simple [][]byte
	err := children(body, func(id uint64, data []byte) error {
		if budget.elements++; budget.elements > maxTagElements {
			return errLimit
		}
		switch id {
		case idTargets:
			return children(data, func(id uint64, data []byte) error {
				switch id {
				case idTargetTypeValue:
					v, err := uintValue(data)
					if err != nil {
						return err
					}
					level = v
				case idTagTrackUID:
					v, err := uintValue(data)
					if err != nil {
						return err
					}
					g.named = true
					g.uids = append(g.uids, v)
				case idTagEditionUID, idTagChapterUID, idTagAttachmentUID:
					other = true
				}
				return nil
			})
		case idSimpleTag:
			simple = append(simple, data)
		}
		return nil
	})
	if err != nil || other {
		return g, false, err
	}
	scope := tag.ScopeFile
	switch {
	case level == targetAlbum:
		scope = tag.ScopeAlbum
	case g.named || level == targetTrack:
		scope = tag.ScopeTrack
	}
	for _, s := range simple {
		if err := parseSimpleTag(s, scope, level, "", 0, budget, &g.texts); err != nil {
			return g, true, err
		}
	}
	return g, true, nil
}

func parseSimpleTag(body []byte, scope tag.Scope, level uint64, parent string, depth int, budget *tagBudget, out *[]tag.SourceTag) error {
	if depth == maxTagDepth {
		return errLimit
	}
	var name, value, language, bcp47 string
	var hasValue bool
	var nested [][]byte
	text := func(data []byte) (string, error) {
		if budget.text += len(data); budget.text > maxTagText {
			return "", errLimit
		}
		return cleanText(data), nil
	}
	err := children(body, func(id uint64, data []byte) error {
		if budget.elements++; budget.elements > maxTagElements {
			return errLimit
		}
		var err error
		switch id {
		case idTagName:
			name, err = text(data)
		case idTagString:
			hasValue = true
			value, err = text(data)
		case idTagLanguage:
			language, err = text(data)
		case idTagLanguageBCP47:
			bcp47, err = text(data)
		case idSimpleTag:
			nested = append(nested, data)
		}
		return err
	})
	if err != nil || name == "" {
		return err
	}
	if hasValue {
		key := tag.Unknown
		if parent == "" {
			key = canonicalTag(name, scope, level)
		} else if strings.EqualFold(name, "SORT_WITH") {
			key = sortWithKey(parent, scope)
		} else if strings.EqualFold(parent, "ORIGINAL") && strings.EqualFold(name, "DATE_RELEASED") {
			// The Matroska tagging specification nests the tags of the
			// original work under ORIGINAL.
			key = tag.OriginalDate
		}
		if bcp47 != "" {
			language = bcp47
		}
		*out = append(*out, tag.SourceTag{
			Key:       key,
			Namespace: tagNamespace,
			Name:      name,
			Qualifier: parent,
			Values:    []string{value},
			Language:  language,
			Scope:     scope,
		})
	}
	if parent != "" {
		name = parent + "/" + name
	}
	for _, n := range nested {
		if err := parseSimpleTag(n, scope, level, name, depth+1, budget, out); err != nil {
			return err
		}
	}
	return nil
}

func canonicalTag(name string, scope tag.Scope, level uint64) tag.Key {
	switch strings.ToUpper(name) {
	case "GENRE":
		return tag.Genres
	case "DATE_RELEASED", "DATE_RECORDED":
		return tag.Date
	case "TRACKNUMBER":
		return tag.TrackNumber
	case "DISCNUMBER":
		return tag.DiscNumber
	case "PART_NUMBER":
		switch level {
		case targetTrack:
			return tag.TrackNumber
		case targetDisc:
			return tag.DiscNumber
		}
		return tag.Unknown
	case "TITLE":
		if scope == tag.ScopeAlbum {
			return tag.Album
		}
		return tag.Title
	case "ARTIST":
		if scope == tag.ScopeAlbum {
			return tag.AlbumArtists
		}
		return tag.Artists
	case "ALBUM":
		return tag.Album
	case "ALBUMARTIST", "ALBUM ARTIST":
		return tag.AlbumArtists
	case "REPLAYGAIN_GAIN":
		// The target level says what the gain describes.
		if scope == tag.ScopeAlbum {
			return tag.ReplayGainAlbumGain
		}
		return tag.ReplayGainTrackGain
	case "REPLAYGAIN_PEAK":
		if scope == tag.ScopeAlbum {
			return tag.ReplayGainAlbumPeak
		}
		return tag.ReplayGainTrackPeak
	}
	if key := tagdata.ReplayGainKey(name); key != tag.Unknown {
		return key
	}
	return extendedTag(name, level)
}

// sortWithKey maps SORT_WITH, the child SimpleTag that holds the sort form of
// its parent (Matroska tagging specification, "Nested Information"). Its
// example puts SORT_WITH under ARTIST at the ALBUM level, which is the album
// artist. The title of an album has no key for its sort form.
func sortWithKey(parent string, scope tag.Scope) tag.Key {
	switch strings.ToUpper(parent) {
	case "TITLE":
		if scope != tag.ScopeAlbum {
			return tag.SortTitle
		}
	case "ARTIST":
		if scope == tag.ScopeAlbum {
			return tag.SortAlbumArtist
		}
		return tag.SortArtist
	case "ALBUMARTIST", "ALBUM ARTIST":
		return tag.SortAlbumArtist
	}
	return tag.Unknown
}

// extendedTag maps the names of the extended keys. COMPOSER, CONDUCTOR,
// LEAD_PERFORMER, LABEL, PUBLISHER, CATALOG_NUMBER, COMMENT, BPM and
// INITIAL_KEY are official names in the Matroska tagging specification, and
// SUBTITLE at the disc level (40) is its nearest name for a disc subtitle.
// The specification has no names for the rest. They use the Vorbis column of
// the MusicBrainz Picard tag mapping table, as taggers do: PERFORMER,
// COMPILATION, ORIGINALDATE, DISCSUBTITLE and the MUSICBRAINZ_* IDs, where
// MUSICBRAINZ_TRACKID is the recording and MUSICBRAINZ_RELEASETRACKID the
// release track. DATE_RELEASED stays the date, as the specification defines it.
func extendedTag(name string, level uint64) tag.Key {
	switch strings.ToUpper(name) {
	case "COMPOSER":
		return tag.Composers
	case "LEAD_PERFORMER", "PERFORMER":
		return tag.Performers
	case "CONDUCTOR":
		return tag.Conductors
	case "LABEL", "PUBLISHER":
		return tag.Labels
	case "CATALOG_NUMBER":
		return tag.CatalogNumbers
	case "COMMENT":
		return tag.Comment
	case "BPM":
		return tag.BPM
	case "INITIAL_KEY":
		return tag.InitialKey
	case "COMPILATION":
		return tag.Compilation
	case "ORIGINALDATE":
		return tag.OriginalDate
	case "DISCSUBTITLE":
		return tag.DiscSubtitle
	case "SUBTITLE":
		if level == targetDisc {
			return tag.DiscSubtitle
		}
	case "MUSICBRAINZ_RELEASETRACKID":
		return tag.MusicBrainzTrackID
	case "MUSICBRAINZ_TRACKID":
		return tag.MusicBrainzRecordingID
	case "MUSICBRAINZ_ALBUMID":
		return tag.MusicBrainzReleaseID
	case "MUSICBRAINZ_RELEASEGROUPID":
		return tag.MusicBrainzReleaseGroupID
	case "MUSICBRAINZ_ARTISTID":
		return tag.MusicBrainzArtistIDs
	case "MUSICBRAINZ_ALBUMARTISTID":
		return tag.MusicBrainzAlbumArtistIDs
	}
	return tag.Unknown
}

// readHeaderAt reads an element header at off from a random-access input. The
// element ends at end, clamped to limit when its size is unknown.
func readHeaderAt(at io.ReaderAt, off, limit int64) (id uint64, body, end int64, unknown bool, err error) {
	var buf [16]byte
	if off < 0 || off >= limit {
		return 0, 0, 0, false, io.EOF
	}
	n, rerr := at.ReadAt(buf[:min(int64(len(buf)), limit-off)], off)
	if n == 0 {
		if rerr == nil || errors.Is(rerr, io.EOF) {
			rerr = io.EOF
		}
		return 0, 0, 0, false, rerr
	}
	id, size, unknown, hlen, err := elementHeader(buf[:n])
	if err != nil {
		return 0, 0, 0, false, err
	}
	body = off + int64(hlen)
	if unknown {
		return id, body, limit, true, nil
	}
	if size > limit-body {
		return id, body, limit, false, errTruncated
	}
	return id, body, body + size, false, nil
}

// readBodyAt reads the body of an element.
func readBodyAt(at io.ReaderAt, body, end int64) ([]byte, error) {
	b := make([]byte, end-body)
	n, err := at.ReadAt(b, body)
	if n == len(b) {
		return b, nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return nil, err
}

// walk indexes a random-access file once: the tags, the cues, the
// attachments and the position of every cluster. It stops quietly at data it
// cannot follow, such as a cluster of unknown size, and keeps what it found.
func (f *file) walk(ctx context.Context, at io.ReaderAt, size int64, withTags bool) error {
	if f.walked {
		return nil
	}
	f.walked = true
	source := tagdata.WithReadContext(ctx, at)
	off := f.segBody
	for count := 0; off < f.segEnd; count++ {
		if count > maxWalk {
			f.walkPartial = true
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		id, body, end, unknown, err := readHeaderAt(at, off, f.segEnd)
		if err != nil && (id != idCluster || !errors.Is(err, errTruncated)) {
			if !errors.Is(err, io.EOF) && !errors.Is(err, errTruncated) && !errors.Is(err, errBadHeader) {
				return err
			}
			f.walkPartial = true
			return nil
		}
		switch id {
		case idCluster:
			ref := clusterRef{off: off, ts: -1}
			ref.ts = clusterTimestamp(at, body, min(end, size))
			f.clusters = append(f.clusters, ref)
			if unknown || err != nil {
				f.walkPartial = true
				return nil
			}
		case idCues:
			if end-body <= maxIndexElement {
				if b, err := readBodyAt(at, body, end); err == nil {
					_ = f.parseCues(b)
				}
			}
		case idTags:
			if withTags && end-body <= maxIndexElement {
				if b, err := readBodyAt(at, body, end); err == nil {
					_ = f.parseTagBody(b)
				}
			}
		case idAttachments:
			if withTags {
				f.parseAttachments(source, body, end)
			}
		default:
			if unknown {
				f.walkPartial = true
				return nil
			}
		}
		off = end
	}
	return nil
}

// clusterTimestamp reads the Timestamp element that starts a cluster body.
func clusterTimestamp(at io.ReaderAt, body, limit int64) int64 {
	var buf [16]byte
	n, _ := at.ReadAt(buf[:min(int64(len(buf)), limit-body)], body)
	if n < 3 {
		return -1
	}
	id, size, unknown, hlen, err := elementHeader(buf[:n])
	if err != nil || id != idTimestamp || unknown || size > 8 || int64(hlen)+size > int64(n) {
		return -1
	}
	v, err := uintValue(buf[hlen : int64(hlen)+size])
	if err != nil || v > math.MaxInt64 {
		return -1
	}
	return int64(v)
}

// parseAttachments adds the artwork of an Attachments element. Only the
// headers are read; the images stay in the input.
func (f *file) parseAttachments(source io.ReaderAt, body, end int64) {
	budget := &tagBudget{}
	count := 0
	for off := body; off < end; {
		id, ebody, eend, unknown, err := readHeaderAt(source, off, end)
		if err != nil || unknown {
			return
		}
		off = eend
		if id != idAttachedFile {
			continue
		}
		if count++; count > maxAttachments {
			return
		}
		a, ok := parseAttachedFile(source, ebody, eend, budget)
		if ok {
			f.artwork = append(f.artwork, a)
		}
	}
}

func parseAttachedFile(source io.ReaderAt, body, end int64, budget *tagBudget) (tag.Artwork, bool) {
	var name, mime, description string
	var dataOff, dataEnd int64
	for off := body; off < end; {
		id, fbody, fend, unknown, err := readHeaderAt(source, off, end)
		if err != nil || unknown {
			return tag.Artwork{}, false
		}
		off = fend
		switch id {
		case idFileName, idFileMediaType, idFileDescription:
			if budget.text += int(fend - fbody); budget.text > maxTagText {
				return tag.Artwork{}, false
			}
			b, err := readBodyAt(source, fbody, fend)
			if err != nil {
				return tag.Artwork{}, false
			}
			switch id {
			case idFileName:
				name = cleanText(b)
			case idFileMediaType:
				mime = cleanText(b)
			default:
				description = cleanText(b)
			}
		case idFileData:
			dataOff, dataEnd = fbody, fend
		}
	}
	if !strings.HasPrefix(strings.ToLower(mime), "image/") || dataEnd == dataOff {
		return tag.Artwork{}, false
	}
	var role tag.ArtworkRole
	base := path.Base(name)
	switch strings.TrimSuffix(base, path.Ext(base)) {
	case "cover", "small_cover", "cover_land", "small_cover_land":
		role = tag.ArtworkFront
	case "back", "small_back", "back_land", "small_back_land":
		role = tag.ArtworkBack
	}
	return tagdata.NewArtwork(source, dataOff, dataEnd-dataOff, mime, role, description), true
}
