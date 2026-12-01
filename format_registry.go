package audio

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/BeatGlow/audio/tag"
)

// ErrUnsupportedFormat means no registered decoder recognized the input.
var ErrUnsupportedFormat = errors.New("audio: unsupported audio codec format")

// ErrSeekRequired means the container needs random access to the input.
var ErrSeekRequired = errors.New("audio: container requires a seekable reader")

// DecodeConfig holds the options passed to an [OpenDecoderFunc].
type DecodeConfig struct {
	SampleRate     int    // Requested output rate, or zero for the native rate.
	ICYInterval    int    // Audio bytes between ICY records, or zero.
	ICYStationName string // Optional ICY station name.

	matroskaPacketLimit int
	trackNumber         int
	selectTrack         bool
	registered          []registeredFormat
}

// Track reports the track number requested by WithTrack, if any.
func (c DecodeConfig) Track() (int, bool) { return c.trackNumber, c.selectTrack }

// MatroskaPacketLimit reports the cumulative packet limit, or zero if unset.
func (c DecodeConfig) MatroskaPacketLimit() int {
	return c.matroskaPacketLimit
}

// FormatRegistered reports whether another format can participate in a
// shared container or transport handled by the decoder.
func (c DecodeConfig) FormatRegistered(name string) bool {
	for _, format := range c.registered {
		if format.OpenDecoder != nil && format.Name == name {
			return true
		}
	}
	return false
}

// DecodeBackend provides the native operations for one registered stream.
// Read returns Buffer[int32], Buffer[float32], or Buffer[float64]. Unsigned native
// integer samples use the bit pattern of int32. Read and Close are required.
// Read may return PCM with its final error. The planes remain valid until the
// next read, seek or close. Optional metadata updates use native output
// frames and arrive in presentation order. Close releases the backend's
// resources. The caller owns the input.
type DecodeBackend struct {
	Format              Format
	Read                func() (any, error)
	Close               func() error
	Metadata            func() tag.Metadata
	TakeMetadataUpdates func() []tag.Update
	FrameCount          func() (int64, bool)
	SeekFrame           func(int64) error
}

// OpenDecoderFunc opens a registered decoder at the input's original position.
// The caller owns the input. Return a backend that releases its own resources.
type OpenDecoderFunc func(context.Context, io.Reader, DecodeConfig) (DecodeBackend, error)

// DecoderProbe reports whether a decoder recognizes input. Offsets are relative
// to the starting position. A probe may inspect up to 64 KiB and may return
// false with io.EOF if the input is too short. Do not retain input after return.
type DecoderProbe func(context.Context, io.ReaderAt) (bool, error)

// Registration describes a decoder, an encoder, or both. Extensions lists
// known output suffixes, including the leading dot.
type Registration struct {
	Name        string
	Probe       DecoderProbe
	OpenDecoder OpenDecoderFunc
	OpenEncoder OpenEncoderFunc
	Extensions  []string
}

const decoderProbeLimit = 64 << 10

type registeredFormat struct {
	Registration
	size  int
	match func([]byte) bool
	input func(io.Reader) bool
}

var formatRegistry struct {
	sync.RWMutex
	formats []registeredFormat
}

// Register adds a decoder, an encoder, or both. It panics if the name is
// empty, the probe and decoder opener are unpaired, or both openers are nil.
// Decoder names may repeat. Encoder names must be unique ignoring case.
// An output suffix may belong to more than one encoder.
func Register(reg Registration) {
	if reg.Name == "" || (reg.Probe == nil) != (reg.OpenDecoder == nil) ||
		(reg.OpenDecoder == nil && reg.OpenEncoder == nil) {
		panic("audio: invalid format registration")
	}
	reg.Extensions = slices.Clone(reg.Extensions)
	formatRegistry.Lock()
	defer formatRegistry.Unlock()
	if reg.OpenEncoder != nil {
		for _, existing := range formatRegistry.formats {
			if existing.OpenEncoder != nil && strings.EqualFold(existing.Name, reg.Name) {
				panic("audio: duplicate encoder name: " + reg.Name)
			}
		}
	}
	formatRegistry.formats = append(formatRegistry.formats, registeredFormat{Registration: reg})
}

