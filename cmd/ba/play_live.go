package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/driver"
	"github.com/BeatGlow/audio/driver/alsa"
	"github.com/BeatGlow/audio/synth"
	"github.com/BeatGlow/audio/synth/midi"
)

const (
	liveRateHz  = 48000
	liveLatency = 20 * time.Millisecond
)

// playLive plays MIDI from a hardware input port through the synth until the
// context ends.
func playLive(ctx context.Context, cmd *cli.Command, outputID string, bank *soundBank) (err error) {
	inputID := cmd.String("midi-in")
	if cmd.Args().Len() != 0 {
		return cli.Exit("ba play --midi-in takes no filename", 2)
	}
	if inputID == "list" || inputID == "?" {
		return listMIDIInputs(ctx, cmd.Root().Writer)
	}
	latency := cmd.Duration("midi-latency")
	if latency < 0 {
		return cli.Exit("--midi-latency must not be negative", 2)
	}
	synthBank := synth.DefaultBank()
	label := "built-in General MIDI bank"
	if bank != nil {
		synthBank, label = bank.bank, bank.label()
	}
	format := audio.Format{
		RateHz:   liveRateHz,
		Layout:   audio.StereoLayout,
		Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
	}
	voice, err := synth.NewRenderer[int16](format, synthBank)
	if err != nil {
		return fmt.Errorf("create synth: %w", err)
	}
	live, err := synth.NewLive(voice, latency)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	input, err := alsa.OpenMIDIInput(ctx, inputID)
	if err != nil {
		return fmt.Errorf("open MIDI input %q: %w", inputID, err)
	}
	defer func() { _ = input.Close() }()

	device, err := driver.OpenPlayback(ctx, outputID)
	if err != nil {
		return fmt.Errorf("open playback output %q: %w", outputID, err)
	}
	defer func() { err = errors.Join(err, device.Close()) }()
	source, sink, err := driver.Connect[int16](device, live)
	if err != nil {
		return fmt.Errorf("connect playback output %q: %w", outputID, err)
	}
	mixer, err := audio.NewMixer[int16](sink, source)
	if err != nil {
		return err
	}

	out := cmd.Root().ErrWriter
	_, _ = fmt.Fprintf(out, "Playing MIDI input %s with %s, latency %s\n", input.Port, label, latency)
	pumped := make(chan struct{})
	go func() {
		defer close(pumped)
		err := pumpMIDI(input, live, out)
		switch {
		case err == nil:
		case errors.Is(err, io.EOF):
			cancel(fmt.Errorf("MIDI input %q closed", inputID))
		default:
			cancel(fmt.Errorf("read MIDI input %q: %w", inputID, err))
		}
	}()
	err = mixer.Run(ctx)
	cause := context.Cause(ctx)
	cancel(nil)
	_ = input.Close()
	<-pumped
	if cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

// liveMaxSysEx limits the system exclusive messages of live input in bytes.
const liveMaxSysEx = 4096

// pumpMIDI feeds the messages read from r to live until r fails. It returns
// nil when the context of r is cancelled and the error of r otherwise,
// io.EOF included. After the queue of live overflowed, it sends All Notes Off
// on every channel as soon as the queue accepts messages again, so that no
// dropped note off leaves a note sounding.
func pumpMIDI(r io.Reader, live *synth.Live[int16], warn io.Writer) error {
	reader := midi.NewArrivalReader(r)
	reader.MaxSysEx = liveMaxSysEx
	overflowed := false
	for {
		stamped, err := reader.Next()
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		}
		if overflowed && allNotesOff(live, stamped.Time) {
			overflowed = false
		}
		if err := live.Feed(stamped); errors.Is(err, synth.ErrLiveOverflow) {
			if !overflowed {
				_, _ = fmt.Fprintln(warn, "Dropping MIDI messages: the output is not keeping up")
			}
			overflowed = true
		}
	}
}

// allNotesOff queues All Notes Off on all 16 channels and reports whether
// every message was accepted.
func allNotesOff(live *synth.Live[int16], at time.Time) bool {
	for ch := range uint8(16) {
		m := midi.NewControlChange(ch, midi.CCAllNotesOff, 0)
		if err := live.Message(at, m); err != nil {
			return false
		}
	}
	return true
}

func listMIDIInputs(ctx context.Context, out io.Writer) error {
	devices, err := alsa.MIDIInputs(ctx)
	if err != nil {
		return fmt.Errorf("list MIDI inputs: %w", err)
	}
	if len(devices) == 0 {
		_, err := fmt.Fprintln(out, "No MIDI inputs found.")
		return err
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.DiscardEmptyColumns)
	for _, device := range devices {
		name := strings.TrimSpace(device.Name + " " + device.Subname)
		if device.Subname == device.Name {
			name = device.Name
		}
		if _, err := fmt.Fprintf(table, "%s\t%s\n", device.MIDIPort, printableInfoText(name)); err != nil {
			return err
		}
	}
	return table.Flush()
}
