package matroska

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

// track is a TrackEntry as the file states it.
type track struct {
	number, uid  uint64
	kind         uint64
	enabled      bool
	isDefault    bool
	codecID      string
	private      []byte
	delayNS      int64
	defaultDurNS int64
	rate         float64
	channels     int
	bitDepth     int
	encoded      bool // Compression or encryption: the packets are not the codec's.
	validAudio   bool
}

// cue is one CuePoint position for one track.
type cue struct {
	time  int64 // In timestamp scale units.
	track uint64
	pos   int64 // Offset of the cluster relative to the segment body.
}

// clusterRef locates a cluster for seeking.
type clusterRef struct {
	off int64
	ts  int64 // In timestamp scale units, or -1 when unreadable.
}

// file is what the elements before the first block say about a file.
type file struct {
	docType     string
	segBody     int64
	segEnd      int64 // Offset after the segment, or math.MaxInt64.
	scale       int64 // Nanoseconds per timestamp unit.
	title       string
	hasTitle    bool
	tracks      []*track
	cues        []cue
	groups      []tagGroup
	artwork     []tag.Artwork
	firstBlock  int64 // Offset of the first cluster, or -1.
	clusters    []clusterRef
	walked      bool
	walkPartial bool
}

// parseEBMLHeader reads the DocType of an EBML header element body.
func parseEBMLHeader(body []byte) (string, error) {
	var docType string
	err := children(body, func(id uint64, data []byte) error {
		if id == idDocType {
			if docType != "" || len(data) == 0 || len(data) > 32 {
				return errors.New("matroska: invalid DocType")
			}
			docType = strings.TrimRight(string(data), "\x00")
		}
		return nil
	})
	return docType, err
}

func supportedDocType(s string) bool { return s == "matroska" || s == "webm" }

// parseInfo reads the Info element: the timestamp scale and the title.
func (f *file) parseInfo(body []byte) error {
	f.scale = defaultTimestampScale
	return children(body, func(id uint64, data []byte) error {
		switch id {
		case idTimestampScale:
			v, err := uintValue(data)
			if err != nil {
				return err
			}
			if v == 0 || v > 1<<40 {
				return fmt.Errorf("matroska: timestamp scale %d out of range", v)
			}
			f.scale = int64(v)
		case idTitle:
			if len(data) <= maxTagText {
				f.title, f.hasTitle = cleanText(data), true
			}
		}
		return nil
	})
}

func cleanText(b []byte) string {
	return strings.ToValidUTF8(strings.TrimRight(string(b), "\x00"), "�")
}

// parseTracks appends the track entries of a Tracks element.
func (f *file) parseTracks(body []byte) error {
	budget := maxElements
	return children(body, func(id uint64, data []byte) error {
		if id != idTrackEntry {
			return nil
		}
		t, err := parseTrack(data, &budget)
		if err != nil {
			return err
		}
		if t.number == 0 {
			return errors.New("matroska: track number zero")
		}
		for _, old := range f.tracks {
			if old.number == t.number {
				return fmt.Errorf("matroska: duplicate track number %d", t.number)
			}
		}
		f.tracks = append(f.tracks, t)
		return nil
	})
}

func parseTrack(body []byte, budget *int) (*track, error) {
	t := &track{enabled: true, isDefault: true, rate: 8000, channels: 1, validAudio: true}
	err := children(body, func(id uint64, data []byte) error {
		if *budget--; *budget < 0 {
			return errLimit
		}
		switch id {
		case idTrackNumber, idTrackUID, idTrackType, idFlagEnabled, idFlagDefault, idCodecDelay, idDefaultDuration:
			v, err := uintValue(data)
			if err != nil {
				return err
			}
			switch id {
			case idTrackNumber:
				t.number = v
			case idTrackUID:
				t.uid = v
			case idTrackType:
				t.kind = v
			case idFlagEnabled:
				t.enabled = v != 0
			case idFlagDefault:
				t.isDefault = v != 0
			case idCodecDelay:
				if v > math.MaxInt64 {
					return errors.New("matroska: codec delay out of range")
				}
				t.delayNS = int64(v)
			case idDefaultDuration:
				if v > math.MaxInt64 {
					return errors.New("matroska: default duration out of range")
				}
				t.defaultDurNS = int64(v)
			}
		case idCodecID:
			t.codecID = strings.TrimRight(string(data), "\x00")
		case idCodecPrivate:
			if len(data) > maxHeaderElement {
				return errLimit
			}
			t.private = append([]byte(nil), data...)
		case idContentEncodings:
			t.encoded = true
		case idAudio:
			return t.parseAudio(data, budget)
		}
		return nil
	})
	return t, err
}

