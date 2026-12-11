package m4a

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/BeatGlow/audio/internal/m4a/box"
	"github.com/BeatGlow/audio/internal/mpeg4audio"
	"github.com/BeatGlow/audio/media"
)

// Info describes the selected MP4 audio track.
type Info struct {
	// SampleRate is the PCM sample rate in Hz. Opus uses 48 kHz. MPEG-4
	// Audio uses the ASC rate when present, or the sample entry's rate.
	SampleRate int

	// Channels is the decoded channel count.
	Channels int

	// ASC is the MPEG-4 AudioSpecificConfig. Info returns a copy.
	ASC []byte

	// OpusHead is the identification header derived from dOps. Info returns a copy.
	OpusHead []byte

	// HasEditList reports whether the track declares presentation edits.
	HasEditList bool

	// FrameCount is the number of access units (MP4 "samples") in the track.
	FrameCount int

	// EncoderDelay is the media tick presented first: the media_time of the first
	// non-empty edit in the edit list, or 0 if no edit applies. Leading
	// empty edits (media_time -1) do not zero it; they are StartOffset. It is the
	// number of leading decoded samples per channel to skip when the media
	// timescale equals the sample rate.
	EncoderDelay int64

	// Duration is the presented media length from the edit list window, excluding
	// any leading empty edit. Without an edit list it is the media length less
	// EncoderDelay, and a fragmented stream's
	// open-ended edit runs to the end of its fragments. Skipping EncoderDelay and
	// keeping Duration's worth of samples yields the presented audio, and
	// SeekTime accepts the times in [0, Duration), except that a time within half
	// a media tick of Duration rounds to the end and is refused. When SeekTime
	// reports ErrUnsupported for the edit list itself (several non-empty edits, a
	// trailing empty edit, a non-unit media rate, no non-empty edit, a media_time
	// below -1), Duration is the sum of the presented edits and that skip-and-keep
	// recipe does not reproduce the presentation.
	Duration time.Duration

	// StartOffset is the presentation time of the first presented sample: the
	// summed leading empty edits of the edit list. It is 0 for most files.
	StartOffset time.Duration

	// Brand is the ftyp major brand.
	Brand string

	// Codec is the type of the track's sample entry, such as "mp4a", "alac" or
	// "Opus".
	Codec string

	// Config is the codec configuration the sample entry holds: the
	// AudioSpecificConfig of mp4a, the dOps body of Opus, the 24-byte
	// ALACSpecificConfig of alac, the dfLa body of fLaC, the ddts body of a DTS
	// entry, or the dac3 or dec3 body. It is nil when the
	// entry has none or the reader selected the track by codec. Info returns a
	// copy.
	Config []byte

	// ObjectType is the objectTypeIndication of the esds box of an mp4a entry,
	// or zero. 0x40 is MPEG-4 Audio, and 0xA9 to 0xAC are DTS.
	ObjectType byte

	TrackID     uint32 // tkhd track_ID.
	Enabled     bool   // tkhd track_enabled flag.
	TrackOffset int64  // File offset of the trak box.
	Timescale   uint32 // mdhd timescale, the unit of the tick fields below.

	// Fields of the sample entry, as stored.
	SampleSize    int
	EntryChannels int
	EntryRate     int

	// MediaTicks is the track length, the sum of the sample durations.
	// StartTicks is the media tick presented first, PresentedTicks the length
	// presented, both after the edit list. They are exact, where Duration and
	// EncoderDelay round to time and to a sample rate.
	MediaTicks      uint64
	MovieTimescale  uint32 // Unit of SegmentDuration.
	SegmentDuration uint64 // Length of the presenting edit, 0 if none or open ended.
	StartTicks      uint64
	PresentedTicks  uint64

	// PresentationErr is non-nil when the edit list is not a single window at
	// normal speed after leading empty edits, or the track has no timing. The
	// presented fields then describe the sum of the edits.
	PresentationErr error
}

// Reader demuxes a progressive or fragmented MP4/M4A audio track into its access units,
// handling both a plain file (ftyp/moov/mdat) and a fragmented (CMAF) stream (an
// init segment followed by moof/mdat media segments). NewReader parses the moov
// metadata up front, and for a fragmented stream also lays out the samples the
// movie fragments carry; ReadFrameInto then returns each access unit in order from
// its computed (offset, size). Frames are read through a read-ahead window of up
// to 64 KiB, so a forward read seeks and reads once per window rather than once
// per access unit (a frame larger than half the window is read on its own), and
// the stream's bytes must not change after NewReader. NewReader itself reads box
// headers and small box bodies through a smaller window (openWindowSize) that it
// drops on return. The reader is not safe for concurrent use, and its frame methods share the same cursor.
type Reader struct {
	r         io.ReadSeeker
	streamLen int64
	info      Info
	codec     box.FourCC
	sel       selector
	tracks    []TrackInfo

	// Composition offsets from ctts or the fragments' trun boxes, in run-length
	// form. Nil when every offset is zero.
	ctts []cttsRun

	// Cursors over the timing runs for NextTiming.
	tc, cc timeCursor

	// maxBoxBuffer caps how many bytes a single box body may be allocated and read
	// into, guarding against a sparse or truncated file that declares a huge body.
	// 0 or less disables the cap. Set from NewReader options; consulted by
	// readSection and buildFragmentGeometry.
	maxBoxBuffer int64
	maxSamples   int64

	// Sample geometry. Exactly one of sizes (per-sample) or constSize (constant
	// size, sizes nil) describes the access-unit lengths. samplesPerChunk and
	// chunkOffsets are indexed by chunk; both are bounded by the chunk-offset
	// table length.
	sizes           []uint32
	constSize       uint32
	sampleCount     int
	samplesPerChunk []int64
	chunkOffsets    []int64

	// Running cursor for access-unit reads, advanced one access unit
	// at a time so sequential reads are O(N) overall rather than O(N^2).
	nextSample    int
	curChunk      int
	sampleInChunk int64
	curOffset     int64

	// Frame read-ahead window (see window), allocated on the first frame read
	// (tests preset a smaller one).
	win window

	// Sample timing for SeekTime, built at open by setPresentation. timeRuns is
	// run-length (one 8-byte run per stretch of equal durations, never a per-sample
	// array), timescale is the media timescale and window the presented window the
	// edit list resolves to, which also feeds Info.
	timeRuns  []box.SttsRun
	timescale uint32
	window    presentation
}

