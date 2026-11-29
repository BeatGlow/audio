package tracker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/internal/pcmformat"
	"github.com/BeatGlow/audio/tag"
)

// RegisterFormat enables a native module format in audio.NewDecoder.
// probe inspects up to size bytes. titleStart and titleEnd give the byte range
// of the module title, or can both be zero for a format with no header title.
// load reads the module from its beginning, and newReplay supplies its player
// configuration. The decoder renders signed 16-bit stereo at a requested rate
// or at 48 kHz by default.
func RegisterFormat[M any, R Replay](name string, size int, probe func([]byte) bool, titleStart, titleEnd int, load func(io.Reader) (*M, error), newReplay func(*M) (R, ReplayConfig[int32], error)) {
	audio.RegisterFormatProbe(name, size, probe, func(ctx context.Context, input io.Reader, config audio.DecodeConfig) (audio.DecodeBackend, error) {
		const defaultRate = 48000
		if config.ICYInterval != 0 {
			return audio.DecodeBackend{}, errors.New("ICY metadata is unavailable for tracker modules")
		}
		reader := bufio.NewReaderSize(input, max(size, titleEnd))
		prefix, _ := reader.Peek(titleEnd)
		var title string
		if len(prefix) >= titleEnd {
			title, _, _ = strings.Cut(string(prefix[titleStart:titleEnd]), "\x00")
			title = strings.TrimRight(title, " ")
		}
		module, err := load(reader)
		if err != nil {
			return audio.DecodeBackend{}, fmt.Errorf("open %s: %w", name, err)
		}
		replay, settings, err := newReplay(module)
		if err != nil {
			return audio.DecodeBackend{}, err
		}
		rate := config.SampleRate
		if rate == 0 {
			rate = defaultRate
		}
		output := audio.Format{
			RateHz: rate, Layout: audio.Layout{audio.FrontLeft, audio.FrontRight},
			Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
		}
		settings.StopAtOrderLoop = true
		player, err := NewReplayPlayer(output, trackerContext{ctx, replay}, settings)
		if err != nil && config.Resampling && rate != defaultRate {
			output.RateHz = defaultRate
			player, err = NewReplayPlayer(output, trackerContext{ctx, replay}, settings)
		}
		if err != nil {
			return audio.DecodeBackend{}, fmt.Errorf("open %s at %d Hz: %w", name, output.RateHz, err)
		}
		frames := player.PreferredBlockFrames()
		d := &trackerDecoder{ctx: ctx, player: player, format: output,
			buffer: audio.Buffer[int32]{make([]int32, frames), make([]int32, frames)}}
		metadata := audio.Metadata{}
		if title != "" {
			metadata = audio.NewMetadata([]audio.SourceTag{{
				Key: tag.Title, Namespace: name, Name: "title", Values: []string{title},
			}}, nil)
		}
		return audio.DecodeBackend{Format: output, Read: func() (any, error) { return d.NextBlock() },
			Close: d.Close, Metadata: func() audio.Metadata { return metadata }, SeekFrame: d.SeekFrame}, nil
	})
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

func (d *trackerDecoder) NextBlock() (audio.Block[int32], error) {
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
	return audio.Block[int32](d.planes[:]), nil
}

func (d *trackerDecoder) SeekFrame(frame int64) error {
	if d.player == nil {
		return io.ErrClosedPipe
	}
	if err := d.ctx.Err(); err != nil {
		return err
	}
	at, ok := pcmformat.TimeAtFrame(frame, d.format.RateHz)
	if !ok {
		return fmt.Errorf("invalid tracker seek frame %d", frame)
	}
	d.terminal = nil
	_, err := d.player.SeekTime(at)
	return err
}

func (d *trackerDecoder) Close() error {
	d.player, d.buffer = nil, nil
	d.planes = [2][]int32{}
	return nil
}
