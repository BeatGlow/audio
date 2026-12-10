package midi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/dls"
	"github.com/BeatGlow/audio/synth/midi"
	"github.com/BeatGlow/audio/tag"
)

// Name is the sequencer name.
const Name = "MIDI"

// defaultTail is how long a song may keep sounding after its last event (C,
// maintainers' choice (#192)).
const defaultTail = 10 * time.Second

// probeSize is the number of leading bytes Probe inspects for a Standard MIDI
// File: the chunk ID and the header length (S, SMF 1.0 "Header chunk").
const probeSize = 8

// rmiProbeSize is the number of leading bytes that identify a RIFF MIDI file:
// "RIFF", the size and the "RMID" form type (S, RP-029).
const rmiProbeSize = 12

// Sequencer reads Standard MIDI Files.
var Sequencer media.Sequencer = format{}

func init() { media.RegisterSequencer(Sequencer) }

// Module is a loaded Standard MIDI File or RIFF MIDI file.
type Module struct {
	File *midi.File
	// Info holds the INFO strings of an RMI file by chunk ID, such as
	// "INAM" and "ICOP". It is nil for a plain Standard MIDI File.
	Info map[string]string
	// DLS is the DLS collection embedded in an RMI file, "RIFF DLS "
	// header included, or nil. [NewReplay] plays its instruments over the
	// bank of [WithBank], or over [synth.DefaultBank].
	DLS []byte

	opts options // From Load; NewReplay options apply on top.
}

// Load reads a Standard MIDI File or a RIFF MIDI (RMI) file from the
// beginning of r. A malformed file returns an error that matches both
// [midi.ErrFormat] and [media.ErrCorrupt]. The options are stored on the module and apply to every
// replay and source it renders, before the options passed to [NewReplay].
func Load(r io.Reader, opts ...Option) (*Module, error) {
	m, err := load(r)
	if err != nil {
		return nil, err
	}
	for _, opt := range opts {
		opt(&m.opts)
	}
	return m, nil
}

func load(r io.Reader) (*Module, error) {
	br := bufio.NewReader(r)
	head, _ := br.Peek(rmiProbeSize)
	if midi.IsRMI(head) {
		rmi, err := midi.ReadRMI(br)
		if err != nil {
			return nil, corrupt(err)
		}
		return &Module{File: rmi.File, Info: rmi.Info, DLS: rmi.DLS}, nil
	}
	f, err := midi.ReadFile(br)
	if err != nil {
		return nil, corrupt(err)
	}
	return &Module{File: f}, nil
}

// corrupt marks a malformed file, an error wrapping [midi.ErrFormat], so that
// it also matches [media.ErrCorrupt]. I/O errors pass unchanged.
func corrupt(err error) error {
	if errors.Is(err, midi.ErrFormat) {
		return media.Corruptf("%w", err)
	}
	return err
}