// Box and brand codes the reader matches while walking the tree.
var (
	fourccMoov = box.NewFourCC("moov")
	fourccTrak = box.NewFourCC("trak")
	fourccTkhd = box.NewFourCC("tkhd")
	fourccMvhd = box.NewFourCC("mvhd")
	fourccMvex = box.NewFourCC("mvex")
	fourccEdts = box.NewFourCC("edts")
	fourccElst = box.NewFourCC("elst")
	fourccMdia = box.NewFourCC("mdia")
	fourccMdhd = box.NewFourCC("mdhd")
	fourccHdlr = box.NewFourCC("hdlr")
	fourccMinf = box.NewFourCC("minf")
	fourccStbl = box.NewFourCC("stbl")
	fourccStsd = box.NewFourCC("stsd")
	fourccStts = box.NewFourCC("stts")
	fourccStsc = box.NewFourCC("stsc")
	fourccStsz = box.NewFourCC("stsz")
	fourccStz2 = box.NewFourCC("stz2")
	fourccStco = box.NewFourCC("stco")
	fourccCo64 = box.NewFourCC("co64")
	fourccEsds = box.NewFourCC("esds")
	fourccCtts = box.NewFourCC("ctts")
	fourccAlac = box.NewFourCC("alac")
	fourccWave = box.NewFourCC("wave")
	fourccDac3 = box.NewFourCC("dac3")
	fourccDec3 = box.NewFourCC("dec3")
	fourccAc3  = box.NewFourCC("ac-3")
	fourccFlac = box.NewFourCC("fLaC")
	fourccDfLa = box.NewFourCC("dfLa")
	fourccDtsc = box.NewFourCC("dtsc")
	fourccDtsh = box.NewFourCC("dtsh")
	fourccDtsl = box.NewFourCC("dtsl")
	fourccDtse = box.NewFourCC("dtse")
	fourccDdts = box.NewFourCC("ddts")
	fourccEc3  = box.NewFourCC("ec-3")

	fourccMp4a = box.NewFourCC("mp4a")
	fourccOpus = box.NewFourCC("Opus")
	fourccDOps = box.NewFourCC("dOps")
	fourccSoun = box.NewFourCC("soun")

	fourccFtyp = box.NewFourCC("ftyp")
	fourccMoof = box.NewFourCC("moof")
)

// DefaultMaxBoxBuffer is the default ceiling, in bytes, on how much a single box
// body (moov, ftyp, or a fragment's moof) the reader will allocate and read for
// untrusted input. It bounds the memory a crafted file can drive the reader to
// allocate up front: every box length is already bounded by the stream length,
// but a sparse file can report a large stream length while backing almost none of
// it, so a body declared at several gigabytes would otherwise allocate that much
// before the (sparse, zero-filled) read succeeds. 256 MiB clears any realistic
// container by a wide margin (even a full day of AAC keeps its moov to a few tens
// of megabytes) while keeping a hostile allocation bounded. Override it per reader
// with WithMaxBoxBuffer, including WithMaxBoxBuffer(0) to lift the cap entirely.
const DefaultMaxBoxBuffer = 256 << 20

const (
	defaultMaxSamples = 1 << 20
	maxTopLevelBoxes  = 65_536
)

// frameWindowSize is the size, in bytes, of the read-ahead window frames are
// read through. Reading one access unit at a time cost a Seek and a Read per
// unit, two syscalls each on an *os.File: about 2830 for an 846 KiB AAC clip,
// measured at 8 to 20 ms per cold decode on a Raspberry Pi 5 SD card (issue
// #80). With 64 KiB the same clip takes about 14 refills, the window holds
// several access units, and the cost per Reader stays bounded. A network source
// pays up to 64 KiB of transfer for the first read after a jump, or one frame
// when it is larger than half the window. The size is a constant, capped only by
// the stream length, never by a claim in the file. NewReader's own reads use the
// smaller openWindowSize.
const frameWindowSize = 64 << 10

// readerConfig holds the resolved NewReader options.
type readerConfig struct {
	codec        box.FourCC
	any          bool // Select by audio track index, whatever the codec.
	audioTrack   int
	maxBoxBuffer int64
	maxSamples   int64

	// openWindow is the size of NewReader's open-time window: openWindowSize unless
	// a test overrides it.
	openWindow int
}

// ReaderOption configures a Reader at construction. Pass options to NewReader.
type ReaderOption func(*readerConfig)

// WithMaxBoxBuffer sets the ceiling, in bytes, on how large a single box body may
// be before NewReader refuses it with a wrapped ErrBoxTooLarge. It applies
// uniformly to the moov and ftyp bodies and to each fragment's moof body. A value
// of 0 or less disables the cap, restoring the pre-limit behavior of allocating
// whatever length a box declares (still bounded by the stream length and, on a
// 32-bit build, by the addressable-slice ceiling). The default is
// DefaultMaxBoxBuffer.
func WithMaxBoxBuffer(n int64) ReaderOption {
	return func(c *readerConfig) {
		c.maxBoxBuffer = n
	}
}

// WithMaxSamples lowers the maximum number of access units indexed by the reader.
func WithMaxSamples(n int64) ReaderOption {
	return func(c *readerConfig) {
		if n > 0 {
			c.maxSamples = min(n, c.maxSamples)
		}
	}
}

// WithAudioTrack selects the audio track at index, counting the "soun" tracks
// in file order, whatever its codec. The reader then keeps the sample entry's
// type and configuration box in Info and does not check the configuration, so
// a codec the caller does not know can still be demuxed. Tracks lists the
// audio tracks.
func WithAudioTrack(index int) ReaderOption {
	return func(c *readerConfig) { c.any, c.audioTrack = true, index }
}

