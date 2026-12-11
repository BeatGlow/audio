package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func inspect(ctx context.Context, cmd *cli.Command) error {
	if err := fileArgs(cmd, 1); err != nil {
		return err
	}
	asJSON, asYAML := cmd.Bool("json"), cmd.Bool("yaml")
	if asJSON && asYAML {
		return cli.Exit("choose one of --json or --yaml", 2)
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
	return inspectFile(ctx, cmd.Root().Reader, cmd.Root().Writer, cmd.Args().First(), asJSON, asYAML, in)
}

// inspectFile reports on filename. A bank in in renders MIDI input for the
// decoded details and is an error for any other input.
func inspectFile(ctx context.Context, stdin io.Reader, out io.Writer, filename string, asJSON, asYAML bool, in inputSettings) error {
	file, err := openAudioInput(ctx, stdin, filename)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	info, err := media.Probe(ctx, file)
	if err != nil {
		return fmt.Errorf("inspect %q: %w", file.Name(), err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("inspect %q: %w", file.Name(), err)
	}

	report := infoReport{}
	if isSequencer(info.Container) {
		report.Sequencer = info.Container
	} else {
		report.Container = info.Container
	}
	for i, stream := range info.Streams {
		item := newInfoStream(i, stream)
		if report.Sequencer != "" {
			item.NativeID = ""
		}
		report.Streams = append(report.Streams, item)
	}

	// The reader knows what the default stream decodes to and, for formats
	// that need a scan, how long it is. A stream no codec can decode still
	// reports what the container says.
	metadata := info.Metadata
	reader, err := openReader[int32](ctx, file, in, 0, audio.Encoding{})
	if err != nil && (in.bank != nil || in.sids.subtune != 0 || in.sids.used()) {
		return fmt.Errorf("inspect %q: %w", file.Name(), err)
	}
	if err == nil {
		defer func() { _ = reader.Close() }()
		if len(report.Streams) > 0 {
			report.Streams[defaultStream(info.Streams)].addDecoded(reader)
		}
		if decoded := reader.Metadata(); len(decoded.SourceTags()) > 0 || len(decoded.Artwork()) > 0 {
			metadata = decoded
		}
	}
	report.addMetadata(metadata)
	if in.bank != nil {
		report.Bank = in.bank.label()
	}

	if writeErr := report.write(out, asJSON, asYAML); writeErr != nil {
		return fmt.Errorf("write info for %q: %w", file.Name(), writeErr)
	}
	return nil
}

// isSequencer reports whether name is a registered sequencer and not a
// container.
func isSequencer(name string) bool {
	for _, c := range media.Containers() {
		if c.Name() == name {
			return false
		}
	}
	for _, t := range media.Sequencers() {
		if t.Name() == name {
			return true
		}
	}
	return false
}

// defaultStream is the index of the stream the reader opens by default: the
// first one a registered codec can decode, or the first stream.
func defaultStream(streams []media.Stream) int {
	for i, s := range streams {
		if codec, ok := media.LookupCodec(s.Codec); ok {
			if _, ok := codec.(media.DecodeCodec); ok {
				return i
			}
		}
	}
	return 0
}

func newInfoStream(index int, s media.Stream) infoStream {
	item := infoStream{
		Index:         index,
		Codec:         string(s.Codec),
		NativeID:      s.NativeID,
		SampleRateHz:  s.Format.RateHz,
		Channels:      len(s.Format.Layout),
		ChannelLayout: s.Format.Layout,
	}
	if s.DSD != nil {
		item.DSDRateHz = s.DSD.RateHz
		item.SampleRateHz = 0
		item.Channels = len(s.DSD.Layout)
		item.ChannelLayout = s.DSD.Layout
	}
	if s.Frames != media.NoTime && s.TimeBase > 0 {
		item.setDuration(time.Duration(s.Frames) * time.Second / time.Duration(s.TimeBase))
		item.DurationEstimated = s.FramesEstimated
	}
	if s.Sampler != nil {
		item.addSampler(*s.Sampler, s.TimeBase)
	}
	return item
}

// addSampler adds the unity note and the loops, converted from ticks of
// timeBase to frames.
func (s *infoStream) addSampler(info media.SamplerInfo, timeBase int) {
	if info.UnityNote >= 0 {
		note := info.UnityNote
		s.UnityNote = &note
	}
	frame := func(ticks int64) int64 {
		if timeBase > 0 && s.SampleRateHz > 0 && timeBase != s.SampleRateHz {
			return ticks * int64(s.SampleRateHz) / int64(timeBase)
		}
		return ticks
	}
	for _, loop := range info.Loops {
		s.Loops = append(s.Loops, infoLoop{StartFrame: frame(loop.Start), EndFrame: frame(loop.End), Mode: loop.Mode.String()})
	}
}

func (s *infoStream) setDuration(d time.Duration) {
	ms := d.Milliseconds()
	s.DurationMS = &ms
}

// addDecoded adds what the reader reports for the stream it opened.
func (s *infoStream) addDecoded(reader pcmReader[int32]) {
	pcm := reader.PCMFormat()
	if pcm.RateHz != s.SampleRateHz {
		s.DecodedSampleRateHz = pcm.RateHz
	}
	if s.Channels == 0 {
		s.Channels, s.ChannelLayout = len(pcm.Layout), pcm.Layout
	}
	if s.DurationMS == nil {
		if source, ok := reader.(audio.DurationSource); ok {
			if duration, known := source.Duration(); known {
				s.setDuration(duration)
			}
		}
	}
}