// Metadata reports the song title, copyright and comments.
//
// The title is the RMI INAM string, else the first track name of the first
// track. The copyright is the RMI ICOP string, else the first copyright
// meta event of the first track. The "text" tag holds the text meta events
// of the first track and "track-name" the name of every track. An RMI file
// also yields artist (IART), genre (IGNR), date (ICRD) and "comment" (ICMT),
// and a "dls" tag with the size of an embedded DLS collection. Text that is
// not valid UTF-8 is read as Latin-1.
func (m *Module) Metadata() tag.Metadata {
	if m == nil || m.File == nil {
		return tag.Metadata{}
	}
	var title, copyright string
	var texts, names []string
	for i, t := range m.File.Tracks {
		for _, e := range t.Events {
			if e.Meta == nil {
				continue
			}
			s := e.Meta.Text()
			switch e.Meta.Type {
			case midi.MetaTrackName:
				if s == "" {
					continue
				}
				if i == 0 && title == "" {
					title = s
				}
				names = append(names, s)
			case midi.MetaCopyright:
				if i == 0 && copyright == "" {
					copyright = s
				}
			case midi.MetaText:
				if i == 0 && s != "" {
					texts = append(texts, s)
				}
			}
		}
	}
	info := func(id string) string { return midi.Meta{Data: []byte(m.Info[id])}.Text() }
	if s := info("INAM"); s != "" {
		title = s
	}
	if s := info("ICOP"); s != "" {
		copyright = s
	}
	var fields []tag.SourceTag
	add := func(key tag.Key, name string, values ...string) {
		if len(values) == 0 || len(values) == 1 && values[0] == "" {
			return
		}
		fields = append(fields, tag.SourceTag{Key: key, Namespace: Name, Name: name, Values: values})
	}
	add(tag.Title, "title", title)
	add(tag.Unknown, "copyright", copyright)
	add(tag.Artists, "artist", info("IART"))
	add(tag.Genres, "genre", info("IGNR"))
	add(tag.Date, "date", info("ICRD"))
	add(tag.Unknown, "comment", info("ICMT"))
	add(tag.Unknown, "text", texts...)
	add(tag.Unknown, "track-name", names...)
	if len(m.DLS) > 0 {
		add(tag.Unknown, "dls", fmt.Sprintf("%d bytes", len(m.DLS)))
	}
	if len(fields) == 0 {
		return tag.Metadata{}
	}
	return tag.NewMetadata(fields, nil)
}

// NewSource renders the module as stereo signed 32-bit PCM in int32 at
// rateHz, or at 48 kHz when rateHz is zero or the replay cannot run at it.
func (m *Module) NewSource(ctx context.Context, rateHz int) (audio.Source[int32], error) {
	return newSource[int32](ctx, m, rateHz)
}

// NewFloatSource renders the module as stereo 32-bit float PCM at rateHz, or
// at 48 kHz when rateHz is zero or the replay cannot run at it. The samples are the synth mix as rendered,
// without rounding or clipping; full scale is 1.0. Readers of the media
// package use this source, so that output at any depth rounds the mix once.
// output is the encoding the samples will be stored in, or zero when
// unknown, in which case the encoding of [WithOutputEncoding] given to
// [Load] applies.
func (m *Module) NewFloatSource(ctx context.Context, rateHz int, output audio.Encoding) (audio.Source[float32], error) {
	if output.Kind == 0 {
		return newSource[float32](ctx, m, rateHz)
	}
	return newSource[float32](ctx, m, rateHz, WithOutputEncoding(output))
}

func newSource[T audio.Sample](ctx context.Context, m *Module, rateHz int, opts ...Option) (audio.Source[T], error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	replay, err := NewReplay[T](m, rateHz, opts...)
	if err != nil && rateHz != sequencer.DefaultRateHz {
		replay, err = NewReplay[T](m, sequencer.DefaultRateHz, opts...)
	}
	if err != nil {
		return nil, fmt.Errorf("midi: open at %d Hz: %w", rateHz, err)
	}
	return &source[T]{ctx: ctx, replay: replay, format: replay.PCMFormat()}, nil
}

// source adds context checks to a replay.
type source[T audio.Sample] struct {
	ctx    context.Context
	replay *Replay[T] // Nil once closed.
	format audio.Format
}

func (s *source[T]) PCMFormat() audio.Format { return s.format.Clone() }

// SeekFrame positions the source at a frame; see [Replay.SeekFrame].
func (s *source[T]) SeekFrame(frame int64) error {
	if s.replay == nil {
		return io.ErrClosedPipe
	}
	return s.replay.seek(s.ctx, frame)
}