// NewReader reads and parses the moov metadata from r and returns a Reader
// positioned at the first access unit. It locates moov whether it precedes or
// follows mdat, selects the first "soun" track carrying the requested sample entry
// (mp4a by default), and builds the sample geometry from the
// stsc/stsz/stco tables. When r is a fragmented (CMAF) stream (moof boxes present),
// it instead reads the init segment's sample entry and lays out the samples the
// movie fragments carry. It returns a wrapped ErrCorrupt for malformed input and a
// wrapped ErrUnsupported for well-formed input outside scope (no supported audio
// track, an unsupported codec, or an AAC object type that is not MPEG-4 Audio).
// A failure of the underlying reader is returned wrapped with its cause, and a
// stream that ends before the length its Seek from the end reported (a file cut
// short after that Seek) is a wrapped io.ErrUnexpectedEOF, not io.EOF.
//
// Options tune the reader; WithMaxBoxBuffer sets how large a single box body may
// be before NewReader refuses it with a wrapped ErrBoxTooLarge, guarding against a
// sparse or truncated file that declares a body it does not physically back.
func NewReader(r io.ReadSeeker, opts ...ReaderOption) (*Reader, error) {
	if r == nil {
		return nil, errors.New("go-m4a: nil reader")
	}
	cfg := readerConfig{
		codec:        fourccMp4a,
		maxBoxBuffer: DefaultMaxBoxBuffer,
		maxSamples:   defaultMaxSamples,
		openWindow:   openWindowSize,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	streamLen, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("go-m4a: seek end: %w", err)
	}
	if streamLen < 0 {
		return nil, fmt.Errorf("go-m4a: negative stream length %d: %w", streamLen, ErrCorrupt)
	}

	src := &openReader{
		r:   r,
		end: streamLen,
		win: newWindow(cfg.openWindow, streamLen),
	}
	brand, moovPayload, moovAt, moofs, err := scanTopLevel(src, cfg.maxBoxBuffer)
	if err != nil {
		return nil, err
	}

	rd := &Reader{
		sel:          selector{codec: cfg.codec, any: cfg.any, index: cfg.audioTrack, moovAt: moovAt},
		codec:        cfg.codec,
		r:            r,
		streamLen:    streamLen,
		maxBoxBuffer: cfg.maxBoxBuffer,
		maxSamples:   cfg.maxSamples,
	}
	rd.info.Brand = brand
	if len(moofs) > 0 {
		if err := rd.parseFragmented(moovPayload, moofs, src); err != nil {
			return nil, err
		}
	} else if err := rd.parseMoov(moovPayload); err != nil {
		return nil, err
	}
	rd.resetCursor()
	return rd, nil
}

// moofExtent locates one top-level moof box: its file offset (the base for
// default-base-is-moof resolution) plus the body-slice bounds scanTopLevel
// already parsed and bounds-checked, so the demux path reads each fragment body
// without re-reading and re-parsing the moof header.
type moofExtent struct {
	offset    int64 // moof box start
	bodyStart int64 // first byte after the moof header
	bodyLen   int64 // moof body length
}

// scanTopLevel walks the top-level boxes of src, returning the ftyp major brand,
// the moov box body, and the extent of every top-level moof box. A non-empty
// moofs slice marks fragmented (CMAF) input, which NewReader demuxes through the
// movie fragments rather than the moov sample tables. styp, sidx, and mfra are
// skipped; a missing moov is ErrCorrupt.
func scanTopLevel(src *openReader, maxBoxBuffer int64) (brand string, moovPayload []byte, moovAt int64, moofs []moofExtent, err error) {
	streamLen := src.end
	var moov []byte
	// One buffer reused for every top-level box header instead of a fresh allocation
	// per box: box.ParseHeader copies the fields it keeps and does not retain its
	// argument, so the bytes are free to be overwritten on the next box. The buffer
	// escapes to the heap once (the window's read can pass it to io.ReadFull through
	// the reader interface), but that is a single allocation amortized over every box
	// rather than one per box. A full header is 16 bytes; trailing bytes shorter than
	// that read into the prefix.
	var hdrBuf [16]byte
	for off, boxes := int64(0), 0; off < streamLen; boxes++ {
		remaining := streamLen - off
		if remaining < 8 {
			break // trailing bytes too small to be a box header; tolerate as padding
		}
		if boxes == maxTopLevelBoxes {
			return "", nil, 0, nil, fmt.Errorf("go-m4a: too many top-level boxes: %w", ErrCorrupt)
		}
		hdrLen := int64(16)
		if remaining < 16 {
			hdrLen = remaining
		}
		head := hdrBuf[:hdrLen]
		if rerr := src.read(off, head); rerr != nil {
			return "", nil, 0, nil, fmt.Errorf("go-m4a: read box header at %d: %w", off, rerr)
		}
		if allZero(head[:8]) {
			// A box type is printable. Zeros are space reserved for a file
			// that is still being written or copied.
			if moov == nil {
				return "", nil, 0, nil, fmt.Errorf("go-m4a: zero bytes at %d before moov: %w", off, media.ErrNoAudio)
			}
			break
		}
		h, perr := box.ParseHeader(head)
		if perr != nil {
			return "", nil, 0, nil, fmt.Errorf("go-m4a: %w: %w", perr, ErrCorrupt)
		}
		total := h.Total
		if h.ToEnd {
			total = remaining
		}
		if total < h.HeaderLen {
			return "", nil, 0, nil, fmt.Errorf("go-m4a: box %q at %d shorter than its header: %w", h.Type, off, ErrCorrupt)
		}
		if total > remaining {
			// The input ends inside the box, as in a file still being copied.
			return "", nil, 0, nil, fmt.Errorf("go-m4a: box %q at %d runs past stream: %w: %w", h.Type, off, ErrCorrupt, io.ErrUnexpectedEOF)
		}

		switch h.Type {
		case fourccMoof:
			moofs = append(moofs, moofExtent{
				offset:    off,
				bodyStart: off + h.HeaderLen,
				bodyLen:   total - h.HeaderLen,
			})
		case fourccFtyp:
			body, berr := readSection(src, off+h.HeaderLen, total-h.HeaderLen, maxBoxBuffer)
			if berr != nil {
				return "", nil, 0, nil, fmt.Errorf("go-m4a: read ftyp: %w", berr)
			}
			if len(body) >= 4 {
				brand = string(body[:4])
			}
		case fourccMoov:
			body, berr := readSection(src, off+h.HeaderLen, total-h.HeaderLen, maxBoxBuffer)
			if berr != nil {
				return "", nil, 0, nil, fmt.Errorf("go-m4a: read moov: %w", berr)
			}
			moov, moovAt = body, off+h.HeaderLen
		}
		off += total
	}
	if moov == nil {
		return "", nil, 0, nil, fmt.Errorf("go-m4a: no moov box: %w", ErrCorrupt)
	}
	return brand, moov, moovAt, moofs, nil
}

