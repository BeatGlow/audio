package matroska

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/tag"
)

const (
	timestampScale = time.Millisecond
	clusterTicks   = 1000
	clusterBytes   = 256 << 10

	// A block header and track/time/flags use up to 8 bytes. A padded
	// BlockGroup adds up to 18 bytes for its header, padding and reference.
	blockOverhead  = 26
	clusterTSBytes = 10
	// A cluster has a four-byte ID and size up to 3 bytes, including a
	// cluster containing a single maximum-size packet.
	clusterHeaderBytes = 7
)

// NewMuxer implements media.MuxContainer. It writes Matroska with clusters of up
// to a second. For an ALAC stream it writes the configuration the encoder
// reports when the stream starts, so the largest packet size in it stays
// unknown.
func (Container) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	return newMuxer(ctx, w, o, false)
}

// NewMuxer implements media.MuxContainer.
func (WebM) NewMuxer(ctx context.Context, w io.Writer, o media.MuxOptions) (media.Muxer, error) {
	return newMuxer(ctx, w, o, true)
}

func newMuxer(ctx context.Context, w io.Writer, o media.MuxOptions, webm bool) (media.Muxer, error) {
	if ctx == nil {
		return nil, audio.ErrNilContext
	}
	if w == nil {
		return nil, errors.New("matroska: missing output")
	}
	m := &muxer{ctx: ctx, out: w, opts: o, webm: webm}
	if seeker, ok := w.(io.WriteSeeker); ok {
		if pos, err := seeker.Seek(0, io.SeekCurrent); err == nil {
			if pos < 0 {
				return nil, media.ErrSeekRequired
			}
			m.seeker, m.origin = seeker, pos
		}
	}
	return m, nil
}

// muxTrack is a stream being written.
type muxTrack struct {
	spec   trackSpec
	rate   int // TimeBase.
	delay  time.Duration
	pcm    int // Bytes of a PCM frame, or zero.
	last   time.Duration
	number int
}

type muxer struct {
	ctx    context.Context
	out    io.Writer
	seeker io.WriteSeeker
	opts   media.MuxOptions
	webm   bool

	tracks          []*muxTrack
	started         bool
	origin, written int64
	segmentSize     int64
	durationOffset  int64
	cluster         []byte
	clusterTick     int64
	duration        time.Duration
	finished        bool
	err             error
}

// AddStream implements media.Muxer.
func (m *muxer) AddStream(s media.Stream) (int, error) {
	if m.started || m.finished {
		return 0, errors.New("matroska: streams must be added before the first packet")
	}
	if len(m.tracks) == maxTracks {
		return 0, fmt.Errorf("matroska: %w: more than %d tracks", media.ErrUnsupported, maxTracks)
	}
	if m.webm && s.Codec != "opus" && s.Codec != "vorbis" {
		return 0, fmt.Errorf("matroska: %w: WebM does not hold codec %q", media.ErrUnsupported, s.Codec)
	}
	spec, _, err := specFor(s)
	if err != nil {
		return 0, err
	}
	if err := validateSpec(spec, m.webm); err != nil {
		return 0, err
	}
	if s.TimeBase <= 0 || s.PreSkip < 0 {
		return 0, fmt.Errorf("matroska: %w: invalid stream timing", audio.ErrFormat)
	}
	t := &muxTrack{spec: spec, rate: s.TimeBase, number: len(m.tracks) + 1}
	if s.PreSkip != 0 {
		var ok bool
		if t.delay, ok = audio.TimeAtFrame(s.PreSkip, s.TimeBase); !ok {
			return 0, media.ErrFrameCount
		}
	}
	switch {
	case strings.HasPrefix(spec.id, "A_PCM/"):
		t.pcm = spec.channels * (spec.bitDepth / 8)
	}
	m.tracks = append(m.tracks, t)
	return len(m.tracks) - 1, nil
}

