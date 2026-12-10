# Repeatable render

Render the same four-second excerpt of DrMcCoy's "Jingle Bells" at 44.1 and
48 kHz. The excerpt starts at 0:24 and includes a downward pitch slide.
For each rate, the program seeks to the excerpt and renders twice with
113-frame and 1024-frame reads. It compares the PCM bytes and the complete
tick positions and frame offsets generated along the way.

```sh
CGO_ENABLED=0 go run ./internal/test/sequencer/repeatable-render -out-dir ./renders
```

The output directory receives both stereo 16-bit WAV files. The command
reports the PCM digest for each rate and exits with an error if the two
renders at either rate differ. See the [archive song's provenance](../baseline-effects/README.md#archive-songs).