func (s *source[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if s.replay == nil {
		return 0, io.ErrClosedPipe
	}
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.replay.ReadFrames(dst)
}

// Close releases the replay. Later reads and seeks return io.ErrClosedPipe.
func (s *source[T]) Close() error {
	s.replay = nil
	return nil
}

type format struct{}

func (format) Name() string         { return Name }
func (format) Extensions() []string { return []string{".mid", ".midi", ".rmi"} }

func (format) Probe(ctx context.Context, r io.ReaderAt, size int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if size >= 0 && size < probeSize {
		return false, nil
	}
	head := make([]byte, rmiProbeSize)
	n, err := r.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	head = head[:n]
	if midi.IsRMI(head) {
		return true, nil
	}
	if n < probeSize || string(head[:4]) != "MThd" {
		return false, nil
	}
	length := uint32(head[4])<<24 | uint32(head[5])<<16 | uint32(head[6])<<8 | uint32(head[7])
	return length >= 6, nil
}

func (format) Load(ctx context.Context, r io.Reader, o media.LoadOptions) (media.Module, error) {
	if o.TrackSelected {
		return nil, fmt.Errorf("%w: %s", media.ErrTrackSelectionUnsupported, Name)
	}
	m, err := load(sequencer.NewContextReader(ctx, r))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	return m, nil
}

type options struct {
	bank    synth.Bank
	tail    time.Duration
	tailSet bool
	output  audio.Encoding
}

// Option adjusts how a module renders. Pass options to [Load] to store them
// on the module, or to [NewReplay] for one replay.
type Option func(*options)

// WithBank renders with bank instead of [synth.DefaultBank].
func WithBank(bank synth.Bank) Option {
	return func(o *options) { o.bank = bank }
}

// WithTail sets how long the replay may keep sounding after the last event
// of the song, so that release tails and reverb decay. The replay ends
// earlier when every voice is silent, or when the output has stayed below
// one least significant bit of the output encoding for 100 ms (see
// [Replay]). The default is 10 seconds; a negative duration is treated as
// zero.
func WithTail(d time.Duration) Option {
	return func(o *options) { o.tail, o.tailSet = d, true }
}

// WithOutputEncoding names the encoding the replay's samples will be stored
// in, so that the song ends on silence at one least significant bit of it
// (see [Replay]). A zero encoding means unknown.
func WithOutputEncoding(e audio.Encoding) Option {
	return func(o *options) { o.output = e }
}

// Replay renders a module as stereo PCM. A float T carries the synth mix
// unrounded and unclipped; an integer T is rounded and clipped to the full
// width of T. It implements [audio.FrameSeeker].
//
// The song ends as the package documentation describes. The bit of the
// quiet run is that of the encoding of [WithOutputEncoding]: 2^-15 of full
// scale for 16-bit PCM, and 2^-23, the bit of 24-bit PCM, for float output.
// Without that option an integer T uses its own bit, so the quiet frames are
// those that round to zero, and a float T, which then does not know the
// depth its output will be stored at, uses 2^-23.
type Replay[T audio.Sample] struct {
	format audio.Format
	synth  *synth.Renderer[T]
	msgs   []midi.FrameMessage
	next   int   // Index of the first message not yet scheduled.
	end    int64 // Frame of the last event.
	pos    int64 // Frames rendered so far.
	tail   int64 // Frames allowed after end.
	done   bool
	chunk  audio.Buffer[T] // Reused plane headers for sub-reads.

	center float64 // Sample value of silence.
	floor  float64 // One least significant bit; quieter frames are silent.
	quiet  int64   // Silent frames in a row, counted from end.
	hush   int64   // Silent frames that end the song.
}

// quietTail is how long the output must stay below one least significant
// bit after the last event to end the song (C, maintainers' choice (#246)).
const quietTail = 100 * time.Millisecond

// floatFloor is the least significant bit, as a fraction of full scale, for
// float output: that of 24-bit PCM (C, maintainers' choice (#251)).
const floatFloor = 1.0 / (1 << 23)

// silenceLevels returns the sample value of silence in the replay encoding
// e and the size, in samples of e, of one least significant bit of output,
// the encoding the samples are stored in (zero when unknown).
func silenceLevels(e, output audio.Encoding) (center, floor float64) {
	if output.Kind == 0 {
		output = e
	}
	lsb := floatFloor // As a fraction of full scale.
	if output.Kind != audio.FloatPCM {
		lsb = math.Ldexp(1, 1-output.Bits)
	}
	if e.Kind == audio.FloatPCM {
		return 0, lsb
	}
	half := math.Ldexp(1, e.Bits-1)
	if e.Kind == audio.UnsignedPCM {
		center = half
	}
	return center, lsb * half
}

// NewReplay renders m at rateHz, or at 48 kHz when rateHz is zero. opts
// apply after the options given to [Load].
func NewReplay[T audio.Sample](m *Module, rateHz int, opts ...Option) (*Replay[T], error) {
	if m == nil || m.File == nil {
		return nil, fmt.Errorf("midi: no module")
	}
	if rateHz == 0 {
		rateHz = sequencer.DefaultRateHz
	}
	o := m.opts
	for _, opt := range opts {
		opt(&o)
	}
	if !o.tailSet {
		o.tail = defaultTail
	}
	o.tail = max(o.tail, 0) // A negative tail is zero (C).
	o.bank = embeddedBank(m.DLS, o.bank)
	format := audio.Format{
		RateHz:   rateHz,
		Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
		Encoding: audio.NaturalEncoding[T](),
	}
	s, err := synth.NewRenderer[T](format, o.bank)
	if err != nil {
		return nil, fmt.Errorf("midi: synth: %w", err)
	}
	msgs, end, err := m.File.Schedule(rateHz)
	if err != nil {
		return nil, fmt.Errorf("midi: schedule: %w", err)
	}
	center, floor := silenceLevels(format.Encoding, o.output)
	return &Replay[T]{
		format: format,
		synth:  s,
		msgs:   msgs,
		end:    end,
		tail:   int64(o.tail.Seconds() * float64(rateHz)),
		center: center,
		floor:  floor,
		hush:   max(1, int64(quietTail.Seconds()*float64(rateHz))),
	}, nil
}

// PCMFormat returns the output format.
func (r *Replay[T]) PCMFormat() audio.Format { return r.format.Clone() }

// ReadFrames renders the next frames and returns io.EOF after the last.
func (r *Replay[T]) ReadFrames(dst audio.Buffer[T]) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	want := dst.Frames()
	if want == 0 {
		return 0, nil
	}
	got := 0
	for got < want {
		// Apply everything due at or before the current frame.
		for r.next < len(r.msgs) && r.msgs[r.next].Frame <= r.pos {
			if err := r.schedule(r.msgs[r.next]); err != nil {
				return got, fmt.Errorf("midi: schedule message: %w", err)
			}
			r.next++
		}
		n := int64(want - got)
		if r.next < len(r.msgs) {
			n = min(n, r.msgs[r.next].Frame-r.pos)
		}
		if r.pos < r.end {
			n = min(n, r.end-r.pos)
		} else {
			// Active does not see messages that are queued but not yet
			// rendered, so ask only after a frame past the last event
			// has been rendered, which applies every message due.
			// Ask at fixed frames after the end, so that where the song
			// ends does not depend on the size of the reads or seeks.
			rem := (r.pos - r.end - 1) % tailStep
			if r.pos-r.end >= r.tail || r.pos > r.end && rem == 0 && !r.synth.Active() {
				r.done = true
				break
			}
			if r.pos > r.end {
				n = min(n, tailStep-rem)
			}
			n = min(n, r.end+r.tail-r.pos)
			if r.pos == r.end {
				n = 1
			}
		}
		chunk := r.slice(dst, got, int(n))
		m, err := r.synth.ReadFrames(chunk)
		if err != nil && err != io.EOF {
			return got + m, fmt.Errorf("midi: render: %w", err)
		}
		if m == 0 {
			return got, fmt.Errorf("midi: synth rendered no frames")
		}
		if k := r.hushed(chunk, m); k >= 0 {
			got += k
			r.pos += int64(k)
			r.done = true
			break
		}
		got += m
		r.pos += int64(m)
	}
	if got == 0 && r.done {
		return 0, io.EOF
	}
	return got, nil
}