func validateSpec(t trackSpec, webm bool) error {
	if len(t.id) > 64 || t.rate < 1 || t.rate > math.MaxInt32 || t.channels < 1 || t.channels > 255 ||
		t.bitDepth < 0 || t.bitDepth > 64 || len(t.private) > maxHeaderElement {
		return fmt.Errorf("%w: invalid Matroska audio track", audio.ErrFormat)
	}
	switch {
	case strings.HasPrefix(t.id, "A_PCM/"):
		if len(t.private) != 0 {
			return fmt.Errorf("%w: Matroska PCM has no CodecPrivate", audio.ErrFormat)
		}
	case t.id == "A_OPUS":
		if len(t.private) < 19 || string(t.private[:8]) != "OpusHead" || t.channels != int(t.private[9]) {
			return fmt.Errorf("%w: invalid Matroska OpusHead", audio.ErrFormat)
		}
	case t.id == "A_VORBIS" || t.id == "A_FLAC" || strings.HasPrefix(t.id, "A_AAC"):
		if len(t.private) == 0 {
			return fmt.Errorf("%w: %s requires CodecPrivate", audio.ErrFormat, t.id)
		}
	}
	return nil
}

// pcmBlockSamples is the most samples, over all channels, that a block of PCM
// holds. Longer packets are written as several blocks, so a player that seeks
// by block lands within a fraction of a second.
const pcmBlockSamples = 8192

// WritePacket implements media.Muxer.
func (m *muxer) WritePacket(p media.Packet) error {
	if p.Stream >= 0 && p.Stream < len(m.tracks) {
		if t := m.tracks[p.Stream]; t.pcm != 0 && p.TrimStart == 0 && p.TrimEnd == 0 && p.PTS != media.NoTime && len(p.Data)%t.pcm == 0 {
			step := max(1, pcmBlockSamples/t.spec.channels)
			if frames := len(p.Data) / t.pcm; frames > step {
				for off := 0; off < frames; off += step {
					n := min(step, frames-off)
					q := p
					q.Data = p.Data[off*t.pcm : (off+n)*t.pcm]
					q.PTS, q.Duration = p.PTS+int64(off), int64(n)
					if err := m.writePacket(q); err != nil {
						return err
					}
				}
				return nil
			}
		}
	}
	return m.writePacket(p)
}