// RegisteredEncoders returns a snapshot of entries with an encoder opener,
// in registration order. Each Extensions slice is independent.
func RegisteredEncoders() []Registration {
	formatRegistry.RLock()
	defer formatRegistry.RUnlock()
	var encoders []Registration
	for _, entry := range formatRegistry.formats {
		if entry.OpenEncoder != nil {
			reg := entry.Registration
			reg.Extensions = slices.Clone(reg.Extensions)
			encoders = append(encoders, reg)
		}
	}
	return encoders
}

// RegisterFormat registers a decoder for magic at the start of an input.
// A '?' in magic matches any byte, as in image.RegisterFormat.
func RegisterFormat(name, magic string, open OpenDecoderFunc) {
	RegisterFormatProbe(name, len(magic), func(prefix []byte) bool {
		return len(prefix) >= len(magic) && magicMatch(magic, prefix)
	}, open)
}

func magicMatch(magic string, prefix []byte) bool {
	for i := range len(magic) {
		if magic[i] != '?' && magic[i] != prefix[i] {
			return false
		}
	}
	return true
}

// RegisterFormatProbe registers a decoder using a bounded prefix probe.
// The first matching registration supplies the decoder. Probe may receive
// a shorter prefix at EOF and must treat it as read-only. A missing name,
// nonpositive size, nil probe, or nil opener panics.
func RegisterFormatProbe(name string, size int, probe func([]byte) bool, open OpenDecoderFunc) {
	if name == "" || size < 1 || probe == nil || open == nil {
		panic("audio: invalid format registration")
	}
	formatRegistry.Lock()
	defer formatRegistry.Unlock()
	formatRegistry.formats = append(formatRegistry.formats, registeredFormat{
		Registration: Registration{Name: name, OpenDecoder: open},
		size:         size,
		match:        probe,
	})
}

// RegisterInputFormat registers a format identified from the input itself,
// such as an optical device. Match must leave the input position unchanged.
// These formats run before prefix probes. Open handles any WithTrack selection.
func RegisterInputFormat(name string, match func(io.Reader) bool, open OpenDecoderFunc) {
	if name == "" || match == nil || open == nil {
		panic("audio: invalid input format registration")
	}
	formatRegistry.Lock()
	defer formatRegistry.Unlock()
	formatRegistry.formats = append(formatRegistry.formats, registeredFormat{
		Registration: Registration{Name: name, OpenDecoder: open},
		input:        match,
	})
}

// decoderProbeInput shares the legacy prefix buffer with ReaderAt probes.
type decoderProbeInput struct {
	ctx    context.Context
	reader *bufio.Reader
	source *io.LimitedReader
	short  bool
}

func (r *decoderProbeInput) peek(size int) ([]byte, error) {
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	r.source.N = int64(max(0, size-r.reader.Buffered()))
	prefix, err := r.reader.Peek(size)
	if errors.Is(err, io.EOF) && len(prefix) > 0 && len(prefix) < 4 {
		r.short = true
	}
	if canceled := r.ctx.Err(); canceled != nil {
		err = canceled
	}
	return prefix, err
}

func (r *decoderProbeInput) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("audio: negative probe offset")
	}
	if len(p) == 0 {
		return 0, nil
	}
	if off > int64(decoderProbeLimit-len(p)) {
		return 0, bufio.ErrBufferFull
	}
	prefix, err := r.peek(int(off) + len(p))
	if len(prefix) <= int(off) {
		return 0, err
	}
	return copy(p, prefix[int(off):]), err
}

func detectRegisteredFormat(ctx context.Context, r *decoderProbeInput, formats []registeredFormat) (registeredFormat, error) {
	for _, format := range formats {
		if err := ctx.Err(); err != nil {
			return registeredFormat{}, err
		}
		var matched bool
		var err error
		switch {
		case format.Probe != nil:
			matched, err = format.Probe(ctx, r)
		case format.match != nil:
			var prefix []byte
			prefix, err = r.peek(format.size)
			if err == nil || errors.Is(err, io.EOF) {
				matched = format.match(prefix)
				err = nil
			}
		}
		if canceled := ctx.Err(); canceled != nil {
			return registeredFormat{}, canceled
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				continue
			}
			return registeredFormat{}, err
		}
		if matched {
			return format, nil
		}
	}
	if r.short {
		return registeredFormat{}, io.ErrUnexpectedEOF
	}
	return registeredFormat{}, ErrUnsupportedFormat
}

