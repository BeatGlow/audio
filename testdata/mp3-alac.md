# MP3 and ALAC fixtures

The fixtures are encoded from synthetic PCM. FFmpeg 9.0.2 generated the
compressed streams offline. Tests read the checked-in bytes directly.

## MP3

Both files start from a 440 Hz sine at half scale and 44.1 kHz. The stereo
source places the sine in the left channel and silence in the right. The
mono file carries an ID3v2 title and the encoder delay and padding recorded
by the MP3 muxer.

```sh
ffmpeg -nostdin -v error \
  -f lavfi -i 'aevalsrc=0.5*sin(2*PI*440*t)|0:s=44100:c=stereo' \
  -af 'atrim=end_sample=13824' -map_metadata -1 \
  -c:a libmp3lame -b:a 128k -joint_stereo 0 -id3v2_version 0 -write_xing 0 \
  -fflags +bitexact -flags:a +bitexact mp3-left-44100.mp3

ffmpeg -nostdin -v error \
  -f lavfi -i 'aevalsrc=0.5*sin(2*PI*440*t):s=44100:c=mono' \
  -af 'atrim=end_sample=8193' -map_metadata -1 -metadata title='Waveform test' \
  -c:a libmp3lame -b:a 128k -id3v2_version 4 -write_xing 1 \
  -fflags +bitexact -flags:a +bitexact mp3-gapless-mono-44100.mp3
```

## ALAC

The PCM input is `alacTestSamples(2, frames, bits)` from
`waveform_alac_test.go`, interleaved as signed little-endian integers.
For the 4,609-frame 16-bit case, copy the left plane to the right before
interleaving. The 4,609-frame fixtures end in a partial packet. The
131,072-frame fixtures are used by the waveform benchmark.

```sh
ffmpeg -nostdin -v error -f "s${bits}le" -ar 48000 -ac 2 -i input.pcm \
  -map_metadata -1 -fflags +bitexact -flags:a +bitexact -c:a alac output.m4a
ffprobe -v error -select_streams a:0 \
  -show_entries 'stream=extradata,duration_ts,bits_per_raw_sample:packet=size,pos' \
  -show_data -of json output.m4a
```

Each `alac-compressed-${bits}-${frames}.bin` starts with the 24-byte ALAC
magic cookie, which is the remainder of the 36-byte extradata box after its
12-byte header. Append each packet from the reported offset and size,
preceded by its four-byte big-endian size. The waveform tests put these
packets into their own progressive MP4 sample tables so they can still
exercise split runs and edit metadata on the resulting file.