func (m *muxer) writePacket(p media.Packet) error {
	if m.err != nil {
		return m.err
	}
	if m.finished {
		return io.ErrClosedPipe
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if p.Stream < 0 || p.Stream >= len(m.tracks) {
		return fmt.Errorf("matroska: no stream %d", p.Stream)
	}
	t := m.tracks[p.Stream]
	if len(p.Data) == 0 || len(p.Data) > maxPacket {
		return fmt.Errorf("%w: invalid Matroska packet size %d", audio.ErrFormat, len(p.Data))
	}
	if t.pcm != 0 && len(p.Data)%t.pcm != 0 {
		return fmt.Errorf("%w: Matroska PCM packet contains a partial sample frame", audio.ErrFormat)
	}
	if p.PTS == media.NoTime || p.PTS < 0 {
		return fmt.Errorf("%w: invalid Matroska packet timing", audio.ErrFormat)
	}
	start, ok := audio.TimeAtFrame(p.PTS, t.rate)
	length := max(p.Duration, 0)
	end, ok2 := audio.TimeAtFrame(p.PTS+length, t.rate)
	if !ok || !ok2 || p.Duration != media.NoTime && p.Duration < 0 || p.TrimStart < 0 || p.TrimEnd < 0 ||
		p.TrimStart > length || p.TrimEnd > length || p.TrimStart != 0 && p.TrimEnd != 0 {
		return fmt.Errorf("%w: invalid Matroska packet timing", audio.ErrFormat)
	}
	// Padding is the difference of two rounded times, so that trimmed packets
	// add up to the timeline.
	var padding time.Duration
	switch {
	case p.TrimEnd != 0:
		presentedEnd, _ := audio.TimeAtFrame(p.PTS+length-p.TrimEnd, t.rate)
		padding = end - presentedEnd
	case p.TrimStart != 0:
		presentedStart, _ := audio.TimeAtFrame(p.PTS+p.TrimStart, t.rate)
		padding = -(presentedStart - start)
	}
	if start < t.last {
		return fmt.Errorf("%w: invalid Matroska packet timing", audio.ErrFormat)
	}
	if !m.started {
		if err := m.writeHeader(); err != nil {
			return err
		}
	}
	tick := int64(start / timestampScale)
	if start%timestampScale >= timestampScale/2 {
		tick++
	}
	if len(m.cluster) != 0 && (tick-m.clusterTick > clusterTicks || tick-m.clusterTick < math.MinInt16 ||
		len(m.cluster)+len(p.Data) > clusterBytes+clusterHeaderBytes) {
		if err := m.flushCluster(); err != nil {
			return err
		}
	}
	m.reserveCluster(len(p.Data))
	if len(m.cluster) == 0 {
		m.startCluster(tick)
	}
	rel := uint16(tick - m.clusterTick)
	header := [4]byte{byte(0x80 | t.number), byte(rel >> 8), byte(rel), 0}
	if padding == 0 {
		if p.Sync {
			header[3] = 0x80 // A block in a group has no flags.
		}
		m.cluster = appendBlock(m.cluster, idSimpleBlock, header[:], p.Data)
	} else {
		var raw [8]byte
		binary.BigEndian.PutUint64(raw[:], uint64(padding))
		fields := writeElement(nil, idDiscardPadding, raw[:])
		if !p.Sync {
			// RFC 9559 permits a self-reference when the dependencies are unknown.
			fields = writeElement(fields, idReferenceBlock, []byte{0})
		}
		blockSize := len(header) + len(p.Data)
		groupSize := 1 + sizeWidth(uint64(blockSize)) + blockSize + len(fields)
		m.cluster = writeHeader(m.cluster, idBlockGroup, groupSize)
		m.cluster = appendBlock(m.cluster, idBlock, header[:], p.Data)
		m.cluster = append(m.cluster, fields...)
	}
	t.last = start
	m.duration = max(m.duration, end-max(0, padding)-t.delay)
	return nil
}

// Finish implements media.Muxer. The final streams carry nothing the file
// needs beyond what the packets said.
func (m *muxer) Finish(_ []media.Stream) error {
	if m.err != nil || m.finished {
		return m.err
	}
	if len(m.tracks) == 0 {
		return errors.New("matroska: no streams")
	}
	if err := m.ctx.Err(); err != nil {
		return err
	}
	m.finished = true
	if !m.started {
		if err := m.writeHeader(); err != nil {
			return err
		}
	}
	if m.cluster == nil {
		m.startCluster(0)
	}
	if err := m.flushCluster(); err != nil || m.seeker == nil {
		return err
	}
	end := m.origin + m.written
	size := m.written - m.segmentSize - 8
	if size >= (1<<56)-1 {
		m.err = errors.New("matroska: segment exceeds the EBML size limit")
		return m.err
	}
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], 1<<56|uint64(size))
	err := m.patch(m.segmentSize, raw[:])
	if err == nil {
		binary.BigEndian.PutUint64(raw[:], math.Float64bits(float64(m.duration)/float64(timestampScale)))
		err = m.patch(m.durationOffset, raw[:])
	}
	m.err = errors.Join(err, m.seek(end))
	return m.err
}

// Abort implements media.Muxer.
func (m *muxer) Abort() error {
	m.finished = true
	return nil
}

