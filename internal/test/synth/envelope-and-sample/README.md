# Envelopes and samples

Run from the repository root to play on the default output device.

```sh
CGO_ENABLED=0 go run ./internal/test/synth/envelope-and-sample
```

To render the phrase without an audio device, pass an output path.

```sh
CGO_ENABLED=0 go run ./internal/test/synth/envelope-and-sample -out ./envelope-and-sample.wav
```

The demo plays the traditional melody "Frere Jacques" with a quiet sine
accompaniment. Listen for the opening one-shot samples, the notes that
release during attack in the third bar, and the sustained forward loop in
the fourth. The quick phrases use a bidirectional loop with tick-driven
stereo motion and slight vibrato. The final two bars use a sustain loop that exits at note-off.
