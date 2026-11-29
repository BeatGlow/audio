# Scheduled sine

Play the phrase on the default output device with CoreAudio on macOS or ALSA
on Linux AMD64 and ARM64. Run from the repository root.

```sh
CGO_ENABLED=0 go run ./internal/test/synth/scheduled-sine
```

Render the same phrase to a stereo WAV without opening an audio device.

```sh
CGO_ENABLED=0 go run ./internal/test/synth/scheduled-sine -out ./scheduled-sine.wav
```

Listen for three rising notes. The first is louder on the left, the second
is louder on the right, and the third is centered and fades out. Short rests
separate the notes. At 48 kHz, the first trigger lands at frame 1488, inside
a 256-frame render block.