func (m *muxer) writeHeader() error {
	m.started = true
	docType := "matroska"
	if m.webm {
		docType = "webm"
	}
	metadata, err := m.tags()
	if err != nil {
		return err
	}
	var fields [64]byte
	ebmlFields := writeUint(fields[:0], idEBMLVersion, 1)
	ebmlFields = writeUint(ebmlFields, idEBMLReadVersion, 1)
	ebmlFields = writeUint(ebmlFields, idEBMLMaxIDLength, 4)
	ebmlFields = writeUint(ebmlFields, idEBMLMaxSizeLength, 8)
	ebmlFields = writeElement(ebmlFields, idDocType, []byte(docType))
	ebmlFields = writeUint(ebmlFields, idDocTypeVersion, 4)
	ebmlFields = writeUint(ebmlFields, idDocTypeReadVersion, 2)
	head := writeElement(make([]byte, 0, 256+len(metadata)), idEBML, ebmlFields)
	head = binary.BigEndian.AppendUint32(head, idSegment)
	m.segmentSize = int64(len(head))
	head = binary.BigEndian.AppendUint64(head, (1<<57)-1) // Eight-byte unknown size.

	info := writeUint(fields[:0], idTimestampScale, uint64(timestampScale))
	info = writeElement(info, idMuxingApp, []byte("BeatGlow Audio"))
	info = writeElement(info, idWritingApp, []byte("BeatGlow Audio"))
	if m.seeker != nil {
		// Duration is the last child of Info, with a fixed-width float body.
		info = writeFloat(info, idDuration, 0)
	}
	head = writeElement(head, idInfo, info)
	if m.seeker != nil {
		m.durationOffset = int64(len(head) - 8)
	}
	var entries []byte
	for i, t := range m.tracks {
		entries = appendTrack(entries, t, i > 0)
	}
	head = writeHeader(head, idTracks, len(entries))
	head = append(head, entries...)
	head = append(head, metadata...)
	if len(head) > maxHeaderElement-12 {
		return errLimit
	}
	return m.write(head)
}

func appendTrack(dst []byte, t *muxTrack, notDefault bool) []byte {
	spec := t.spec
	var entryFields [128]byte
	e := writeUint(entryFields[:0], idTrackNumber, uint64(t.number))
	e = writeUint(e, idTrackUID, uint64(t.number))
	e = writeUint(e, idTrackType, trackTypeAudio)
	e = writeUint(e, idFlagLacing, 0)
	if notDefault {
		e = writeUint(e, idFlagDefault, 0)
	}
	e = writeElement(e, idCodecID, []byte(spec.id))
	if len(spec.private) != 0 {
		e = writeElement(e, idCodecPrivate, spec.private)
	}
	if t.delay != 0 || spec.id == "A_OPUS" {
		e = writeUint(e, idCodecDelay, uint64(t.delay))
	}
	if spec.seekPreRoll != 0 {
		e = writeUint(e, idSeekPreRoll, uint64(spec.seekPreRoll))
	}
	var audioFields [32]byte
	params := writeFloat(audioFields[:0], idSamplingFrequency, float64(spec.rate))
	params = writeUint(params, idChannels, uint64(spec.channels))
	if spec.bitDepth != 0 {
		params = writeUint(params, idBitDepth, uint64(spec.bitDepth))
	}
	e = writeElement(e, idAudio, params)
	return writeElement(dst, idTrackEntry, e)
}