func openRegisteredDecoder(ctx context.Context, input io.Reader, config DecodeConfig) (*registeredDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, ErrUnsupportedFormat
	}
	formatRegistry.RLock()
	formats := append([]registeredFormat(nil), formatRegistry.formats...)
	formatRegistry.RUnlock()
	config.registered = formats
	maxSize := 0
	for _, f := range formats {
		if f.input != nil && f.input(input) {
			return f.openDecoder(ctx, input, config)
		}
		maxSize = max(maxSize, f.size)
		if f.Probe != nil {
			maxSize = max(maxSize, decoderProbeLimit)
		}
	}
	if maxSize == 0 {
		return nil, ErrUnsupportedFormat
	}
	var start int64
	seeker, seekable := input.(io.ReadSeeker)
	if seekable {
		var err error
		start, err = seeker.Seek(0, io.SeekCurrent)
		seekable = err == nil
	}
	var captured bytes.Buffer
	probeInput := input
	icy := config.ICYInterval > 0 && config.ICYInterval < maxSize
	if icy {
		if !seekable {
			probeInput = io.TeeReader(input, &captured)
		}
		probeInput = &icyProbeReader{
			source:    probeInput,
			interval:  config.ICYInterval,
			remaining: config.ICYInterval,
		}
	}
	source := &io.LimitedReader{R: probeInput}
	reader := bufio.NewReaderSize(source, maxSize)
	format, err := detectRegisteredFormat(ctx, &decoderProbeInput{ctx: ctx, reader: reader, source: source}, formats)
	source.N = math.MaxInt64
	if seekable {
		_, restoreErr := seeker.Seek(start, io.SeekStart)
		err = errors.Join(err, restoreErr)
	} else if icy {
		input = io.MultiReader(bytes.NewReader(captured.Bytes()), input)
	} else {
		input = reader
	}
	if err != nil {
		return nil, err
	}
	if config.selectTrack {
		return nil, fmt.Errorf("%w: %s", ErrTrackSelectionUnsupported, format.Name)
	}
	return format.openDecoder(ctx, input, config)
}

func (f registeredFormat) openDecoder(ctx context.Context, input io.Reader, config DecodeConfig) (*registeredDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	backend, err := f.OpenDecoder(ctx, input, config)
	if err != nil {
		return nil, err
	}
	if backend.Read == nil || backend.Close == nil {
		err := errors.New("audio: registered decoder is missing a read or close operation")
		if backend.Close != nil {
			err = errors.Join(err, backend.Close())
		}
		return nil, err
	}
	if err := validateNativeFormat(backend.Format); err != nil {
		return nil, errors.Join(err, backend.Close())
	}
	return &registeredDecoder{
		name:    f.Name,
		backend: backend,
	}, nil
}

type icyProbeReader struct {
	source              io.Reader
	interval, remaining int
}

func (r *icyProbeReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		var units [1]byte
		if _, err := io.ReadFull(r.source, units[:]); err != nil {
			return 0, err
		}
		if _, err := io.CopyN(io.Discard, r.source, 16*int64(units[0])); err != nil {
			return 0, err
		}
		r.remaining = r.interval
	}
	n, err := r.source.Read(p[:min(len(p), r.remaining)])
	r.remaining -= n
	return n, err
}

type registeredDecoder struct {
	name    string
	backend DecodeBackend
}

func (d *registeredDecoder) PCMFormat() Format { return d.backend.Format.Clone() }
func (d *registeredDecoder) Close() error      { return d.backend.Close() }

func (d *registeredDecoder) NextBlock() (decodedBlock, error) {
	block, err := d.backend.Read()
	channels := len(d.backend.Format.Layout)
	encoding := d.backend.Format.Encoding
	switch pcm := block.(type) {
	case Buffer[int32]:
		if len(pcm) == 0 || encoding.Kind != FloatPCM && validPlanes(pcm, channels, pcm.Frames()) {
			return block.(decodedBlock), err
		}
	case Buffer[float32]:
		if len(pcm) == 0 || encoding == (Encoding{
			Kind: FloatPCM,
			Bits: 32,
		}) && validPlanes(pcm, channels, pcm.Frames()) {
			return block.(decodedBlock), err
		}
	case Buffer[float64]:
		if len(pcm) == 0 || encoding == (Encoding{
			Kind: FloatPCM,
			Bits: 64,
		}) && validPlanes(pcm, channels, pcm.Frames()) {
			return block.(decodedBlock), err
		}
	case nil:
		if err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%w: %s returned an invalid PCM block", ErrFormat, cmp.Or(d.name, "backend"))
}
