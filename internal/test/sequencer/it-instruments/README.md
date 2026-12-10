# IT instruments demo

The ranked excerpt plays 1:24 to 1:48 of **Crossing the astral plane**. Use
archive ID 34143 from the [corpus manifest][corpus]. The [fixture manifest][fixtures]
lists the companion modules and their checksums. Put the fixture files in one
directory under their published names and generate the two BeatGlow fixtures.

```sh
python3 internal/test/sequencer/it-verification/reference/generate-it-effects.py "$suite"
CGO_ENABLED=0 go run ./internal/test/sequencer/it-instruments \
    -module "$corpus/34143.it" -out crossing-the-astral-plane.wav
CGO_ENABLED=0 go run ./internal/test/sequencer/it-instruments \
    -fixtures "$suite" -out it-fixtures.wav
CGO_ENABLED=0 go run ./internal/test/sequencer/it-instruments \
    -module "$corpus/34143.it" -fixtures "$suite" -with-korobeiniki -out it-demo.wav
```

The command prints the start time of each clip. It uses `it.Parse`,
`it.NewReplay` with `it.WithImpulseTrackerWAV`, `sequencer.NewReplayPlayer`, and `ReadFrames` for
the archive tracks and fixtures. The ranked excerpt also uses `SeekTime`
and checks that it reached the requested start. Pass `-out` for stereo
16-bit PCM at 48 kHz. Omit it to play through the default audio device.

| Coverage | Listening point or command output | Check |
| --- | --- | --- |
| Native IT instrument triggers and envelopes | Ranked excerpt, then `CarryNNA.it` for old voices that continue after a new note | Ranked timing and PCM comparison, plus the fixture's native comparison at both rates |
| Sustain, release, and sample cursor changes | `SampleSustainAfterPortaInstrMode.it` and `OffsetWithInstr.it` | Native loop, pitch, and sample playback compared at both rates |
| Panning and modulation | `SmpInsPanSurround.it`, `JxxTicks.it`, `VibratoDouble.it`, and `DoubleSlide.it` | Native stereo PCM compared across the two read sizes and both rates |
| Order flow, note timing, and retrigger | `LoopBreak.it` and `PatternDelaysRetrig.it` | Native row and tick frames compared at both rates |
| Global volume and filter macros | `GlobalVolume-Macro.it` and `ZxxSecrets.it` | Native macro and filter behavior compared through the fixture PCM |
| Tremor, channel volume slide, and high sample offset | `beatglow-effects-new.it` and `beatglow-effects-old.it` | The native captures verify the tremor gate, fine and regular slides, and cursor offsets in both effects modes |
| Earlier authored synth and sequencer features | `-with-korobeiniki` appends the existing arrangement and prints its event report | [Authored coverage checklist][authored] |

See the [verification matrix][verification] for the complete effect set,
reference settings, and rerun commands. The existing
[baseline-effects demo][baseline] covers the earlier archive formats.

[authored]: ../author-and-play/README.md#coverage-checklist
[baseline]: ../baseline-effects/README.md
[corpus]: ../it-verification/corpus.json
[fixtures]: ../it-verification/suite.json
[verification]: ../it-verification/README.md