// Metadata fields the muxer writes.
// level is the TargetTypeValue the tag is written at, zero meaning the track.
// COMPOSER, CONDUCTOR, LEAD_PERFORMER, LABEL, CATALOG_NUMBER, COMMENT, BPM
// and INITIAL_KEY are official names of the Matroska tagging specification.
// It has no names for the compilation flag, the original date, the
// MusicBrainz IDs and the disc subtitle: they take the Vorbis names of the
// MusicBrainz Picard tag mapping table, and the disc subtitle SUBTITLE at the
// disc level. Release level data goes to the album target (50), as the
// specification's inheritance rule lets it apply to every track.
var tagNames = []struct {
	key   tag.Key
	name  string
	level uint64
}{
	{tag.Title, "TITLE", 0}, {tag.Artists, "ARTIST", 0},
	{tag.Album, "ALBUM", 0}, {tag.AlbumArtists, "ALBUMARTIST", 0},
	{tag.Genres, "GENRE", 0}, {tag.Date, "DATE_RELEASED", 0},
	{tag.TrackNumber, "TRACKNUMBER", 0}, {tag.DiscNumber, "DISCNUMBER", 0},

	{tag.Composers, "COMPOSER", 0}, {tag.Performers, "LEAD_PERFORMER", 0},
	{tag.Conductors, "CONDUCTOR", 0}, {tag.Comment, "COMMENT", 0},
	{tag.BPM, "BPM", 0}, {tag.InitialKey, "INITIAL_KEY", 0},
	{tag.MusicBrainzTrackID, "MUSICBRAINZ_RELEASETRACKID", 0},
	{tag.MusicBrainzRecordingID, "MUSICBRAINZ_TRACKID", 0},
	{tag.MusicBrainzArtistIDs, "MUSICBRAINZ_ARTISTID", 0},

	{tag.DiscSubtitle, "SUBTITLE", targetDisc},

	{tag.Labels, "LABEL", targetAlbum}, {tag.CatalogNumbers, "CATALOG_NUMBER", targetAlbum},
	{tag.Compilation, "COMPILATION", targetAlbum}, {tag.OriginalDate, "ORIGINALDATE", targetAlbum},
	{tag.MusicBrainzReleaseID, "MUSICBRAINZ_ALBUMID", targetAlbum},
	{tag.MusicBrainzReleaseGroupID, "MUSICBRAINZ_RELEASEGROUPID", targetAlbum},
	{tag.MusicBrainzAlbumArtistIDs, "MUSICBRAINZ_ALBUMARTISTID", targetAlbum},
}

// sortTags are the sort forms, written as a SORT_WITH child of the tag they
// sort. The specification's example nests it under ARTIST; ALBUMARTIST is
// not an official name either, so the sort form of the album artist hangs off
// the ALBUMARTIST tag the muxer already writes.
var sortTags = []struct {
	parent, sort tag.Key
	name         string
}{
	{tag.Title, tag.SortTitle, "TITLE"},
	{tag.Artists, tag.SortArtist, "ARTIST"},
	{tag.AlbumArtists, tag.SortAlbumArtist, "ALBUMARTIST"},
}

func simpleTag(name, value string, hasValue bool, children ...[]byte) []byte {
	e := writeElement(nil, idTagName, []byte(name))
	if hasValue {
		e = writeElement(e, idTagString, []byte(value))
	}
	for _, c := range children {
		e = append(e, c...)
	}
	return writeElement(nil, idSimpleTag, e)
}

