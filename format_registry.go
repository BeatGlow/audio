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
	leading             tag.Metadata
	continuation        *decoderContinuation
	depth               int
}

// LeadingMetadata reports metadata carried by an enclosing format.
func (c DecodeConfig) LeadingMetadata() tag.Metadata { return c.leading }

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

// PrefixProbe adapts a matcher that needs up to size bytes from the start
// of an input. The matcher can receive fewer bytes at EOF and must treat the
// prefix as read-only.
func PrefixProbe(size int, match func([]byte) bool) DecoderProbe {
	if size < 1 || match == nil {
		panic("audio: invalid prefix probe")
	}
	return func(ctx context.Context, input io.ReaderAt) (bool, error) {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if buffered, ok := input.(*decoderProbeInput); ok {
			prefix, err := buffered.peek(size)
			if err != nil && !errors.Is(err, io.EOF) {
				return false, err
			}
			return match(prefix), nil
		}
		prefix := make([]byte, size)
		n, err := input.ReadAt(prefix, 0)
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		return match(prefix[:n]), ctx.Err()
	}
}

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
//
// Deprecated: Use [Register] with a [DecoderProbe] or [PrefixProbe].
func RegisterFormat(name, magic string, open OpenDecoderFunc) {
	Register(Registration{
		Name: name,
		Probe: PrefixProbe(len(magic), func(prefix []byte) bool {
			if len(prefix) < len(magic) {
				return false
			}
			for i := range len(magic) {
				if magic[i] != '?' && magic[i] != prefix[i] {
					return false
				}
			}
			return true
		}),
		OpenDecoder: open,
	})
}

// RegisterFormatProbe registers a decoder using a bounded prefix probe.
//
// Deprecated: Use [Register] with [PrefixProbe].
func RegisterFormatProbe(name string, size int, probe func([]byte) bool, open OpenDecoderFunc) {
	Register(Registration{Name: name, Probe: PrefixProbe(size, probe), OpenDecoder: open})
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
	if size > r.reader.Size() {
		r.reader = bufio.NewReaderSize(r.reader, size)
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
		if format.Probe == nil {
			continue
		}
		matched, err := format.Probe(ctx, r)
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

type decoderContinuation struct {
	name string
}

// OpenDecoder opens a native backend for the payload of a registered format.
// Pass the active DecodeConfig from the enclosing opener to reuse its registry
// snapshot. The payload decoder sees leading tags through LeadingMetadata.
// ErrUnsupportedFormat is returned directly if no payload probe matches.
// The caller retains ownership of input.
func OpenDecoder(ctx context.Context, input io.Reader, config DecodeConfig, leading tag.Metadata) (DecodeBackend, error) {
	if ctx == nil {
		return DecodeBackend{}, ErrNilContext
	}
	const maxDecoderDepth = 8
	if config.depth >= maxDecoderDepth {
		return DecodeBackend{}, fmt.Errorf("%w: too many nested decoder opens", ErrUnsupportedFormat)
	}
	config.depth++
	config.leading = tag.WithFallback(leading, config.leading)
	parent := config.continuation
	decoder, err := openRegisteredDecoder(ctx, input, config)
	if err != nil {
		return DecodeBackend{}, err
	}
	if parent != nil {
		parent.name = decoder.name
	}
	return decoder.backend, nil
}

func openRegisteredDecoder(ctx context.Context, input io.Reader, config DecodeConfig) (*registeredDecoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input == nil {
		return nil, ErrUnsupportedFormat
	}
	if config.registered == nil {
		formatRegistry.RLock()
		config.registered = slices.Clone(formatRegistry.formats)
		formatRegistry.RUnlock()
	}
	formats := config.registered
	hasProbe := false
	for _, f := range formats {
		if f.input != nil && f.input(input) {
			return f.openDecoder(ctx, input, config)
		}
		hasProbe = hasProbe || f.Probe != nil
	}
	if !hasProbe {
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
	icy := config.ICYInterval > 0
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
	probe := &decoderProbeInput{ctx: ctx, reader: bufio.NewReader(source), source: source}
	format, err := detectRegisteredFormat(ctx, probe, formats)
	source.N = math.MaxInt64
	if seekable {
		_, restoreErr := seeker.Seek(start, io.SeekStart)
		if restoreErr != nil {
			err = errors.Join(err, restoreErr)
		}
	} else if icy {
		input = io.MultiReader(bytes.NewReader(captured.Bytes()), input)
	} else {
		input = probe.reader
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
	var continuation decoderContinuation
	config.continuation = &continuation
	backend, err := f.OpenDecoder(ctx, input, config)
	if err != nil {
		if config.depth != 0 && err == ErrUnsupportedFormat {
			return nil, fmt.Errorf("audio: open %s: %w", f.Name, err)
		}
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
	name := f.Name
	if continuation.name != "" {
		name = continuation.name
	} else if config.depth != 0 {
		leading := config.leading
		metadata := backend.Metadata
		backend.Metadata = func() tag.Metadata {
			if metadata == nil {
				return leading
			}
			return tag.WithFallback(metadata(), leading)
		}
		if updates := backend.TakeMetadataUpdates; updates != nil {
			backend.TakeMetadataUpdates = func() []tag.Update {
				result := updates()
				for i := range result {
					result[i].Metadata = tag.WithFallback(result[i].Metadata, leading)
				}
				return result
			}
		}
	}
	return &registeredDecoder{name: name, backend: backend}, nil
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
