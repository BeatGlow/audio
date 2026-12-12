package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/dsp/loudness"
	"github.com/BeatGlow/audio/media"
)

func play(ctx context.Context, cmd *cli.Command) (err error) {
	outputID := cmd.String("output")
	if cmd.IsSet("midi-latency") && !cmd.IsSet("midi-in") {
		return cli.Exit("--midi-latency applies to --midi-in only", 2)
	}
	gain, err := replayGainFrom(cmd)
	if err != nil {
		return err
	}
	if cmd.IsSet("midi-in") {
		if gain.enabled {
			return cli.Exit("--replaygain applies to file playback only", 2)
		}
		if outputID == "list" || outputID == "?" {
			return listPlayOutputs(ctx, cmd.Root().Writer)
		}
		bank, err := loadBank(ctx, cmd)
		if err != nil {
			return err
		}
		return playLive(ctx, cmd, outputID, bank)
	}
	if outputID == "list" || outputID == "?" {
		if cmd.Args().Len() > 1 {
			return fileArgs(cmd, 1)
		}
		return listPlayOutputs(ctx, cmd.Root().Writer)
	}
	if err := fileArgs(cmd, 1); err != nil {
		return err
	}
	bank, err := loadBank(ctx, cmd)
	if err != nil {
		return err
	}
	sids, err := sidSettingsFrom(cmd)
	if err != nil {
		return err
	}
	in := inputSettings{bank: bank, sids: sids}
	file, err := openAudioInput(ctx, cmd.Root().Reader, cmd.Args().First())
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	info, err := media.Probe(ctx, file)
	if err != nil {
		return fmt.Errorf("probe %q: %w", file.Name(), err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind %q: %w", file.Name(), err)
	}
	// The sample type depends on the input alone: MIDI with --midi-bank renders
	// the same float mix as the registered MIDI reader.
	switch playbackSampleFor(info) {
	case playInt16:
		return playAs[int16](ctx, cmd, file, outputID, in, gain)
	case playInt32:
		return playAs[int32](ctx, cmd, file, outputID, in, gain)
	}
	return playAs[float32](ctx, cmd, file, outputID, in, gain)
}

type playSample int

const (
	playFloat32 playSample = iota
	playInt16
	playInt32
)

// playbackSampleFor picks the playback sample type for the first stream of
// a probed input; see playbackSample.
func playbackSampleFor(info media.Info) playSample {
	var encoding audio.Encoding
	if len(info.Streams) != 0 {
		encoding = info.Streams[0].Format.Encoding
	}
	return playbackSample(encoding)
}

// playbackSample picks the sample type that hands the backend the stream's
// encoding without a conversion: int16 for signed PCM up to 16 bits, int32 for
// 17 to 32 bits, and float32 for floating point or anything else.
func playbackSample(encoding audio.Encoding) playSample {
	if encoding.Kind != audio.SignedPCM {
		return playFloat32
	}
	switch {
	case encoding.Bits >= 1 && encoding.Bits <= 16:
		return playInt16
	case encoding.Bits > 16 && encoding.Bits <= 32:
		return playInt32
	}
	return playFloat32
}

// replayGainSettings holds --replaygain and --replaygain-preamp.
type replayGainSettings struct {
	enabled  bool
	mode     loudness.GainMode
	preampDB float64
}

func replayGainFrom(cmd *cli.Command) (replayGainSettings, error) {
	var s replayGainSettings
	switch mode := cmd.String("replaygain"); mode {
	case "off":
	case "track":
		s.enabled, s.mode = true, loudness.TrackMode
	case "album":
		s.enabled, s.mode = true, loudness.AlbumMode
	default:
		return s, cli.Exit(fmt.Sprintf("--replaygain must be off, track or album, not %q", mode), 2)
	}
	s.preampDB = cmd.Float("replaygain-preamp")
	if cmd.IsSet("replaygain-preamp") && !s.enabled {
		return s, cli.Exit("--replaygain-preamp applies to --replaygain track or album only", 2)
	}
	if math.IsNaN(s.preampDB) || math.IsInf(s.preampDB, 0) {
		return s, cli.Exit("--replaygain-preamp must be a finite number of dB", 2)
	}
	return s, nil
}

func playAs[T audio.Sample](ctx context.Context, cmd *cli.Command, file *audioInputFile, outputID string, in inputSettings, gain replayGainSettings) (err error) {
	decoder, err := openReader[T](ctx, file, in, 0, audio.Encoding{})
	if err != nil {
		return fmt.Errorf("decode %q: %w", file.Name(), err)
	}
	defer func() { _ = decoder.Close() }()

	device, err := driver.OpenPlayback(ctx, outputID)
	if err != nil {
		return fmt.Errorf("open playback output %q: %w", outputID, err)
	}
	defer func() {
		err = errors.Join(err, device.Close())
	}()

	var input audio.Source[T] = decoder
	if gain.enabled {
		input, err = loudness.ReplayGain(ctx, input, decoder.Metadata(), gain.mode, gain.preampDB)
		if err != nil {
			return fmt.Errorf("replay gain %q: %w", file.Name(), err)
		}
	}
	if in.sids.durationSet {
		input = limitFrames(input, in.sids.duration, decoder.PCMFormat().RateHz)
	}
	source, sink, err := driver.Connect(device, playbackInput(input))
	if err != nil {
		return fmt.Errorf("connect playback output %q: %w", outputID, err)
	}
	progress := &playbackProgress[T]{
		Sink: sink,
		out:  cmd.Root().ErrWriter,
		rate: sink.PCMFormat().RateHz,
	}
	if duration, ok := decoder.(audio.DurationSource); ok {
		progress.total, progress.known = duration.Duration()
	}
	if in.sids.durationSet && (!progress.known || in.sids.duration < progress.total) {
		progress.total, progress.known = in.sids.duration, true
	}
	mixer, err := audio.NewMixer[T](progress, source)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(progress.out, "Playing %q\n", file.Name())
	metadata := decoder.Metadata()
	if title := metadata.Title(); title != "" {
		_, _ = fmt.Fprintf(progress.out, "Title: %q\n", title)
	}
	if artists := metadata.Artists(); len(artists) != 0 {
		_, _ = fmt.Fprintf(progress.out, "Artist: %q\n", strings.Join(artists, ", "))
	}
	if album := metadata.Album(); album != "" {
		_, _ = fmt.Fprintf(progress.out, "Album: %q\n", album)
	}
	progress.report(0)
	if err := mixer.Run(ctx); err != nil {
		return fmt.Errorf("play %q: %w", file.Name(), err)
	}
	if err := device.Drain(); err != nil {
		return fmt.Errorf("drain playback output %q: %w", outputID, err)
	}
	if position, ok := audio.TimeAtFrame(progress.frames, progress.rate); ok && position != progress.last {
		progress.report(position)
	}
	return nil
}

func listPlayOutputs(ctx context.Context, out io.Writer) error {
	outputs, err := driver.ListPlaybackOutputs(ctx)
	if err != nil {
		return fmt.Errorf("list playback outputs: %w", err)
	}
	if len(outputs) == 0 {
		_, err := fmt.Fprintln(out, "No playback outputs found.")
		return err
	}

	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.DiscardEmptyColumns)
	for _, output := range outputs {
		name := output.Name
		if output.Default {
			name = strings.TrimSpace(name + " (default)")
		}
		if name != "" {
			name = printableInfoText(name)
		}
		if _, err := fmt.Fprintf(table, "%s\t%s\n", printableInfoText(output.ID), name); err != nil {
			return err
		}
	}
	return table.Flush()
}