// tags builds the Tags element. One track holds the tags as its own. With
// several tracks they apply to all of them.
func (m *muxer) tags() ([]byte, error) {
	metadata, strict := m.opts.Metadata, m.opts.Strict
	if strict {
		if len(metadata.Artwork()) != 0 {
			return nil, fmt.Errorf("%w: Matroska artwork", media.ErrUnsupportedOption)
		}
		if metadata.First(tag.TrackCount) != "" {
			return nil, fmt.Errorf("%w: Matroska metadata key TrackCount", media.ErrUnsupportedOption)
		}
		if metadata.First(tag.DiscCount) != "" {
			return nil, fmt.Errorf("%w: Matroska metadata key DiscCount", media.ErrUnsupportedOption)
		}
		for _, field := range metadata.SourceTags() {
			supported := false
			for _, name := range tagNames {
				supported = supported || field.Key == name.key
			}
			for _, sort := range sortTags {
				supported = supported || field.Key == sort.sort
			}
			supported = supported || tagdata.IsReplayGainKey(field.Key)
			if supported {
				continue
			}
			values := field.Values
			if field.Key != tag.Unknown {
				values = metadata.Values(field.Key)
			}
			for _, value := range values {
				if value != "" {
					return nil, fmt.Errorf("%w: Matroska metadata field %q in namespace %q",
						media.ErrUnsupportedOption, field.Name, field.Namespace)
				}
			}
		}
	}
	var data, discData, albumData []byte
	total := 0
	valid := func(name, value string) (bool, error) {
		if !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			if strict {
				return false, fmt.Errorf("%w: invalid Matroska tag %s", media.ErrUnsupportedOption, name)
			}
			return false, nil
		}
		if total += len(value); total > maxTagText {
			return false, errLimit
		}
		return true, nil
	}
	for _, field := range tagNames {
		dst := &data
		switch field.level {
		case targetDisc:
			dst = &discData
		case targetAlbum:
			dst = &albumData
		}
		for i, value := range metadata.Values(field.key) {
			ok, err := valid(field.name, value)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			var children [][]byte
			for _, sort := range sortTags {
				if sort.parent == field.key && i == 0 {
					if v := metadata.First(sort.sort); v != "" {
						if ok, err := valid("SORT_WITH", v); err != nil {
							return nil, err
						} else if ok {
							children = append(children, simpleTag("SORT_WITH", v, true))
						}
					}
				}
			}
			*dst = append(*dst, simpleTag(field.name, value, true, children...)...)
		}
	}
	for _, sort := range sortTags {
		// A sort form without the tag it sorts still needs its parent.
		if len(metadata.Values(sort.parent)) != 0 || metadata.First(sort.sort) == "" {
			continue
		}
		v := metadata.First(sort.sort)
		if ok, err := valid("SORT_WITH", v); err != nil {
			return nil, err
		} else if ok {
			data = append(data, simpleTag(sort.name, "", false, simpleTag("SORT_WITH", v, true))...)
		}
	}
	gain := metadata.ReplayGain()
	data = appendGainTags(data, gain.Track)
	albumData = appendGainTags(albumData, gain.Album)
	if len(data) == 0 && len(discData) == 0 && len(albumData) == 0 {
		return nil, nil
	}
	uid := uint64(1)
	if len(m.tracks) > 1 {
		uid = 0
	}
	var entries []byte
	if len(data) != 0 {
		target := writeUint(nil, idTargetTypeValue, targetTrack)
		target = writeUint(target, idTagTrackUID, uid)
		entries = writeMaster(idTag, writeElement(nil, idTargets, target), data)
	}
	if len(discData) != 0 {
		target := writeUint(nil, idTargetTypeValue, targetDisc)
		entries = append(entries, writeMaster(idTag, writeElement(nil, idTargets, target), discData)...)
	}
	if len(albumData) != 0 {
		// Album gain and release data apply to the whole file, at the ALBUM target level.
		target := writeUint(nil, idTargetTypeValue, targetAlbum)
		entries = append(entries, writeMaster(idTag, writeElement(nil, idTargets, target), albumData)...)
	}
	return writeElement(nil, idTags, entries), nil
}

// appendGainTags adds REPLAYGAIN_GAIN and REPLAYGAIN_PEAK simple tags. The
// target level of the enclosing Tag says whether they describe a track or
// the album.
func appendGainTags(dst []byte, g tag.Gain) []byte {
	add := func(name, value string) {
		simple := writeElement(nil, idTagName, []byte(name))
		simple = writeElement(simple, idTagString, []byte(value))
		dst = writeElement(dst, idSimpleTag, simple)
	}
	for _, f := range tagdata.ReplayGainFields(tag.ReplayGain{Track: g}) {
		if strings.HasSuffix(f.Name, "_GAIN") {
			add("REPLAYGAIN_GAIN", f.Value)
		} else {
			add("REPLAYGAIN_PEAK", f.Value)
		}
	}
	return dst
}

// Reserve an entire packet at once. Large appends otherwise copy the cluster
// in the slice growth path several times before the first flush.
func (m *muxer) reserveCluster(payload int) {
	needed := len(m.cluster) + payload + blockOverhead
	if len(m.cluster) == 0 {
		needed += clusterHeaderBytes + clusterTSBytes
	}
	if needed <= cap(m.cluster) {
		return
	}
	capacity := min(max(1024, 2*cap(m.cluster)), clusterHeaderBytes+clusterBytes+blockOverhead)
	m.cluster = append(make([]byte, 0, max(needed, capacity)), m.cluster...)
}