func (t *track) parseAudio(body []byte, budget *int) error {
	return children(body, func(id uint64, data []byte) error {
		if *budget--; *budget < 0 {
			return errLimit
		}
		switch id {
		case idSamplingFrequency:
			rate, err := floatValue(data)
			if err != nil || !(rate >= 1 && rate <= math.MaxInt32) || math.Trunc(rate) != rate {
				t.validAudio = false
				return nil
			}
			t.rate = rate
		case idChannels, idBitDepth:
			v, err := uintValue(data)
			if err != nil || v > math.MaxInt32 {
				t.validAudio = false
				return nil
			}
			if id == idChannels {
				t.channels = int(v)
			} else {
				t.bitDepth = int(v)
			}
		}
		return nil
	})
}

// parseCues appends the CuePoints of a Cues element.
func (f *file) parseCues(body []byte) error {
	return children(body, func(id uint64, data []byte) error {
		if id != idCuePoint {
			return nil
		}
		var time int64
		var positions [][]byte
		err := children(data, func(id uint64, data []byte) error {
			switch id {
			case idCueTime:
				v, err := uintValue(data)
				if err != nil {
					return err
				}
				time = int64(min(v, math.MaxInt64))
			case idCueTrackPositions:
				positions = append(positions, data)
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, p := range positions {
			c := cue{time: time, pos: -1}
			err := children(p, func(id uint64, data []byte) error {
				v, err := uintValue(data)
				if err != nil {
					return err
				}
				switch id {
				case idCueTrack:
					c.track = v
				case idCueClusterPosition:
					c.pos = int64(min(v, math.MaxInt64))
				}
				return nil
			})
			if err != nil {
				return err
			}
			if c.pos >= 0 {
				f.cues = append(f.cues, c)
			}
		}
		return nil
	})
}

// readHead reads the EBML header, the segment header and the elements before
// the first cluster. A forward-only input also parses the tags and cues it
// passes, because it cannot come back for them. It leaves the input at the
// first cluster.
func readHead(ctx context.Context, c *input, o media.DemuxOptions) (*file, error) {
	f := &file{scale: defaultTimestampScale, firstBlock: -1, segEnd: math.MaxInt64}
	hdr, err := c.peek(16)
	if err != nil {
		return nil, headError(err)
	}
	id, size, unknown, n, err := elementHeader(hdr)
	if err != nil {
		return nil, headError(err)
	}
	if id != idEBML || unknown || size > 4096 {
		return nil, fmt.Errorf("%w: not an EBML file", media.ErrUnsupported)
	}
	if err := c.discard(int64(n)); err != nil {
		return nil, headError(err)
	}
	body := make([]byte, size)
	if err := c.readFull(body); err != nil {
		return nil, headError(err)
	}
	if f.docType, err = parseEBMLHeader(body); err != nil {
		return nil, headError(err)
	}
	if !supportedDocType(f.docType) {
		return nil, fmt.Errorf("%w: EBML document type %q", media.ErrUnsupported, f.docType)
	}
	hdr, err = c.peek(16)
	if err != nil {
		return nil, headError(err)
	}
	id, size, unknown, n, err = elementHeader(hdr)
	if err != nil {
		return nil, headError(err)
	}
	if id != idSegment {
		return nil, fmt.Errorf("%w: no segment after the EBML header", media.ErrUnsupported)
	}
	if err := c.discard(int64(n)); err != nil {
		return nil, headError(err)
	}
	f.segBody = c.pos
	if !unknown {
		if size > math.MaxInt64-f.segBody {
			return nil, errBadHeader
		}
		f.segEnd = f.segBody + size
	}
	if c.random() {
		f.segEnd = min(f.segEnd, c.size)
	}

	parseInline := !c.random() && o.Metadata != media.MetadataNone
	for count := 0; ; count++ {
		if count > maxWalk {
			return nil, errLimit
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c.pos >= f.segEnd {
			break
		}
		hdr, err := c.peek(16)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		id, size, unknown, n, err := elementHeader(hdr)
		if err != nil {
			return nil, headError(err)
		}
		if id == idCluster {
			f.firstBlock = c.pos
			break
		}
		if unknown {
			return nil, fmt.Errorf("matroska: element %#x of unknown size outside a cluster", id)
		}
		wantBody := false
		switch id {
		case idInfo, idTracks:
			if size > maxHeaderElement {
				return nil, errLimit
			}
			wantBody = true
		case idTags, idCues:
			wantBody = parseInline && size <= maxIndexElement
		}
		if !wantBody {
			if err := c.skip(int64(n) + size); err != nil {
				return nil, headError(err)
			}
			continue
		}
		if err := c.discard(int64(n)); err != nil {
			return nil, headError(err)
		}
		body := make([]byte, size)
		if err := c.readFull(body); err != nil {
			return nil, headError(err)
		}
		switch id {
		case idInfo:
			err = f.parseInfo(body)
		case idTracks:
			err = f.parseTracks(body)
		case idTags:
			err = f.parseTagBody(body)
		case idCues:
			err = f.parseCues(body)
		}
		if err != nil && (id == idInfo || id == idTracks) {
			return nil, headError(err)
		}
	}
	if len(f.tracks) == 0 {
		return nil, fmt.Errorf("%w: no tracks before the first cluster", media.ErrUnsupported)
	}
	return f, nil
}

func headError(err error) error {
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return err
}