// hushed counts the silent frames at or after the last event among the m
// frames of chunk, which start at r.pos. It returns the number of frames up
// to and including the one that completes the quiet run, or -1 when the run
// is not complete.
func (r *Replay[T]) hushed(chunk audio.Buffer[T], m int) int {
	for i := max(0, int(min(r.end-r.pos, int64(m)))); i < m; i++ {
		silent := true
		for _, plane := range chunk {
			if math.Abs(float64(plane[i])-r.center) >= r.floor {
				silent = false
				break
			}
		}
		if !silent {
			r.quiet = 0
			continue
		}
		if r.quiet++; r.quiet >= r.hush {
			return i + 1
		}
	}
	return -1
}

// slice returns the frames [off, off+n) of src in a reused buffer. The result
// is only valid until the next call.
func (r *Replay[T]) slice(src audio.Buffer[T], off, n int) audio.Buffer[T] {
	if cap(r.chunk) < len(src) {
		r.chunk = make(audio.Buffer[T], len(src))
	}
	c := r.chunk[:len(src)]
	for ch := range src {
		c[ch] = src[ch][off : off+n]
	}
	return c
}

// schedule hands one event to the synth. The system common and realtime
// messages that F7 escapes transmit have no effect on the synth and are
// dropped here.
func (r *Replay[T]) schedule(m midi.FrameMessage) error {
	if m.SysEx != nil {
		return r.synth.ScheduleSysEx(m.Frame, m.SysEx)
	}
	if !m.Message.IsChannel() {
		return nil
	}
	return r.synth.Schedule(m.Frame, m.Message)
}

