# Author and play

Play an original D-minor arrangement of the traditional Russian folk melody
"Korobeiniki" through the default device. The arrangement uses FM lead and
ornaments, a PCM answer, a sine bass, and alternating synthesized one-shot
808-style and 909-style kicks.

```sh
CGO_ENABLED=0 go run ./internal/test/tracker/author-and-play -trace
```

Use `-out ./korobeiniki.wav` to render without an audio device. Use
`-sample ./clip.wav -root-hz 220` to replace the opening PCM instrument in
the answer with a file-backed instrument.

After the preview and short intro, listen for the opening melody on FM,
the quicker PCM answer, and the opening melody returning at a softer gain.
The trace shows the playhead before and after restart and verifies that
the opening PCM matches after the restart.

## Coverage checklist

| Feature | Public API | Passage and check |
| --- | --- | --- |
| Editing, preview, and snapshots | `NewSong`, `AddInstrument`, `AddPattern`, `SetOrder`, `Cell`, `SetCell`, `PreviewInstrument`, `NewSongPlayer` | The demo opens with a preview, then plays two authored patterns with one repeated. The WAV test checks the arrangement's start and end. Tests cover preview, validation, and edits after snapshot. |
| Notes and tempo | `ParseNoteName`, `FormatNoteName`, `KeyToFrequency`, `SetRowTiming` | The answer has shorter rows than the verse. The WAV test checks the melody against the timeline. The key test covers all MIDI keys and A4 tuning. |
| Host and built-in effects | `EffectSpec`, `Effect`, `Volume`, `PitchSlide`, `NoteDelay`, `Retrigger` | Two slots use one visit-gain spec and soften independently on the repeat. The answer begins with a delayed sliding note and retriggers an FM ornament. The WAV and tracker tests check the gain sequence, delay, slide, and retrigger. |
| Playhead, flow, and voice replacement | `Position`, `Restart`, `WithChannel`, `RateHz`, `LoopRow`, `JumpOrder`, `BreakPattern`, `EndSong`, `StartVoice`, `ForegroundVoice`, `Emit` | The answer jumps into the repeat past the pickup. Tail rows loop once and the song ends after the last tail. An overlay swaps voices with all three prior-voice policies. The trace checks restart and the WAV test checks flow through musical event times. |
| Duration-based and replay intros | `NewSequencer`, `Note`, `Track`, `Silence`, `NewReplayPlayer`, `RepeatCount` | The prelude mixes two timed tracks and finishes with a two-pass pluck. The WAV test checks the exact score length. The sequencer and replay tests check tails, repeat PCM, and EOF. |
| Oscillators and controls | `NewTone`, `Sine.NewVoice`, `FM.NewVoice`, `TriggerAt`, `ReleaseAt`, `SetPanAt`, `SetGainAt`, `SetPitchAt`, `RetriggerAt`, `FadeAt`, `CutAt` | Continuous tone underlays the intro. The sine bass pans and fades, and the FM lead and pluck use envelopes and retrigger. The WAV test checks an FM sideband and both ornament attacks. Synth tests cover individual controls and release. |
| PCM clips and loops | `NewPCMInstrument`, `LoadPCMInstrument`, `PitchSampleStep`, `Trigger.OffsetSourceFrame`, `LoopForward`, `LoopPingPong`, `SustainLoop` | The PCM answer uses the three loop modes. A pitched overlay starts at a source offset. Both kicks are one-shots triggered by direct sample step. The WAV test distinguishes the kicks and checks the pitched answer. |
| Envelopes and output | `ADSR`, `PointEnvelope`, `TickVoice.ScheduleTick`, `PCMFormat`, `ReadFrames` | ADSR shapes the FM and PCM phrases. Tick envelopes modulate the ping-pong voice and shape the shorter kick. Tests check tick ordering, headroom, waveform boundaries, WAV format, and the end of playback. |

The folk melody is documented in the [IMSLP work catalogue](https://imslp.org/wiki/Korobeiniki_(Folk_Songs,_Russian)).