func (m *muxer) startCluster(tick int64) {
	if m.cluster == nil {
		m.cluster = make([]byte, 0, clusterHeaderBytes+clusterTSBytes)
	}
	m.clusterTick = tick
	m.cluster = writeUint(m.cluster[:clusterHeaderBytes], idTimestamp, uint64(tick))
}

func (m *muxer) flushCluster() error {
	if len(m.cluster) == 0 {
		return nil
	}
	// Fill the reserved header immediately before the body, so one Write
	// emits the entire cluster with the same minimal EBML size width.
	bodyLen := len(m.cluster) - clusterHeaderBytes
	start := clusterHeaderBytes - (4 + sizeWidth(uint64(bodyLen)))
	writeHeader(m.cluster[start:start], idCluster, bodyLen)
	err := m.write(m.cluster[start:])
	m.cluster = m.cluster[:0]
	return err
}

func (m *muxer) write(data []byte) error {
	if int64(len(data)) > math.MaxInt64-m.origin-m.written {
		m.err = errors.New("matroska: output offset overflow")
		return m.err
	}
	m.err = writeAll(m.out, data)
	if m.err == nil {
		m.written += int64(len(data))
	}
	return m.err
}

func (m *muxer) patch(offset int64, data []byte) error {
	if err := m.seek(m.origin + offset); err != nil {
		return err
	}
	return writeAll(m.out, data)
}

func (m *muxer) seek(offset int64) error {
	pos, err := m.seeker.Seek(offset, io.SeekStart)
	if err == nil && pos != offset {
		return fmt.Errorf("matroska: seek to %d reached %d", offset, pos)
	}
	return err
}

func writeAll(w io.Writer, data []byte) error {
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// Block IDs occupy one byte and packet size limits cap the size VINT at three.
func appendBlock(dst []byte, id byte, header, packet []byte) []byte {
	size := len(header) + len(packet)
	switch {
	case size < 0x7f:
		dst = append(dst, id, byte(0x80|size))
	case size < 0x3fff:
		dst = append(dst, id, byte(0x40|size>>8), byte(size))
	default:
		dst = append(dst, id, byte(0x20|size>>16), byte(size>>8), byte(size))
	}
	dst = append(dst, header...)
	return append(dst, packet...)
}

func writeMaster(id uint32, children ...[]byte) []byte {
	size := 0
	for _, el := range children {
		size += len(el)
	}
	dst := writeHeader(make([]byte, 0, size+12), id, size)
	for _, el := range children {
		dst = append(dst, el...)
	}
	return dst
}

func writeUint(dst []byte, id uint32, value uint64) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint64(raw[:], value)
	width := max(1, (bits.Len64(value)+7)/8)
	return writeElement(dst, id, raw[len(raw)-width:])
}

func writeFloat(dst []byte, id uint32, value float64) []byte {
	dst = writeHeader(dst, id, 8)
	return binary.BigEndian.AppendUint64(dst, math.Float64bits(value))
}

func writeElement(dst []byte, id uint32, payload []byte) []byte {
	return append(writeHeader(dst, id, len(payload)), payload...)
}

func writeHeader(dst []byte, id uint32, size int) []byte {
	var raw [8]byte
	binary.BigEndian.PutUint32(raw[:4], id)
	idWidth := (bits.Len32(id) + 7) / 8
	dst = append(dst, raw[4-idWidth:4]...)
	width := sizeWidth(uint64(size))
	binary.BigEndian.PutUint64(raw[:], 1<<(7*width)|uint64(size))
	return append(dst, raw[8-width:]...)
}

func sizeWidth(size uint64) int {
	return (bits.Len64(size+1) + 6) / 7
}
