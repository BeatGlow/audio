package tracker

import (
	"context"
	"fmt"
	"io"

	"github.com/BeatGlow/audio/tag"

	"github.com/BeatGlow/audio"
)

// DecoderRegistration builds an audio registration for a tracker module.
// probe inspects up to size bytes. load reads the module from its beginning,
// newReplay supplies its player configuration, and metadata reads tags from
// the loaded module. Pass nil for metadata if the format supplies no tags.
// The decoder renders signed 16-bit stereo at the requested rate or at 48 kHz
// by default.
// Loading observes the decoder context between reads. The caller must
// interrupt any underlying read that remains blocked after cancellation.
func DecoderRegistration[M any, R Replay](
	name string, size int, probe func([]byte) bool,
	load func(io.Reader) (*M, error),
	newReplay func(*M) (R, ReplayConfig[int32], error),
	metadata func(*M) tag.Metadata,
) audio.Registration {
	return audio.Registration{
		Name:  name,
		Probe: audio.PrefixProbe(size, probe),
		OpenDecoder: func(ctx context.Context, input io.Reader, config audio.DecodeConfig) (audio.DecodeBackend, error) {
			const defaultRate = 48000
			if config.ICYInterval != 0 {
				return audio.DecodeBackend{}, fmt.Errorf("tracker: open %s: ICY metadata is unavailable for tracker modules", name)
			}
			module, err := load(moduleReader{
				ctx:   ctx,
				input: input,
			})
			if ctxErr := ctx.Err(); ctxErr != nil {
				return audio.DecodeBackend{}, ctxErr
			}
			if err != nil {
				return audio.DecodeBackend{}, fmt.Errorf("tracker: open %s: %w", name, err)
			}
			replay, settings, err := newReplay(module)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return audio.DecodeBackend{}, ctxErr
			}
			if err != nil {
				return audio.DecodeBackend{}, fmt.Errorf("tracker: configure %s replay: %w", name, err)
			}
			rate := config.SampleRate
			if rate == 0 {
				rate = defaultRate
			}
			output := audio.Format{
				RateHz: rate,
				Layout: audio.Layout{
					audio.FrontLeft,
					audio.FrontRight,
				},
				Encoding: audio.Encoding{
					Kind: audio.SignedPCM,
					Bits: 16,
				},
			}
			settings.StopAtOrderLoop = true
			player, err := NewReplayPlayer(output, trackerContext{
				ctx,
				replay,
			}, settings)
			if err != nil && rate != defaultRate {
				output.RateHz = defaultRate
				player, err = NewReplayPlayer(output, trackerContext{
					ctx,
					replay,
				}, settings)
			}
			if err != nil {
				return audio.DecodeBackend{}, fmt.Errorf("tracker: open %s at %d Hz: %w", name, output.RateHz, err)
			}
			frames := player.PreferredBlockFrames()
			d := &trackerDecoder{
				ctx:    ctx,
				player: player,
				format: output,
				buffer: audio.Buffer[int32]{make([]int32, frames), make([]int32, frames)},
			}
			var snapshot tag.Metadata
			if metadata != nil {
				snapshot = metadata(module)
			}
			return audio.DecodeBackend{
				Format: output,
				Read: func() (any, error) {
					block, err := d.NextBlock()
					return block, trackerFormatError("replay", name, err)
				},
				Close:    d.Close,
				Metadata: func() tag.Metadata { return snapshot },
				SeekFrame: func(frame int64) error {
					return trackerFormatError("seek", name, d.SeekFrame(frame))
				},
			}, nil
		},
	}
}

// RegisterFormat enables a native module format in audio.NewDecoder.
//
// Deprecated: Pass the result of [DecoderRegistration] to [audio.Register].
func RegisterFormat[M any, R Replay](
	name string, size int, probe func([]byte) bool,
	load func(io.Reader) (*M, error),
	newReplay func(*M) (R, ReplayConfig[int32], error),
	metadata func(*M) tag.Metadata,
) {
	audio.Register(DecoderRegistration(name, size, probe, load, newReplay, metadata))
}

type moduleReader struct {
	ctx   context.Context
	input io.Reader
}

func (r moduleReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}

func trackerFormatError(operation, name string, err error) error {
	switch err {
	case nil, io.EOF, io.ErrClosedPipe, context.Canceled, context.DeadlineExceeded:
		return err
	default:
		return fmt.Errorf("tracker: %s %s: %w", operation, name, err)
	}
}

type trackerContext struct {
	ctx context.Context
	Replay
}

func (r trackerContext) StepTick(tick *TickContext) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return r.Replay.StepTick(tick)
}

type trackerDecoder struct {
	ctx      context.Context
	player   *Player[int32]
	format   audio.Format
	buffer   audio.Buffer[int32]
	planes   [2][]int32
	terminal error
}

func (d *trackerDecoder) PCMFormat() audio.Format { return d.format.Clone() }

func (d *trackerDecoder) NextBlock() (audio.Buffer[int32], error) {
	if d.player == nil {
		return nil, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return nil, d.terminal
	}
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	n, err := d.player.ReadFrames(d.buffer)
	d.terminal = err
	if n == 0 {
		return nil, err
	}
	for i := range d.planes {
		d.planes[i] = d.buffer[i][:n:n]
	}
	return audio.Buffer[int32](d.planes[:]), nil
}

func (d *trackerDecoder) SeekFrame(frame int64) error {
	if d.player == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	d.terminal = nil
	return d.player.SeekFrame(frame)
}

func (d *trackerDecoder) Close() error {
	d.player, d.buffer = nil, nil
	d.planes = [2][]int32{}
	return nil
}