// tailStep is the spacing in frames of the checks for active voices after
// the last event (C, maintainers' choice (#192)). The checks run at fixed
// frames, so the end does not depend on the size of reads or seeks.
const tailStep = 256

// seekChunk is the number of frames rendered per step while seeking.
const seekChunk = 4096

// SeekFrame positions the replay at a zero-based output frame, so that the
// next read returns the same frames as reading from the start and discarding
// frame frames. Seeking forward renders and discards the frames in between;
// seeking backward resets the synth and renders from frame zero. The cost is
// proportional to the target frame. Seeking at or past the end of the song
// leaves the replay at the end, where ReadFrames returns [io.EOF].
func (r *Replay[T]) SeekFrame(frame int64) error {
	return r.seek(context.Background(), frame)
}

func (r *Replay[T]) seek(ctx context.Context, frame int64) error {
	if frame < 0 {
		return fmt.Errorf("midi: seek to negative frame %d", frame)
	}
	if frame < r.pos {
		r.synth.Reset()
		r.next, r.pos, r.done, r.quiet = 0, 0, false, 0
	}
	scratch := audio.NewBuffer[T](len(r.format.Layout), int(min(frame-r.pos, seekChunk)))
	chunk := make(audio.Buffer[T], len(scratch))
	for r.pos < frame && !r.done {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := int(min(frame-r.pos, seekChunk))
		for ch := range scratch {
			chunk[ch] = scratch[ch][:n]
		}
		if _, err := r.ReadFrames(chunk); err != nil && err != io.EOF {
			return err
		}
	}
	return nil
}

// embeddedBank layers the DLS collection embedded in an RMI file over base,
// or over the built-in bank when base is nil. Programs the collection lacks
// play from the base bank. A collection that does not load or has no
// playable regions is ignored (C, maintainers' choice (#200)).
func embeddedBank(data []byte, base synth.Bank) synth.Bank {
	if base == nil {
		base = synth.DefaultBank()
	}
	if len(data) > 0 {
		if w, info, err := dls.LoadWithOptions(bytes.NewReader(data), dls.LoadOptions{}); err == nil && info.Regions > 0 {
			return synth.Overlay(w, base)
		}
	}
	return base
}