// readSection reads exactly n bytes at off. n is a header size or a box
// length the caller has already bounded against streamLen, so it never exceeds the
// logical file size, but that is not a physical bound: a sparse file reports a
// large streamLen while backing almost none of it. limit, when positive, caps n
// as a memory guard, rejecting a body above it with a wrapped ErrBoxTooLarge before
// the allocation rather than letting a declared-but-unbacked length drive a large
// make.
func readSection(src *openReader, off, n, limit int64) ([]byte, error) {
	if n < 0 {
		return nil, fmt.Errorf("negative length %d: %w", n, ErrCorrupt)
	}
	if limit > 0 && n > limit {
		// The box body is larger than the caller's box-buffer budget. This is a
		// memory-exhaustion guard, not a malformation, so it wraps ErrBoxTooLarge
		// rather than ErrCorrupt; the remedy is a larger WithMaxBoxBuffer. It sits
		// below the maxInt ceiling: on a 32-bit build a body between limit and maxInt
		// is caught here first.
		return nil, fmt.Errorf("section length %d exceeds the %d-byte box-buffer limit: %w", n, limit, ErrBoxTooLarge)
	}
	if n > maxInt {
		// A >2 GiB box on a 32-bit build would panic make() or truncate; reject
		// it as corrupt rather than crash. Wrap ErrCorrupt so a caller
		// classifying with errors.Is catches it like any other malformation.
		return nil, fmt.Errorf("section length %d exceeds addressable memory: %w", n, ErrCorrupt)
	}
	buf := make([]byte, n)
	if err := src.read(off, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// track collects the fields the reader extracts from one trak while deciding
// whether it is the requested audio track to demux.
type track struct {
	handler box.FourCC
	codec   box.FourCC // first stsd sample-entry type
	trackID uint32     // tkhd track_ID, used to bind movie fragments to this track
	enabled bool       // tkhd flag track_enabled
	at      int64      // File offset of the trak box.

	config []byte // Codec configuration: ASC, dOps body, ALAC cookie, dac3 or dec3 body.
	seSize uint16 // Sample entry sample size field.
	ctts   []byte

	opusHead     []byte
	asc          []byte // AAC AudioSpecificConfig (esds)
	objectType   byte   // AAC-LC esds objectTypeIndication
	seChannels   uint16
	seSampleRate uint32

	stsc []byte
	stsz []byte
	stco []byte
	co64 []byte
	stts []byte
	seen struct{ stbl, stsc, stsz, stz2, stco, co64 bool }

	mdhdTS  uint32
	mdhdDur uint64

	edits []box.ElstEntry
}

// selector picks the audio track while the reader walks the trak children of a
// moov. In the default mode it keeps the first "soun" track with the codec's
// sample entry. In any mode it keeps every "soun" track and chooses one by
// index. sawSoun records that a soun handler was seen at all, so the caller can
// tell an unsupported codec apart from a file with no audio track. parseMoov and
// parseInitMoov share it so the plain and fragmented selection paths cannot
// drift.
type selector struct {
	codec  box.FourCC
	any    bool
	index  int
	moovAt int64 // File offset of the moov body.

	chosen  *track
	sawSoun bool
	noStbl  bool // An audio track without sample tables was seen.
	all     []*track
}

// add examines the trak box whose body starts at moovAt+start.
func (sel *selector) add(trak []byte, start int64) error {
	if !sel.any && sel.chosen != nil {
		return nil // already have the track we want
	}
	parseAs := sel.codec
	if sel.any {
		parseAs = box.FourCC{}
	}
	tr, err := parseTrak(trak, parseAs)
	if err != nil {
		return err
	}
	tr.at = sel.moovAt + start
	// A track without a handler box counts as audio when its sample entry is
	// an audio codec the reader knows.
	if tr.handler == fourccSoun || sel.any && tr.handler == (box.FourCC{}) && knownAudioEntry(tr.codec) {
		sel.sawSoun = true
		if !tr.seen.stbl {
			sel.noStbl = true
		}
		switch {
		case sel.any:
			sel.all = append(sel.all, tr)
		case tr.codec == sel.codec:
			sel.chosen = tr
		}
	}
	return nil
}

func knownAudioEntry(c box.FourCC) bool {
	switch c {
	case fourccMp4a, fourccOpus, fourccAlac, fourccAc3, fourccEc3, fourccFlac,
		fourccDtsc, fourccDtsh, fourccDtsl, fourccDtse:
		return true
	}
	return false
}

// result returns the chosen track, or the error that explains why there is
// none.
func (sel *selector) result() (*track, error) {
	if sel.any {
		if sel.index < 0 || sel.index >= len(sel.all) {
			if len(sel.all) == 0 {
				return nil, errNoSupportedSoun(false)
			}
			return nil, fmt.Errorf("go-m4a: audio track %d of %d: %w", sel.index, len(sel.all), ErrOutOfRange)
		}
		return sel.all[sel.index], nil
	}
	if sel.chosen == nil {
		if sel.noStbl {
			return nil, errNoTables
		}
		return nil, errNoSupportedSoun(sel.sawSoun)
	}
	return sel.chosen, nil
}

// errNoSupportedSoun builds the track-selection failure shared by parseMoov and
// parseInitMoov. sawSoun distinguishes an audio track with an unsupported codec
// from a file with no audio track; both cases wrap ErrUnsupported.
func errNoSupportedSoun(sawSoun bool) error {
	if sawSoun {
		return fmt.Errorf("go-m4a: audio track does not use the requested codec: %w", ErrUnsupported)
	}
	return fmt.Errorf("go-m4a: no supported audio track: %w", ErrUnsupported)
}

// parseMoov walks the moov box, reads the movie header, rejects fragmented
// files (an mvex box), and builds sample geometry for the first "soun" track
// with the requested sample entry.
func (rd *Reader) parseMoov(moov []byte) error {
	var movieTS uint32
	sel := &rd.sel

	err := box.WalkChildrenAt(moov, func(typ box.FourCC, body []byte, start int64) error {
		switch typ {
		case fourccMvhd:
			ts, _, perr := box.ParseMvhd(body)
			if perr != nil {
				return perr
			}
			movieTS = ts
		case fourccMvex:
			return fmt.Errorf("go-m4a: fragmented input (mvex): %w", ErrUnsupported)
		case fourccTrak:
			return sel.add(body, start)
		}
		return nil
	})
	if err != nil {
		return wrapParse(err)
	}
	chosen, err := sel.result()
	if err != nil {
		return err
	}
	rd.listTracks(sel.all)

	return rd.applyTrack(chosen, movieTS)
}

// parseTrak walks one trak box, collecting its handler type, edit list, media
// header, sample-entry codec, and sample tables into a track value.
func parseTrak(trak []byte, codec box.FourCC) (*track, error) {
	tr := &track{}
	err := box.WalkChildren(trak, func(typ box.FourCC, body []byte) error {
		switch typ {
		case fourccTkhd:
			id, perr := box.ParseTkhd(body)
			if perr != nil {
				return perr
			}
			tr.trackID = id
			tr.enabled = len(body) >= 4 && body[3]&1 != 0
		case fourccEdts:
			return parseEdts(body, tr)
		case fourccMdia:
			return parseMdia(body, tr, codec)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tr, nil
}

// parseEdts reads the edit list from an edts box.
func parseEdts(edts []byte, tr *track) error {
	body, found, err := box.FindChild(edts, fourccElst)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	edits, perr := box.ParseElst(body)
	if perr != nil {
		return perr
	}
	tr.edits = edits
	return nil
}

// parseMdia walks an mdia box, reading the media header, the handler type, and
// descending into minf > stbl.
func parseMdia(mdia []byte, tr *track, codec box.FourCC) error {
	return box.WalkChildren(mdia, func(typ box.FourCC, body []byte) error {
		switch typ {
		case fourccMdhd:
			ts, dur, perr := box.ParseMdhd(body)
			if perr != nil {
				return perr
			}
			tr.mdhdTS, tr.mdhdDur = ts, dur
		case fourccHdlr:
			ht, perr := box.ParseHdlr(body)
			if perr != nil {
				return perr
			}
			tr.handler = ht
		case fourccMinf:
			stbl, found, ferr := box.FindChild(body, fourccStbl)
			if ferr != nil {
				return ferr
			}
			if !found {
				return nil
			}
			tr.seen.stbl = true
			return parseStbl(stbl, tr, codec)
		}
		return nil
	})
}

// parseStbl collects the sample-table boxes and the codec sample entry from an
// stbl box. It does not yet validate cross-table consistency; applyTrack does.
func parseStbl(stbl []byte, tr *track, codec box.FourCC) error {
	return box.WalkChildren(stbl, func(typ box.FourCC, body []byte) error {
		switch typ {
		case fourccStsd:
			return parseStsd(body, tr, codec)
		case fourccStts:
			tr.stts = body
		case fourccCtts:
			tr.ctts = body
		case fourccStsc:
			tr.stsc, tr.seen.stsc = body, true
		case fourccStsz:
			tr.stsz, tr.seen.stsz = body, true
		case fourccStz2:
			tr.seen.stz2 = true
		case fourccStco:
			tr.stco, tr.seen.stco = body, true
		case fourccCo64:
			tr.co64, tr.seen.co64 = body, true
		}
		return nil
	})
}

// parseStsd records the first sample entry and reads its configuration when
// the entry has the requested codec.
func parseStsd(stsd []byte, tr *track, codec box.FourCC) error {
	// stsd body: version/flags(4) + entry_count(4), then the sample entries.
	if len(stsd) < 8 {
		return fmt.Errorf("go-m4a: stsd too short: %d bytes: %w", len(stsd), ErrCorrupt)
	}
	entries := stsd[8:]
	h, err := box.ParseHeader(entries)
	if err != nil {
		return err
	}
	if h.ToEnd || h.Total < h.HeaderLen || h.Total > int64(len(entries)) {
		return fmt.Errorf("go-m4a: stsd sample entry runs past box: %w", ErrCorrupt)
	}
	tr.codec = h.Type
	any := codec == box.FourCC{}
	if h.Type != codec && !any {
		return nil // an unsupported codec; track selection rejects it later
	}

	// Every supported codec uses the same AudioSampleEntry fixed fields; only the
	// codec-specific child box differs.
	se := entries[h.HeaderLen:h.Total]
	ch, rate, childOff, err := box.ParseAudioSampleEntry(se)
	if err != nil {
		return err
	}
	tr.seChannels = ch
	tr.seSampleRate = rate
	if len(se) >= 20 {
		tr.seSize = binary.BigEndian.Uint16(se[18:])
	}
	children := se[childOff:]
	switch h.Type {
	case fourccOpus:
		data, found, err := box.FindChild(children, fourccDOps)
		if err != nil || !found {
			return err
		}
		tr.config = data
		tr.opusHead, err = box.ParseDOps(data)
		if err != nil && any {
			tr.config, err = nil, nil // A bad dOps leaves the track without a configuration.
		}
		return err
	case fourccMp4a:
		if err := parseMp4aConfig(children, tr); err != nil && !any {
			return err
		}
		if any && tr.objectType != objectTypeMP4Audio {
			tr.asc = nil
		}
		tr.config = tr.asc
		return nil
	}
	if !any {
		return parseMp4aConfig(children, tr)
	}
	switch h.Type {
	case fourccAlac:
		tr.config = alacCookie(children)
	case fourccAc3:
		tr.config, _, _ = box.FindChild(children, fourccDac3)
	case fourccEc3:
		tr.config, _, _ = box.FindChild(children, fourccDec3)
	case fourccFlac:
		tr.config, _, _ = box.FindChild(children, fourccDfLa)
	case fourccDtsc, fourccDtsh, fourccDtsl, fourccDtse:
		tr.config, _, _ = box.FindChild(children, fourccDdts)
	}
	return nil
}

// alacCookie returns the 24-byte ALACSpecificConfig held by the alac box of an
// ALAC sample entry, either directly or inside a QuickTime wave box, or nil.
func alacCookie(children []byte) []byte {
	body, found, err := box.FindChild(children, fourccAlac)
	if err != nil || !found {
		wave, ok, werr := box.FindChild(children, fourccWave)
		if werr != nil || !ok {
			return nil
		}
		if body, found, err = box.FindChild(wave, fourccAlac); err != nil || !found {
			return nil
		}
	}
	// The box is a full box: version and flags, then the configuration.
	const cookieSize = 24
	if len(body) < 4+cookieSize {
		return nil
	}
	return body[4 : 4+cookieSize]
}

// parseMp4aConfig reads the AAC AudioSpecificConfig from the mp4a sample entry's
// esds child, when present, into tr.
func parseMp4aConfig(children []byte, tr *track) error {
	// afconvert follows esds with a sibling box, so find it by type rather than
	// assuming position.
	esds, found, err := box.FindChild(children, fourccEsds)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	asc, objType, err := box.ParseEsdsAny(esds)
	if err != nil {
		return err
	}
	tr.asc = asc
	tr.objectType = objType
	return nil
}

// applyTrack validates the selected track's tables, fills Info, and builds the
// sample geometry (per-sample sizes plus per-chunk sample counts and offsets).
func (rd *Reader) applyTrack(tr *track, movieTS uint32) error {
	if !tr.seen.stbl {
		return errNoTables
	}
	// Codec-specific configuration must be present and, for AAC, the object type
	// must be MPEG-4 Audio. The sample geometry below is codec-agnostic.
	if !rd.sel.any {
		if err := validateCodec(tr); err != nil {
			return err
		}
	}
	if tr.seen.stz2 && !tr.seen.stsz {
		return fmt.Errorf("go-m4a: stz2 sample sizes are unsupported: %w", ErrUnsupported)
	}
	if !tr.seen.stsz {
		return fmt.Errorf("go-m4a: missing stsz: %w", ErrCorrupt)
	}
	if !tr.seen.stsc {
		return fmt.Errorf("go-m4a: missing stsc: %w", ErrCorrupt)
	}
	if !tr.seen.stco && !tr.seen.co64 {
		return fmt.Errorf("go-m4a: missing chunk offsets (stco/co64): %w", ErrCorrupt)
	}
	if empty, err := emptyTables(tr); err != nil {
		return err
	} else if empty {
		return fmt.Errorf("go-m4a: sample tables are empty: %w", media.ErrNoAudio)
	}

	if err := rd.buildGeometry(tr); err != nil {
		return err
	}

	// Cross-check the stts total against the stsz sample count. A spec-compliant
	// file agrees; a mismatch signals corruption. stts may be absent in an
	// otherwise-readable file, so this only checks when the box was present.
	var runs []box.SttsRun
	if tr.stts != nil {
		raw, serr := box.ParseSttsRuns(tr.stts)
		if serr != nil {
			return wrapParse(serr)
		}
		// Normalize into the run-length form SeekTime walks while summing.
		var sttsSamples uint64
		for _, r := range raw {
			sttsSamples += uint64(r.Count)
			runs = appendTimeRun(runs, r.Count, r.Delta)
		}
		if sttsSamples != uint64(rd.sampleCount) {
			return fmt.Errorf("go-m4a: stts sample count %d disagrees with stsz %d: %w",
				sttsSamples, rd.sampleCount, ErrCorrupt)
		}
	}

	if tr.ctts != nil {
		cto, cerr := box.ParseCtts(tr.ctts)
		if cerr != nil {
			return wrapParse(cerr)
		}
		rd.ctts = normalizeCtts(cto)
	}

	rd.fillFormatInfo(tr)
	rd.setPresentation(tr, movieTS, runs, false)
	rd.info.FrameCount = rd.sampleCount
	return nil
}

// validateCodec checks the decoder configuration in the selected audio track.
func validateCodec(tr *track) error {
	if tr.codec == fourccOpus {
		if tr.opusHead == nil {
			return fmt.Errorf("go-m4a: Opus track has no dOps configuration: %w", ErrCorrupt)
		}
		return nil
	}
	if tr.asc == nil {
		return fmt.Errorf("go-m4a: mp4a track has no esds AudioSpecificConfig: %w", ErrCorrupt)
	}
	if tr.objectType != objectTypeMP4Audio {
		return fmt.Errorf("go-m4a: object type %#x is not AAC: %w", tr.objectType, ErrUnsupported)
	}
	return nil
}

func (rd *Reader) fillFormatInfo(tr *track) {
	rd.info.ASC = bytes.Clone(tr.asc)
	rd.info.OpusHead = bytes.Clone(tr.opusHead)
	rd.info.SampleRate, rd.info.Channels = resolveFormat(tr)
	rd.info.Codec = tr.codec.String()
	rd.info.Config = bytes.Clone(tr.config)
	rd.info.ObjectType = tr.objectType
	rd.info.TrackID = tr.trackID
	rd.info.Enabled = tr.enabled
	rd.info.TrackOffset = tr.at
	rd.info.Timescale = tr.mdhdTS
	rd.info.SampleSize = int(tr.seSize)
	rd.info.EntryChannels = int(tr.seChannels)
	rd.info.EntryRate = int(tr.seSampleRate)
}

func (rd *Reader) sampleSizeTableExceedsLimit(table []byte) bool {
	return len(table) >= 12 && int64(binary.BigEndian.Uint32(table[8:])) > rd.maxSamples
}

// buildGeometry decodes the size and chunk tables, cross-checks their counts,
// and lays out the per-chunk sample counts and offsets. Every count is bounded
// against the stream length before allocation and every chunk offset is bounded
// against the stream length so no read can seek out of bounds.
func (rd *Reader) buildGeometry(tr *track) error {
	if rd.sampleSizeTableExceedsLimit(tr.stsz) {
		return ErrSampleLimit
	}
	constSize, count, sizes, err := box.ParseStsz(tr.stsz)
	if err != nil {
		return wrapParse(err)
	}
	// A constant-size table carries no per-sample entries, so bound its declared
	// count against the stream: every access unit occupies constSize file bytes.
	if constSize != 0 && uint64(count)*uint64(constSize) > uint64(rd.streamLen) {
		return fmt.Errorf("go-m4a: stsz constant %d x count %d exceeds stream %d: %w",
			constSize, count, rd.streamLen, ErrCorrupt)
	}
	rd.constSize = constSize
	rd.sizes = sizes
	rd.sampleCount = int(count)

	stsc, err := box.ParseStsc(tr.stsc)
	if err != nil {
		return wrapParse(err)
	}
	chunkOffsets, err := chunkOffsetTable(tr)
	if err != nil {
		return err
	}
	rd.chunkOffsets = chunkOffsets

	perChunk, err := expandStsc(stsc, len(chunkOffsets), rd.sampleCount)
	if err != nil {
		return err
	}
	rd.samplesPerChunk = perChunk

	return rd.validateOffsets()
}

// errNoTables reports an audio track without a sample table box. A writer
// that adds the tables when it finishes leaves a track like this until then.
var errNoTables = fmt.Errorf("go-m4a: audio track has no sample tables: %w", media.ErrNoAudio)

// emptyTables reports whether every sample table of a progressive track lists
// no samples: stsz and stts count none, and stsc and stco or co64 have no
// entries (ISO/IEC 14496-12, 8.6.1.2, 8.7.3, 8.7.4 and 8.7.5). Such a track
// holds no audio yet. Tables that list samples, or that disagree, are left to
// the geometry checks.
func emptyTables(tr *track) (bool, error) {
	_, count, _, err := box.ParseStsz(tr.stsz)
	if err != nil {
		return false, wrapParse(err)
	}
	if count != 0 {
		return false, nil
	}
	stsc, err := box.ParseStsc(tr.stsc)
	if err != nil {
		return false, wrapParse(err)
	}
	offsets, err := chunkOffsetTable(tr)
	if err != nil {
		return false, err
	}
	if len(stsc) != 0 || len(offsets) != 0 {
		return false, nil
	}
	if tr.stts != nil {
		runs, err := box.ParseSttsRuns(tr.stts)
		if err != nil {
			return false, wrapParse(err)
		}
		for _, r := range runs {
			if r.Count != 0 {
				return false, nil
			}
		}
	}
	return true, nil
}

// chunkOffsetTable returns the chunk offsets from stco or co64 as int64 file
// offsets, rejecting an offset that does not fit a signed 64-bit file position.
func chunkOffsetTable(tr *track) ([]int64, error) {
	var offsets []int64
	var err error
	if tr.seen.co64 {
		offsets, err = box.ParseCo64(tr.co64)
	} else {
		offsets, err = box.ParseStco(tr.stco)
	}
	return offsets, wrapParse(err)
}

// expandStsc turns the run-length sample-to-chunk table into a per-chunk sample
// count of length numChunks, validating that first_chunk values are strictly
// increasing and in range and that the totals match the sample count.
func expandStsc(entries []box.StscEntry, numChunks, sampleCount int) ([]int64, error) {
	if numChunks == 0 {
		if sampleCount == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("go-m4a: %d samples but no chunks: %w", sampleCount, ErrCorrupt)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("go-m4a: empty stsc: %w", ErrCorrupt)
	}
	if entries[0].FirstChunk != 1 {
		return nil, fmt.Errorf("go-m4a: stsc first_chunk %d, want 1: %w", entries[0].FirstChunk, ErrCorrupt)
	}

	perChunk := make([]int64, numChunks)
	var total int64
	prevFirst := uint32(0)
	for i, e := range entries {
		if e.FirstChunk <= prevFirst || e.FirstChunk > uint32(numChunks) {
			return nil, fmt.Errorf("go-m4a: stsc first_chunk %d out of order or range: %w", e.FirstChunk, ErrCorrupt)
		}
		prevFirst = e.FirstChunk
		last := uint32(numChunks) // this run extends to the final chunk...
		if i+1 < len(entries) {
			// ...or up to the next run's first chunk. The next entry's
			// FirstChunk is used here, one iteration before its own turn at the
			// top-of-loop validation, so validate it now: an unchecked value of
			// 0 underflows to 0xFFFFFFFF, and any value past numChunks makes the
			// fill loop below write out of bounds.
			next := entries[i+1].FirstChunk
			if next <= e.FirstChunk || next > uint32(numChunks) {
				return nil, fmt.Errorf("go-m4a: stsc first_chunk %d out of order or range: %w", next, ErrCorrupt)
			}
			last = next - 1
		}
		runChunks := int64(last) - int64(e.FirstChunk) + 1
		// runChunks is now bounded by numChunks, but SamplesPerChunk is an
		// unbounded uint32, so compute the product overflow-safely: compare
		// runChunks against remaining/spc rather than forming runChunks*spc,
		// which could overflow int64 on a hostile table.
		spc := int64(e.SamplesPerChunk)
		remaining := int64(sampleCount) - total
		if spc > 0 && runChunks > remaining/spc {
			return nil, fmt.Errorf("go-m4a: stsc samples exceed sample_count %d: %w", sampleCount, ErrCorrupt)
		}
		samples := runChunks * spc
		for c := e.FirstChunk; c <= last; c++ {
			perChunk[c-1] = spc
		}
		total += samples
	}
	if total != int64(sampleCount) {
		return nil, fmt.Errorf("go-m4a: stsc maps %d samples, stsz has %d: %w", total, sampleCount, ErrCorrupt)
	}
	return perChunk, nil
}

// validateOffsets walks every sample once, confirming each access unit lies
// wholly within the stream, so ReadFrameInto can seek without a further bounds
// surprise. It also confirms the chunk table and sample count agree.
func (rd *Reader) validateOffsets() error {
	sample := 0
	for c, base := range rd.chunkOffsets {
		if c >= len(rd.samplesPerChunk) {
			break
		}
		cursor := base
		for k := int64(0); k < rd.samplesPerChunk[c]; k++ {
			if sample >= rd.sampleCount {
				return fmt.Errorf("go-m4a: chunk table overshoots sample count: %w", ErrCorrupt)
			}
			size := int64(rd.sizeOf(sample))
			if cursor < 0 || cursor > rd.streamLen || size > rd.streamLen-cursor {
				return fmt.Errorf("go-m4a: sample %d at %d with size %d outside stream %d: %w",
					sample, cursor, size, rd.streamLen, ErrCorrupt)
			}
			cursor += size
			sample++
		}
	}
	if sample != rd.sampleCount {
		return fmt.Errorf("go-m4a: chunk table covers %d of %d samples: %w", sample, rd.sampleCount, ErrCorrupt)
	}
	return nil
}

// resolveFormat prefers codec configuration over the sample entry.
func resolveFormat(tr *track) (sampleRate, channels int) {
	if tr.opusHead != nil {
		return 48000, int(tr.opusHead[9])
	}
	sampleRate, channels = int(tr.seSampleRate), int(tr.seChannels)
	if len(tr.asc) >= 2 {
		index := (tr.asc[0]&7)<<1 | tr.asc[1]>>7
		if rate := mpeg4audio.SamplingFrequency(int(index)); rate != 0 {
			sampleRate = rate
		}
		if config := (tr.asc[1] >> 3) & 15; config >= 1 && config <= 2 {
			channels = int(config)
		}
	}
	return sampleRate, channels
}

// sizeOf returns the byte length of sample i, from the per-sample table or the
// constant size.
func (rd *Reader) sizeOf(i int) uint32 {
	if rd.sizes != nil {
		return rd.sizes[i]
	}
	return rd.constSize
}

// SeekSample moves the running cursor to access unit sample (0-based, below
// Info().FrameCount) so that the next ReadFrameInto call
// returns that unit. It does no I/O: the position is computed from the sample
// tables already in memory, walking the chunk table to the chunk that holds the
// sample and summing the sizes before it within that chunk. Skipping ahead this
// way costs at most one seek and one window refill on the next read, and none
// when the target already lies in the read-ahead window, where reading through
// the skipped units transfers every byte in between. An index outside
// [0, Info().FrameCount) returns an error wrapping ErrOutOfRange and leaves the
// cursor unchanged.
//
// It may be called at any point, including after the end of the stream. Start
// a new audio decoder after seeking because codec state does not carry across a jump.
func (rd *Reader) SeekSample(sample int) error {
	if sample < 0 || sample >= rd.sampleCount {
		return fmt.Errorf("go-m4a: seek to sample %d, track has %d: %w", sample, rd.sampleCount, ErrOutOfRange)
	}
	var (
		chunk int
		base  int64 // index of the first access unit of chunk
	)
	for chunk < len(rd.samplesPerChunk) && base+rd.samplesPerChunk[chunk] <= int64(sample) {
		base += rd.samplesPerChunk[chunk]
		chunk++
	}
	// Unreachable for a Reader built by NewReader (validateOffsets and the
	// fragment geometry check that the chunk table covers every sample), kept so
	// a table inconsistency surfaces as an error rather than an index panic.
	if chunk >= len(rd.chunkOffsets) {
		return fmt.Errorf("go-m4a: sample %d beyond the chunk table: %w", sample, ErrCorrupt)
	}
	off := rd.chunkOffsets[chunk]
	// Every sample already lies inside the stream (validated at open), so these
	// sums stay below streamLen and cannot overflow int64.
	if rd.sizes == nil {
		off += int64(rd.constSize) * (int64(sample) - base)
	} else {
		for i := base; i < int64(sample); i++ {
			off += int64(rd.sizes[i])
		}
	}
	rd.nextSample = sample
	rd.curChunk = chunk
	rd.sampleInChunk = int64(sample) - base
	rd.curOffset = off
	return nil
}

// resetCursor positions the running cursor at the first access unit, skipping
// any leading chunks that hold zero samples.
func (rd *Reader) resetCursor() {
	rd.nextSample = 0
	rd.curChunk = 0
	rd.sampleInChunk = 0
	if rd.sampleCount == 0 {
		return
	}
	for rd.curChunk < len(rd.samplesPerChunk) && rd.samplesPerChunk[rd.curChunk] == 0 {
		rd.curChunk++
	}
	if rd.curChunk < len(rd.chunkOffsets) {
		rd.curOffset = rd.chunkOffsets[rd.curChunk]
	}
}

// Info returns a copy of the parsed track summary and codec configuration.
func (rd *Reader) Info() Info {
	out := rd.info
	out.ASC = bytes.Clone(rd.info.ASC)
	out.OpusHead = bytes.Clone(rd.info.OpusHead)
	out.Config = bytes.Clone(rd.info.Config)
	return out
}

// ReadFrameInto reads the next access unit into dst and returns its length,
// advancing the cursor. The reader allocates its read-ahead window on the first
// frame read. If dst is too small, the method returns the required length and
// io.ErrShortBuffer without reading or advancing. It returns io.EOF at the end
// of the track and a different error for an unreadable frame.
func (rd *Reader) ReadFrameInto(dst []byte) (int, error) {
	size, err := rd.nextFrameSize()
	if err != nil {
		return 0, err
	}
	if len(dst) < int(size) {
		return int(size), io.ErrShortBuffer
	}
	if err := rd.readFrameInto(dst, size); err != nil {
		return 0, err
	}
	return int(size), nil
}

// nextFrameSize validates and returns the size of the next access unit without
// advancing the cursor. It returns io.EOF at the end of the track, and a
// wrapped ErrCorrupt for a zero-length frame or one whose extent falls outside
// the stream. The size is bounded against streamLen, so a caller may allocate a
// buffer of that size safely (on a 32-bit build a >2 GiB frame is rejected by
// the maxInt guard before any allocation).
func (rd *Reader) nextFrameSize() (uint32, error) {
	if rd.nextSample >= rd.sampleCount {
		return 0, io.EOF
	}
	size := rd.sizeOf(rd.nextSample)
	if size == 0 {
		return 0, fmt.Errorf("go-m4a: frame %d has zero length: %w", rd.nextSample, ErrCorrupt)
	}
	off := rd.curOffset
	if off < 0 || off > rd.streamLen || int64(size) > rd.streamLen-off {
		return 0, fmt.Errorf("go-m4a: frame %d at %d with size %d outside stream %d: %w",
			rd.nextSample, off, size, rd.streamLen, ErrCorrupt)
	}
	if int64(size) > maxInt {
		return 0, fmt.Errorf("go-m4a: frame %d of %d bytes exceeds addressable memory: %w",
			rd.nextSample, size, ErrCorrupt)
	}
	return size, nil
}

// readFrameInto copies the current frame's size bytes into dst[:size] and on
// success advances the cursor. dst must have length at least size (the caller
// sizes it from nextFrameSize). A frame that lies wholly inside the read-ahead
// window is copied from it; otherwise the window reads it from the stream.
func (rd *Reader) readFrameInto(dst []byte, size uint32) error {
	dst = dst[:size]
	if !rd.win.lookup(rd.curOffset, dst) {
		if cap(rd.win.buf) == 0 {
			rd.win = newWindow(frameWindowSize, rd.streamLen)
		}
		// nextFrameSize keeps the frame's extent within streamLen.
		if op, err := rd.win.read(rd.r, rd.curOffset, rd.streamLen, dst); err != nil {
			return rd.frameReadErr(op, err)
		}
	}
	rd.advance(size)
	return nil
}

// frameReadErr wraps a failed frame Seek or Read. nextFrameSize bounded the
// extent against streamLen, so running out of bytes means the stream shrank
// since open, and unexpectedEOF keeps that from reading as the clean end of
// frames. Other errors keep their cause without ErrCorrupt: the container is not
// at fault.
func (rd *Reader) frameReadErr(op string, err error) error {
	return fmt.Errorf("go-m4a: %s frame %d: %w", op, rd.nextSample, unexpectedEOF(err))
}

// advance moves the running cursor past the just-read sample, stepping to the
// next non-empty chunk when the current one is exhausted.
func (rd *Reader) advance(size uint32) {
	rd.nextSample++
	rd.sampleInChunk++
	rd.curOffset += int64(size)
	if rd.nextSample >= rd.sampleCount {
		return
	}
	for rd.curChunk < len(rd.samplesPerChunk) && rd.sampleInChunk >= rd.samplesPerChunk[rd.curChunk] {
		rd.curChunk++
		rd.sampleInChunk = 0
		if rd.curChunk < len(rd.chunkOffsets) {
			rd.curOffset = rd.chunkOffsets[rd.curChunk]
		}
	}
}

// wrapParse turns a box-package parse error into a wrapped ErrCorrupt, unless it
// already carries a public sentinel (ErrCorrupt or ErrUnsupported), in which
// case it passes through unchanged. This keeps the descriptive box message while
// making errors.Is(err, ErrCorrupt) hold for low-level malformations.
func wrapParse(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrCorrupt) || errors.Is(err, ErrUnsupported) || errors.Is(err, ErrSampleLimit) {
		return err
	}
	return fmt.Errorf("go-m4a: %w: %w", err, ErrCorrupt)
}

// objectTypeMP4Audio is the esds DecoderConfigDescriptor objectTypeIndication
// for MPEG-4 Audio (ISO/IEC 14496-3), which covers AAC. The container derives
// AAC-LC specifics from the ASC rather than this registration byte.
const objectTypeMP4Audio = 0x40

// maxInt is the largest value the platform int can hold: math.MaxInt64 on a
// 64-bit build, math.MaxInt32 on a 32-bit one. A count or length parsed from a
// file as a 32-bit field is bounded against it before any make() or int
// conversion, so a hostile value cannot truncate to a negative int or panic
// make() on a 32-bit target (BirdNET-Go ships on 32-bit ARM).
const maxInt = int64(^uint(0) >> 1)

// allZero reports whether every byte of b is zero.
func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}
