// Package driver lists and opens playback outputs on the host platform. It
// uses ALSA on Linux AMD64 and ARM64 and CoreAudio on macOS. Elsewhere,
// [OpenPlayback] returns [ErrUnsupported].
//
// # Playing a source
//
// [OpenPlayback] finds an output by the ID from [ListPlaybackOutputs], or
// the system default for an empty ID. It reads the device layout but does
// not open a stream yet. [Connect] opens the stream in the format of the
// first source and returns that source with a sink of the same sample type:
//
//	device, err := driver.OpenPlayback(ctx, "")
//	if err != nil {
//		return err
//	}
//	defer device.Close()
//	source, sink, err := driver.Connect(device, reader)
//	if err != nil {
//		return err
//	}
//	mixer, err := audio.NewMixer(sink, source)
//	if err != nil {
//		return err
//	}
//	if err := mixer.Run(ctx); err != nil {
//		return err
//	}
//	return device.Drain()
//
// A plain loop over source.ReadFrames and sink.WriteFrames works as well.
// [audio.BufferFor] sizes its buffer.
//
// The format is fixed until [Playback.Drain] or [Playback.Drop]. Use
// [PlaybackSource] to play more sources on the device at the same time. Each
// is converted to the open format. A source in another format can reopen the
// stream after [Playback.Drain], so a format change between tracks is not
// gapless. For gapless playback across format changes, play an [audio.Chain]
// with a fixed Format set to the open format of the device.
//
// # Transport
//
// [Playback.Pause] stops output at once and keeps the queued frames, and
// [Playback.Resume] plays them. Neither causes an underrun. While paused, a
// write or [Playback.Drain] blocks until Resume, [Playback.Drop] or
// [Playback.Close], so a feeding loop such as [audio.Mixer.Run] just stalls.
//
// [Playback.Drop] discards the queued frames, ends a pause and keeps the
// stream open, so a seek is Drop followed by writes from the new position.
// A write or Drain still in progress returns [ErrDropped]. Stop the feeding
// loop on that error and start a new one for the new position.
//
// [Playback.Position] reports the frames played since the stream opened or
// the last Drop, and the delay until a frame written now is heard. It never
// goes back until the next Drop and stays fixed while paused. These methods
// are safe to call from another goroutine while a write is blocked.
//
// ALSA pauses in hardware when the PCM supports it. Otherwise Pause keeps a
// copy of the frames still queued, stops the PCM and writes them again on
// Resume. A few milliseconds held inside the device or sound server are
// lost then. CoreAudio pauses the AudioQueue.
//
// # DSD
//
// [Connect] carries PCM. DSD output goes through
// [github.com/BeatGlow/audio/driver/alsa.PlayDSD] on Linux, which sends the DSD
// bits to an explicit hw: device natively or as DoP. There is no DSD output on
// CoreAudio.
//
// # Negotiation
//
// [Playback.Configure] asks the backend for the exact rate, layout and
// encoding of the source. The package converts only what the backend refuses
// or changes:
//
//   - Encoding: int16 opens S16, int32 opens S24 or S32 by the encoding's
//     bits, and float32 opens F32. Other encodings open F32. If the backend
//     refuses that encoding, Configure tries F32, S32, S24 and S16 in turn, as
//     a hw: ALSA device opens only the encodings of its hardware, and the
//     sink converts each block with [audio.ConvertBlock].
//   - Rate: when the backend opens another rate, the source is resampled
//     with [audio.ResampleSource].
//   - Layout: when the backend opens another layout, the source is converted
//     with [audio.ConvertLayout]. This includes a reorder when the backend
//     accepts the channels in a different order.
//
// A source the backend accepts as it is reaches the backend unchanged.
// Backends may still convert it after that point. On CoreAudio, for example,
// the system converts to the output device's format.
//
// # Mixing
//
// [Playback.SetMixing] decides who downmixes a source with more channels
// than the device has:
//
//   - [MixAuto], the default, opens the source layout when the backend can
//     play its channels at their positions. Otherwise it opens the device
//     layout, stereo or mono, and [audio.ConvertLayout] mixes.
//   - [MixAudio] always opens the device layout and leaves mixing to
//     [audio.ConvertLayout].
//   - [MixBackend] opens the source layout or fails with [audio.ErrFormat],
//     so the backend mixes.
//
// [audio.ConvertLayout] uses the downmix of ETSI TS 102 366 clause 6.8,
// scaled so that a full-scale source cannot clip. CoreAudio and PipeWire
// downmix without scaling and can clip loud multichannel sources, so
// [MixAuto] leaves the downmix to [audio.ConvertLayout] on both. [MixBackend]
// still hands them the source layout.
//
// # ALSA
//
// Output IDs are ALSA PCM names, such as "default", "hw:1,0" or a PCM from
// the ALSA configuration.
//
//   - A hw PCM with a channel map plays each channel at its position. The
//     map sets the channel order, so a 5.1 source can arrive reordered.
//   - A PCM without a channel map, such as plug over a device without one,
//     opens mono or stereo only. ALSA would otherwise accept six channels
//     and play only the first two, so such PCMs never get more than two.
//   - Sound server plugins such as pipewire and pulse accept any channel
//     map and mix to their sink themselves. Their map does not describe the
//     device, so the package treats them as stereo, and [MixAuto] and
//     [MixAudio] downmix with [audio.ConvertLayout]. This applies only when
//     the named PCM is the plugin itself. A softvol or plug PCM in front of
//     the plugin hides it.
//
// Measured on PipeWire through its ALSA plugin, sending each channel of a
// 5.1 source alone to a stereo sink:
//
//	     FL    FR    FC     LFE    BL    BR
//	L    1     0     0.707  0.354  0.707 0
//	R    0     1     0.707  0.354  0     0.707
//
// A full-scale signal on every channel adds up to about 2.8 times full scale
// on each side.
//
// ALSA may open a rate near the requested one, in which case the source is
// resampled.
//
// # CoreAudio
//
// Output IDs are device UIDs. An AudioQueue takes the stream, and CoreAudio
// converts it to the output device's format, so the device does not receive
// the stream bit for bit.
//
//   - A layout above stereo is sent with CoreAudio channel labels.
//   - Devices that leave one or two channels unlabeled, such as built-in
//     speakers, count as mono or stereo.
//   - Under [MixAuto], CoreAudio plays a layout above stereo only when the
//     device layout has every channel of the source. A downmix uses
//     [audio.ConvertLayout].
//
// Measured with an offline render of a 5.1 source to stereo:
//
//	     FL    FR    FC     LFE    BL    BR
//	L    1     0     0.707  0      0.707 0
//	R    0     1     0.707  0      0     0.707
//
// LFE is dropped and nothing is scaled, so a full-scale signal on every
// channel adds up to about 2.4 times full scale on each side.
package driver
