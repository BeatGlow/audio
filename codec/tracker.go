package codec

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/BeatGlow/audio/internal/audiocodec"
	"github.com/BeatGlow/audio/internal/codecpcm"
	"github.com/BeatGlow/audio/internal/pcmformat"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/pcm"
	"github.com/BeatGlow/audio/tag"
	"github.com/BeatGlow/audio/tracker"
	"github.com/BeatGlow/audio/tracker/it"
	"github.com/BeatGlow/audio/tracker/mod"
	"github.com/BeatGlow/audio/tracker/mtm"
	"github.com/BeatGlow/audio/tracker/s3m"
	"github.com/BeatGlow/audio/tracker/stm"
	"github.com/BeatGlow/audio/tracker/xm"
)

const trackerRate = 48_000

func openTracker(ctx context.Context, input io.Reader, rate int, resample bool) (audiocodec.BlockDecoder, error) {
	reader := bufio.NewReaderSize(input, 1084)
	prefix, err := reader.Peek(48)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var format string
	var titleStart, titleEnd int
	var titleHeader [48]byte
	copy(titleHeader[:], prefix)
	var replay tracker.Replay
	var config tracker.ReplayConfig[int32]
	switch {
	case len(prefix) >= 4 && string(prefix[:4]) == "IMPM":
		format = "IT"
		titleStart, titleEnd = 4, 30
		replay, config, err = loadTracker(reader, it.Load, it.NewReplay[int32])
	case len(prefix) >= 17 && string(prefix[:17]) == "Extended Module: ":
		format = "XM"
		titleStart, titleEnd = 17, 37
		replay, config, err = loadTracker(reader, xm.Load, xm.NewReplay[int32])
	case len(prefix) >= 3 && string(prefix[:3]) == "MTM":
		format = "MTM"
		titleStart, titleEnd = 4, 24
		replay, config, err = loadTracker(reader, mtm.Load, newMTMReplay)
	case len(prefix) >= 48 && string(prefix[44:48]) == "SCRM":
		format = "S3M"
		titleEnd = 28
		replay, config, err = loadTracker(reader, s3m.Load, s3m.NewReplay[int32])
	case isSTM(prefix):
		format = "STM"
		titleEnd = 20
		replay, config, err = loadTracker(reader, stm.Load, stm.NewReplay[int32])
	default:
		header, peekErr := reader.Peek(1084)
		if peekErr != nil {
			if errors.Is(peekErr, io.EOF) {
				return nil, ErrUnsupportedFormat
			}
			return nil, peekErr
		}
		if string(header[1080:]) != "M.K." {
			return nil, ErrUnsupportedFormat
		}
		format = "MOD"
		titleEnd = 20
		replay, config, err = loadTracker(reader, mod.Load, mod.NewReplay[int32])
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", format, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if rate == 0 {
		rate = trackerRate
	}
	output := pcm.Format{
		RateHz: rate, Layout: pcm.ChannelLayout{pcm.FrontLeft, pcm.FrontRight},
		Encoding: pcm.Encoding{Kind: pcm.SignedPCM, Bits: 16},
	}
	config.StopAtOrderLoop = true
	player, err := tracker.NewReplayPlayer(output, trackerContext{ctx, replay}, config)
	if err != nil && resample && rate != trackerRate {
		output.RateHz = trackerRate
		player, err = tracker.NewReplayPlayer(output, trackerContext{ctx, replay}, config)
	}
	if err != nil {
		return nil, fmt.Errorf("open %s at %d Hz: %w", format, output.RateHz, err)
	}
	frames := player.PreferredBlockFrames()
	title, _, _ := strings.Cut(string(titleHeader[titleStart:titleEnd]), "\x00")
	return &trackerDecoder{ctx: ctx, player: player, format: output, kind: format, title: strings.TrimRight(title, " "),
		buffer: pcm.Buffer[int32]{make([]int32, frames), make([]int32, frames)}}, nil
}

func loadTracker[M any, R tracker.Replay](r io.Reader, load func(io.Reader) (*M, error), newReplay func(*M) (R, tracker.ReplayConfig[int32], error)) (tracker.Replay, tracker.ReplayConfig[int32], error) {
	m, err := load(r)
	if err != nil {
		return nil, tracker.ReplayConfig[int32]{}, err
	}
	replay, config, err := newReplay(m)
	return replay, config, err
}

func newMTMReplay(m *mtm.Module) (*mtm.Replay[int32], tracker.ReplayConfig[int32], error) {
	replay, config, err := mtm.NewReplay[int32](m, mtm.RenaissanceGUS)
	if errors.Is(err, mtm.ErrRenaissanceRows) {
		return mtm.NewReplay[int32](m, mtm.OpenMPT)
	}
	return replay, config, err
}

func isSTM(header []byte) bool {
	if len(header) < 32 || header[28] != 26 && header[28] != 2 || header[29] != 2 || header[30] != 2 {
		return false
	}
	for _, b := range header[20:28] {
		if b < 32 || b >= 127 {
			return false
		}
	}
	return true
}

type trackerContext struct {
	ctx context.Context
	tracker.Replay
}

func (r trackerContext) StepTick(tick *tracker.TickContext) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	return r.Replay.StepTick(tick)
}

type trackerDecoder struct {
	ctx         context.Context
	player      *tracker.Player[int32]
	format      pcm.Format
	buffer      pcm.Buffer[int32]
	planes      [2][]int32
	terminal    error
	kind, title string
}

func (d *trackerDecoder) PCMFormat() pcm.Format { return d.format.Clone() }

func (d *trackerDecoder) MetadataTags() tagdata.Result {
	if d.title == "" {
		return tagdata.Result{}
	}
	return tagdata.Result{Texts: []tagdata.Text{{
		Key: tag.Title, SourceTag: tagdata.SourceTag{Namespace: d.kind, Name: "title", Values: []string{d.title}},
	}}}
}

func (d *trackerDecoder) NextBlock() (codecpcm.Block, error) {
	if d.player == nil {
		return codecpcm.Block{}, io.ErrClosedPipe
	}
	if d.terminal != nil {
		return codecpcm.Block{}, d.terminal
	}
	if err := d.ctx.Err(); err != nil {
		return codecpcm.Block{}, err
	}
	n, err := d.player.ReadFrames(d.buffer)
	d.terminal = err
	if n == 0 {
		return codecpcm.Block{}, err
	}
	for i := range d.planes {
		d.planes[i] = d.buffer[i][:n:n]
	}
	return codecpcm.Block{Int32: d.planes[:]}, nil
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