// playbackInput folds layouts that audio.ConvertLayout rejects, such as
// layouts with height channels, into stereo with stereoGains.
func playbackInput[T audio.Sample](source audio.Source[T]) audio.Source[T] {
	layout := source.PCMFormat().Layout
	if len(layout) <= 2 || audio.CanConvertLayout(layout, audio.StereoLayout) {
		return source
	}
	folded, err := audio.MapChannels(source, audio.StereoLayout, stereoGains(layout))
	if err != nil {
		return source
	}
	return folded
}

func stereoGains(layout audio.Layout) [][]float64 {
	left, right := make([]float64, len(layout)), make([]float64, len(layout))
	const surround = math.Sqrt2 / 2
	for i, speaker := range layout {
		switch speaker {
		case audio.FrontLeft:
			left[i] = 1
		case audio.FrontRight:
			right[i] = 1
		case audio.BackLeft, audio.SideLeft, audio.FrontLeftOfCenter, audio.TopFrontLeft,
			audio.TopBackLeft, audio.TopSideLeft, audio.WideFrontLeft, audio.BottomFrontLeft:
			left[i] = surround
		case audio.BackRight, audio.SideRight, audio.FrontRightOfCenter, audio.TopFrontRight,
			audio.TopBackRight, audio.TopSideRight, audio.WideFrontRight, audio.BottomFrontRight:
			right[i] = surround
		case audio.Subwoofer, audio.SecondSubwoofer:
		default:
			left[i], right[i] = surround, surround
		}
	}
	var leftSum, rightSum float64
	for i := range layout {
		leftSum += left[i]
		rightSum += right[i]
	}
	scale := max(1, leftSum, rightSum)
	for i := range layout {
		left[i] /= scale
		right[i] /= scale
	}
	return [][]float64{left, right}
}

type playbackProgress[T audio.Sample] struct {
	audio.Sink[T]
	out         io.Writer
	rate        int
	frames      int64
	last, total time.Duration
	known       bool
}

func (p *playbackProgress[T]) WriteFrames(block audio.Buffer[T]) (int, error) {
	frames, err := p.Sink.WriteFrames(block)
	p.frames += int64(frames)
	if position, ok := audio.TimeAtFrame(p.frames, p.rate); ok && position-p.last >= time.Second {
		p.report(position)
	}
	return frames, err
}

// PreferredBlockFrames forwards the sink's block size.
func (p *playbackProgress[T]) PreferredBlockFrames() int {
	if hint, ok := p.Sink.(audio.BlockSizeHint); ok {
		return hint.PreferredBlockFrames()
	}
	return 0
}

func (p *playbackProgress[T]) report(position time.Duration) {
	p.last = position
	_, _ = fmt.Fprint(p.out, "Playback: ", position.Truncate(time.Millisecond))
	if p.known {
		_, _ = fmt.Fprint(p.out, " / ", p.total.Truncate(time.Millisecond))
	}
	_, _ = fmt.Fprintln(p.out)
}
