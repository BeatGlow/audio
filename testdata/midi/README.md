# MIDI test fixtures

Standard MIDI Files written byte by byte for the MIDI decoder tests. They
contain no third-party music. Each file is a regular Git file.

- `scale-format0.mid`: format 0, division 480, one track. C major scale
  (keys 60 to 72) with a 120 bpm tempo. The first four notes use note off
  (0x80, velocity 64) and the last four use note on with velocity 0. The
  track uses running status for the note pairs. The end of track is one
  quarter after the last note onset (tick 3840).
- `drums-format1.mid`: format 1, division 96, two tracks. Track 0 has a
  100 bpm tempo and the name "Drums". Track 1 is channel 9 and has two bars
  of 4/4 eighth notes: kick (36) on beats 1 and 3, snare (38) on beats 2 and
  4, and closed hi-hat (42) on every eighth. Each note off is 24 ticks after
  its note on. Both tracks end at tick 768.
- `tempo-change-format1.mid`: format 1, division 480, two tracks. Track 0
  changes the tempo to 500000 at tick 0, 250000 at tick 1920, and 1000000 at
  tick 3840. Track 1 is channel 0, program 19 (church organ), with six notes
  of key 60, each 240 ticks long.
- `volume-expression-format0.mid`: format 0, division 480, one track.
  Program 0 (piano). A held note on key 60 (velocity 100) runs from tick 0
  to 1920 while CC 7 (volume) steps from 127 down to 0 every 120 ticks. At
  tick 1920 CC 7 is set back to 127. A second held note on key 60 runs from
  1920 to 3840 while CC 11 (expression) steps from 0 up to 127 every 120
  ticks.
- `pan-sweep-format0.mid`: format 0, division 480, one track. Program 80
  (square lead). A held note on key 64 runs from tick 0 to 1200 while CC 10
  (pan) steps through 0, 32, 64, 96 and 127 every 240 ticks (half a second).
  Then two short notes on key 64, each 240 ticks long: pan 0 from tick 1200
  and pan 127 from tick 1440.
- `sustain-sostenuto-format0.mid`: format 0, division 480, one track.
  Program 0. Part 1: the sustain pedal (CC 64) goes down at tick 0 and up at
  960. Short notes C, E and G (240 ticks each) start at 0, 240 and 480, with
  note offs while the pedal is down. Part 2: C is held from tick 1920.
  Sostenuto (CC 66) goes down at 2160 while C is held, and C is released at
  2400. E (2640 to 2880) and G (2880 to 3120) are short notes that stop on
  their own note offs. Sostenuto goes up at 3360, which stops C.
- `pitch-bend-format0.mid`: format 0, division 480, one track. Program 19
  (organ). A held note on key 60 runs from tick 0 to 2880. The pitch wheel
  goes to 16383 at 480 and back to 8192 at 960 with the default range. At
  1440, RPN 0 (pitch bend sensitivity) is set to 12 semitones. The wheel
  then goes to 16383 at 1920 and to 0 at 2400. A held note on key 64 runs
  from 2880 to 3840 with CC 1 (modulation) at 0 from 2880 and 127 from 3360.
- `repeated-notes-format1.mid`: format 1, division 480, three tracks. Track
  0 has the 120 bpm tempo. Tracks 1 and 2 are channel 0, program 0. Key 60
  plays in track 1 (0 to 480) and track 2 (480 to 960), so the note off and
  the note on share tick 480. Key 62 plays in track 2 (1440 to 1920) and
  track 1 (1920 to 2400), so the track 1 note on and the track 2 note off
  share tick 1920. Events at the same tick are ordered by track index, then
  by their order in the track, except that a note off of an earlier note
  goes before the first note on of the tick, as the synth/midi package
  documentation describes. Track 1 also has three mode message sections:
  a chord (60, 64, 67) at 2880 ended by CC 123 at 3360; a chord at 3840
  ended by CC 120 at 4320; and a chord at 4800 with expression (CC 11) set
  to 40, where CC 121 at 5280 resets controllers and the chord ends at its
  note offs at 5760.
- `sequences-format2.mid`: format 2, division 480, two tracks, each its own
  sequence. Track 0 has the 120 bpm tempo, program 0 and a four-note phrase
  (C4, D4, E4, F4) on channel 0. Track 1 has a tempo of 666667 us per quarter
  (90 bpm, rounded to whole microseconds), program 40 and a four-note phrase
  (G4, A4, B4, C5) on channel 0. Each phrase starts a note every 480 ticks
  and each note lasts 384 ticks. Both tracks end at tick 1920. Track 1 starts
  when track 0 ends, and its ticks restart at 0 under its own tempo.
- `smpte-25.mid`: format 0, SMPTE division -25 with 40 ticks per frame (division
  word 0xE728), so the file runs at 1000 ticks per second. One track with four
  notes: C4 (0 to 400), E4 (500 to 1000), G4 (1200 to 1700) and C5 (1800 to
  1900). The end of track is at tick 2000. The file has no tempo event.
- `sysex-gm-reset-format0.mid`: format 0, division 480, 120 bpm. Channel 0 is
  program 19 with CC 7 (volume) at 40 and plays C4 from 0 to 480. A GM System
  On SysEx (F0 7E 7F 09 01 F7) at tick 960 resets the channel. A sequencer
  specific meta (FF 7F 03 00 42 47) at tick 0 and an F7 escape carrying the
  timing clock byte (F7 01 F8) at tick 1200 exercise the reader. C4 plays
  again from 1440 to 1920, and the end of track is at tick 2400.
- `metadata-format1.mid`: format 1, division 480, two tracks. Track 0 is named
  "Metadata test", has the copyright meta "Copyright BeatGlow test fixture",
  the 120 bpm tempo, the text event "text event" at tick 0 and the marker
  "marker A" at tick 960. Track 1 is named "Lead" and is channel 0, program 0,
  with a four-note phrase (C4, D4, E4, G4). Each phrase note lasts 384 ticks
  and starts every 480 ticks. Both tracks end at tick 1920.
- `info-dls.rmi`: RIFF RMID container (206 bytes). The "data" chunk holds a copy
  of a format 0 SMF at 120 bpm: channel 0, program 0, and a three-note phrase
  (C4, E4, G4) with each note lasting 384 ticks, starting every 480 ticks. The
  end of track is at tick 1440. The "LIST" "INFO" chunk holds INAM "RMI test",
  ICOP "Public domain test fixture" and ISFT "gen.py". The embedded "RIFF"
  "DLS " form is an empty placeholder collection: it has only a "colh" chunk
  with cInstruments 0 and a "vers" chunk (1.0.0.0), with no instruments or
  waveforms. Odd-sized chunks are padded to an even length.

## Expected results

Seconds are the tempo map integral: for each segment, ticks times tempo
in microseconds, divided by the division and by 1000000. Seconds are
shown to six decimals. Frames are floor(seconds * 48000), computed from
exact fractions, so the frame column is exact.

### scale-format0.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 0 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|400|0.416667|20000|note off ch0 key 60 C4 vel 64 (track 0)|
|480|0.5|24000|note on ch0 key 62 D4 vel 100 (track 0)|
|880|0.916667|44000|note off ch0 key 62 D4 vel 64 (track 0)|
|960|1|48000|note on ch0 key 64 E4 vel 100 (track 0)|
|1360|1.416667|68000|note off ch0 key 64 E4 vel 64 (track 0)|
|1440|1.5|72000|note on ch0 key 65 F4 vel 100 (track 0)|
|1840|1.916667|92000|note off ch0 key 65 F4 vel 64 (track 0)|
|1920|2|96000|note on ch0 key 67 G4 vel 100 (track 0)|
|2320|2.416667|116000|note off (on vel 0) ch0 key 67 G4 vel 0 (track 0)|
|2400|2.5|120000|note on ch0 key 69 A4 vel 100 (track 0)|
|2800|2.916667|140000|note off (on vel 0) ch0 key 69 A4 vel 0 (track 0)|
|2880|3|144000|note on ch0 key 71 B4 vel 100 (track 0)|
|3280|3.416667|164000|note off (on vel 0) ch0 key 71 B4 vel 0 (track 0)|
|3360|3.5|168000|note on ch0 key 72 C5 vel 100 (track 0)|
|3760|3.916667|188000|note off (on vel 0) ch0 key 72 C5 vel 0 (track 0)|

The end of track is at tick 3840 (4 seconds, frame 192000).

### drums-format1.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 600000 us per quarter (track 0)|
|0|0|0|note on ch9 key 36 C2 vel 100 (track 1)|
|0|0|0|note on ch9 key 42 F#2 vel 100 (track 1)|
|24|0.15|7200|note off ch9 key 36 C2 vel 64 (track 1)|
|24|0.15|7200|note off ch9 key 42 F#2 vel 64 (track 1)|
|48|0.3|14400|note on ch9 key 42 F#2 vel 100 (track 1)|
|72|0.45|21600|note off ch9 key 42 F#2 vel 64 (track 1)|
|96|0.6|28800|note on ch9 key 38 D2 vel 100 (track 1)|
|96|0.6|28800|note on ch9 key 42 F#2 vel 100 (track 1)|
|120|0.75|36000|note off ch9 key 38 D2 vel 64 (track 1)|
|120|0.75|36000|note off ch9 key 42 F#2 vel 64 (track 1)|
|144|0.9|43200|note on ch9 key 42 F#2 vel 100 (track 1)|
|168|1.05|50400|note off ch9 key 42 F#2 vel 64 (track 1)|
|192|1.2|57600|note on ch9 key 36 C2 vel 100 (track 1)|
|192|1.2|57600|note on ch9 key 42 F#2 vel 100 (track 1)|
|216|1.35|64800|note off ch9 key 36 C2 vel 64 (track 1)|
|216|1.35|64800|note off ch9 key 42 F#2 vel 64 (track 1)|
|240|1.5|72000|note on ch9 key 42 F#2 vel 100 (track 1)|
|264|1.65|79200|note off ch9 key 42 F#2 vel 64 (track 1)|
|288|1.8|86400|note on ch9 key 38 D2 vel 100 (track 1)|
|288|1.8|86400|note on ch9 key 42 F#2 vel 100 (track 1)|
|312|1.95|93600|note off ch9 key 38 D2 vel 64 (track 1)|
|312|1.95|93600|note off ch9 key 42 F#2 vel 64 (track 1)|
|336|2.1|100800|note on ch9 key 42 F#2 vel 100 (track 1)|
|360|2.25|108000|note off ch9 key 42 F#2 vel 64 (track 1)|
|384|2.4|115200|note on ch9 key 36 C2 vel 100 (track 1)|
|384|2.4|115200|note on ch9 key 42 F#2 vel 100 (track 1)|
|408|2.55|122400|note off ch9 key 36 C2 vel 64 (track 1)|
|408|2.55|122400|note off ch9 key 42 F#2 vel 64 (track 1)|
|432|2.7|129600|note on ch9 key 42 F#2 vel 100 (track 1)|
|456|2.85|136800|note off ch9 key 42 F#2 vel 64 (track 1)|
|480|3|144000|note on ch9 key 38 D2 vel 100 (track 1)|
|480|3|144000|note on ch9 key 42 F#2 vel 100 (track 1)|
|504|3.15|151200|note off ch9 key 38 D2 vel 64 (track 1)|
|504|3.15|151200|note off ch9 key 42 F#2 vel 64 (track 1)|
|528|3.3|158400|note on ch9 key 42 F#2 vel 100 (track 1)|
|552|3.45|165600|note off ch9 key 42 F#2 vel 64 (track 1)|
|576|3.6|172800|note on ch9 key 36 C2 vel 100 (track 1)|
|576|3.6|172800|note on ch9 key 42 F#2 vel 100 (track 1)|
|600|3.75|180000|note off ch9 key 36 C2 vel 64 (track 1)|
|600|3.75|180000|note off ch9 key 42 F#2 vel 64 (track 1)|
|624|3.9|187200|note on ch9 key 42 F#2 vel 100 (track 1)|
|648|4.05|194400|note off ch9 key 42 F#2 vel 64 (track 1)|
|672|4.2|201600|note on ch9 key 38 D2 vel 100 (track 1)|
|672|4.2|201600|note on ch9 key 42 F#2 vel 100 (track 1)|
|696|4.35|208800|note off ch9 key 38 D2 vel 64 (track 1)|
|696|4.35|208800|note off ch9 key 42 F#2 vel 64 (track 1)|
|720|4.5|216000|note on ch9 key 42 F#2 vel 100 (track 1)|
|744|4.65|223200|note off ch9 key 42 F#2 vel 64 (track 1)|

### tempo-change-format1.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|1920|2|96000|tempo 250000 us per quarter (track 0)|
|3840|3|144000|tempo 1000000 us per quarter (track 0)|
|0|0|0|program change ch0 program 19 (track 1)|
|0|0|0|note on ch0 key 60 C4 vel 80 (track 1)|
|240|0.25|12000|note off ch0 key 60 C4 vel 64 (track 1)|
|960|1|48000|note on ch0 key 60 C4 vel 80 (track 1)|
|1200|1.25|60000|note off ch0 key 60 C4 vel 64 (track 1)|
|1920|2|96000|note on ch0 key 60 C4 vel 80 (track 1)|
|2160|2.125|102000|note off ch0 key 60 C4 vel 64 (track 1)|
|2880|2.5|120000|note on ch0 key 60 C4 vel 80 (track 1)|
|3120|2.625|126000|note off ch0 key 60 C4 vel 64 (track 1)|
|3840|3|144000|note on ch0 key 60 C4 vel 80 (track 1)|
|4080|3.5|168000|note off ch0 key 60 C4 vel 64 (track 1)|
|4800|5|240000|note on ch0 key 60 C4 vel 80 (track 1)|
|5040|5.5|264000|note off ch0 key 60 C4 vel 64 (track 1)|

Both tracks end at tick 5040.

### volume-expression-format0.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 0 (track 0)|
|0|0|0|control change ch0 CC 7 (volume) value 127 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|120|0.125|6000|control change ch0 CC 7 (volume) value 119 (track 0)|
|240|0.25|12000|control change ch0 CC 7 (volume) value 110 (track 0)|
|360|0.375|18000|control change ch0 CC 7 (volume) value 102 (track 0)|
|480|0.5|24000|control change ch0 CC 7 (volume) value 93 (track 0)|
|600|0.625|30000|control change ch0 CC 7 (volume) value 85 (track 0)|
|720|0.75|36000|control change ch0 CC 7 (volume) value 76 (track 0)|
|840|0.875|42000|control change ch0 CC 7 (volume) value 68 (track 0)|
|960|1|48000|control change ch0 CC 7 (volume) value 59 (track 0)|
|1080|1.125|54000|control change ch0 CC 7 (volume) value 51 (track 0)|
|1200|1.25|60000|control change ch0 CC 7 (volume) value 42 (track 0)|
|1320|1.375|66000|control change ch0 CC 7 (volume) value 34 (track 0)|
|1440|1.5|72000|control change ch0 CC 7 (volume) value 25 (track 0)|
|1560|1.625|78000|control change ch0 CC 7 (volume) value 17 (track 0)|
|1680|1.75|84000|control change ch0 CC 7 (volume) value 8 (track 0)|
|1800|1.875|90000|control change ch0 CC 7 (volume) value 0 (track 0)|
|1920|2|96000|note off ch0 key 60 C4 vel 64 (track 0)|
|1920|2|96000|control change ch0 CC 7 (volume) value 127 (track 0)|
|1920|2|96000|control change ch0 CC 11 (expression) value 0 (track 0)|
|1920|2|96000|note on ch0 key 60 C4 vel 100 (track 0)|
|2040|2.125|102000|control change ch0 CC 11 (expression) value 8 (track 0)|
|2160|2.25|108000|control change ch0 CC 11 (expression) value 17 (track 0)|
|2280|2.375|114000|control change ch0 CC 11 (expression) value 25 (track 0)|
|2400|2.5|120000|control change ch0 CC 11 (expression) value 34 (track 0)|
|2520|2.625|126000|control change ch0 CC 11 (expression) value 42 (track 0)|
|2640|2.75|132000|control change ch0 CC 11 (expression) value 51 (track 0)|
|2760|2.875|138000|control change ch0 CC 11 (expression) value 59 (track 0)|
|2880|3|144000|control change ch0 CC 11 (expression) value 68 (track 0)|
|3000|3.125|150000|control change ch0 CC 11 (expression) value 76 (track 0)|
|3120|3.25|156000|control change ch0 CC 11 (expression) value 85 (track 0)|
|3240|3.375|162000|control change ch0 CC 11 (expression) value 93 (track 0)|
|3360|3.5|168000|control change ch0 CC 11 (expression) value 102 (track 0)|
|3480|3.625|174000|control change ch0 CC 11 (expression) value 110 (track 0)|
|3600|3.75|180000|control change ch0 CC 11 (expression) value 119 (track 0)|
|3720|3.875|186000|control change ch0 CC 11 (expression) value 127 (track 0)|
|3840|4|192000|note off ch0 key 60 C4 vel 64 (track 0)|

The end of track is at tick 3840 (4 seconds, frame 192000).

### pan-sweep-format0.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 80 (track 0)|
|0|0|0|control change ch0 CC 10 (pan) value 0 (track 0)|
|0|0|0|note on ch0 key 64 E4 vel 100 (track 0)|
|240|0.25|12000|control change ch0 CC 10 (pan) value 32 (track 0)|
|480|0.5|24000|control change ch0 CC 10 (pan) value 64 (track 0)|
|720|0.75|36000|control change ch0 CC 10 (pan) value 96 (track 0)|
|960|1|48000|control change ch0 CC 10 (pan) value 127 (track 0)|
|1200|1.25|60000|note off ch0 key 64 E4 vel 64 (track 0)|
|1200|1.25|60000|control change ch0 CC 10 (pan) value 0 (track 0)|
|1200|1.25|60000|note on ch0 key 64 E4 vel 100 (track 0)|
|1440|1.5|72000|note off ch0 key 64 E4 vel 64 (track 0)|
|1440|1.5|72000|control change ch0 CC 10 (pan) value 127 (track 0)|
|1440|1.5|72000|note on ch0 key 64 E4 vel 100 (track 0)|
|1680|1.75|84000|note off ch0 key 64 E4 vel 64 (track 0)|

The end of track is at tick 1680 (1.75 seconds, frame 84000).

### sustain-sostenuto-format0.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 0 (track 0)|
|0|0|0|control change ch0 CC 64 (sustain) value 127 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|240|0.25|12000|note off ch0 key 60 C4 vel 64 (track 0)|
|240|0.25|12000|note on ch0 key 64 E4 vel 100 (track 0)|
|480|0.5|24000|note off ch0 key 64 E4 vel 64 (track 0)|
|480|0.5|24000|note on ch0 key 67 G4 vel 100 (track 0)|
|720|0.75|36000|note off ch0 key 67 G4 vel 64 (track 0)|
|960|1|48000|control change ch0 CC 64 (sustain) value 0 (track 0)|
|1920|2|96000|note on ch0 key 60 C4 vel 100 (track 0)|
|2160|2.25|108000|control change ch0 CC 66 (sostenuto) value 127 (track 0)|
|2400|2.5|120000|note off ch0 key 60 C4 vel 64 (track 0)|
|2640|2.75|132000|note on ch0 key 64 E4 vel 100 (track 0)|
|2880|3|144000|note off ch0 key 64 E4 vel 64 (track 0)|
|2880|3|144000|note on ch0 key 67 G4 vel 100 (track 0)|
|3120|3.25|156000|note off ch0 key 67 G4 vel 64 (track 0)|
|3360|3.5|168000|control change ch0 CC 66 (sostenuto) value 0 (track 0)|

The end of track is at tick 3360 (3.5 seconds, frame 168000).

### pitch-bend-format0.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 19 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|480|0.5|24000|pitch bend ch0 value 16383 (track 0)|
|960|1|48000|pitch bend ch0 value 8192 (track 0)|
|1440|1.5|72000|control change ch0 CC 101 (RPN MSB) value 0 (track 0)|
|1440|1.5|72000|control change ch0 CC 100 (RPN LSB) value 0 (track 0)|
|1440|1.5|72000|control change ch0 CC 6 (data entry MSB) value 12 (track 0)|
|1440|1.5|72000|control change ch0 CC 38 (data entry LSB) value 0 (track 0)|
|1440|1.5|72000|control change ch0 CC 101 (RPN MSB) value 127 (track 0)|
|1440|1.5|72000|control change ch0 CC 100 (RPN LSB) value 127 (track 0)|
|1920|2|96000|pitch bend ch0 value 16383 (track 0)|
|2400|2.5|120000|pitch bend ch0 value 0 (track 0)|
|2880|3|144000|note off ch0 key 60 C4 vel 64 (track 0)|
|2880|3|144000|control change ch0 CC 1 (modulation) value 0 (track 0)|
|2880|3|144000|note on ch0 key 64 E4 vel 100 (track 0)|
|3360|3.5|168000|control change ch0 CC 1 (modulation) value 127 (track 0)|
|3840|4|192000|note off ch0 key 64 E4 vel 64 (track 0)|

The end of track is at tick 3840 (4 seconds, frame 192000).

### repeated-notes-format1.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 0 (track 1)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 1)|
|0|0|0|program change ch0 program 0 (track 2)|
|480|0.5|24000|note off ch0 key 60 C4 vel 64 (track 1)|
|480|0.5|24000|note on ch0 key 60 C4 vel 100 (track 2)|
|960|1|48000|note off ch0 key 60 C4 vel 64 (track 2)|
|1440|1.5|72000|note on ch0 key 62 D4 vel 100 (track 2)|
|1920|2|96000|note off ch0 key 62 D4 vel 64 (track 2)|
|1920|2|96000|note on ch0 key 62 D4 vel 100 (track 1)|
|2400|2.5|120000|note off ch0 key 62 D4 vel 64 (track 1)|
|2880|3|144000|note on ch0 key 60 C4 vel 100 (track 1)|
|2880|3|144000|note on ch0 key 64 E4 vel 100 (track 1)|
|2880|3|144000|note on ch0 key 67 G4 vel 100 (track 1)|
|3360|3.5|168000|control change ch0 CC 123 (all notes off) value 0 (track 1)|
|3840|4|192000|note on ch0 key 60 C4 vel 100 (track 1)|
|3840|4|192000|note on ch0 key 64 E4 vel 100 (track 1)|
|3840|4|192000|note on ch0 key 67 G4 vel 100 (track 1)|
|4320|4.5|216000|control change ch0 CC 120 (all sound off) value 0 (track 1)|
|4800|5|240000|control change ch0 CC 11 (expression) value 40 (track 1)|
|4800|5|240000|note on ch0 key 60 C4 vel 100 (track 1)|
|4800|5|240000|note on ch0 key 64 E4 vel 100 (track 1)|
|4800|5|240000|note on ch0 key 67 G4 vel 100 (track 1)|
|5280|5.5|264000|control change ch0 CC 121 (reset all controllers) value 0 (track 1)|
|5760|6|288000|note off ch0 key 60 C4 vel 64 (track 1)|
|5760|6|288000|note off ch0 key 64 E4 vel 64 (track 1)|
|5760|6|288000|note off ch0 key 67 G4 vel 64 (track 1)|

All three tracks end at tick 5760 (6 seconds, frame 288000).

### sequences-format2.mid

Format 2 plays the two sequences one after another. Track 1 starts at 2
seconds (frame 96000), where track 0 ends. Its ticks restart at 0 and use its
own tempo from tick 0.

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 0 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|384|0.4|19200|note off ch0 key 60 C4 vel 64 (track 0)|
|480|0.5|24000|note on ch0 key 62 D4 vel 100 (track 0)|
|864|0.9|43200|note off ch0 key 62 D4 vel 64 (track 0)|
|960|1|48000|note on ch0 key 64 E4 vel 100 (track 0)|
|1344|1.4|67200|note off ch0 key 64 E4 vel 64 (track 0)|
|1440|1.5|72000|note on ch0 key 65 F4 vel 100 (track 0)|
|1824|1.9|91200|note off ch0 key 65 F4 vel 64 (track 0)|
|1920|2|96000|end of track (track 0)|
|0|2|96000|tempo 666667 us per quarter (track 1)|
|0|2|96000|program change ch0 program 40 (track 1)|
|0|2|96000|note on ch0 key 67 G4 vel 100 (track 1)|
|384|2.533334|121600|note off ch0 key 67 G4 vel 64 (track 1)|
|480|2.666667|128000|note on ch0 key 69 A4 vel 100 (track 1)|
|864|3.200001|153600|note off ch0 key 69 A4 vel 64 (track 1)|
|960|3.333334|160000|note on ch0 key 71 B4 vel 100 (track 1)|
|1344|3.866668|185600|note off ch0 key 71 B4 vel 64 (track 1)|
|1440|4.000001|192000|note on ch0 key 72 C5 vel 100 (track 1)|
|1824|4.533335|217600|note off ch0 key 72 C5 vel 64 (track 1)|
|1920|4.666668|224000|end of track (track 1)|

### smpte-25.mid

The division is SMPTE -25 with 40 ticks per frame, so seconds are ticks / 1000.

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|400|0.4|19200|note off ch0 key 60 C4 vel 64 (track 0)|
|500|0.5|24000|note on ch0 key 64 E4 vel 100 (track 0)|
|1000|1|48000|note off ch0 key 64 E4 vel 64 (track 0)|
|1200|1.2|57600|note on ch0 key 67 G4 vel 100 (track 0)|
|1700|1.7|81600|note off ch0 key 67 G4 vel 64 (track 0)|
|1800|1.8|86400|note on ch0 key 72 C5 vel 100 (track 0)|
|1900|1.9|91200|note off ch0 key 72 C5 vel 64 (track 0)|
|2000|2|96000|end of track (track 0)|

### sysex-gm-reset-format0.mid

Before the SysEx, the first note plays as program 19 at CC 7 = 40. The GM
System On at tick 960 resets channel 0 to program 0 and CC 7 to the GM
default of 100, so the second note plays as program 0 at default volume.
The F7 escape (F8 timing clock) changes no state.

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|sequencer-specific FF 7F 03 00 42 47 (track 0)|
|0|0|0|program change ch0 program 19 (track 0)|
|0|0|0|control change ch0 CC 7 (volume) value 40 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|480|0.5|24000|note off ch0 key 60 C4 vel 64 (track 0)|
|960|1|48000|sysex GM System On F0 7E 7F 09 01 F7 (track 0)|
|1200|1.25|60000|sysex escape F7 01 F8 (timing clock, no effect) (track 0)|
|1440|1.5|72000|note on ch0 key 60 C4 vel 100 (track 0)|
|1920|2|96000|note off ch0 key 60 C4 vel 64 (track 0)|
|2400|2.5|120000|end of track (track 0)|

### metadata-format1.mid

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|track name "Metadata test" (track 0)|
|0|0|0|copyright "Copyright BeatGlow test fixture" (track 0)|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|text "text event" (track 0)|
|0|0|0|track name "Lead" (track 1)|
|0|0|0|program change ch0 program 0 (track 1)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 1)|
|384|0.4|19200|note off ch0 key 60 C4 vel 64 (track 1)|
|480|0.5|24000|note on ch0 key 62 D4 vel 100 (track 1)|
|864|0.9|43200|note off ch0 key 62 D4 vel 64 (track 1)|
|960|1|48000|marker "marker A" (track 0)|
|960|1|48000|note on ch0 key 64 E4 vel 100 (track 1)|
|1344|1.4|67200|note off ch0 key 64 E4 vel 64 (track 1)|
|1440|1.5|72000|note on ch0 key 67 G4 vel 100 (track 1)|
|1824|1.9|91200|note off ch0 key 67 G4 vel 64 (track 1)|
|1920|2|96000|end of track (track 0)|
|1920|2|96000|end of track (track 1)|

### info-dls.rmi

The table covers the SMF in the "data" chunk. The INFO strings and the empty
DLS placeholder have no timing.

|tick|seconds|frame|event|
|---|---|---|---|
|0|0|0|tempo 500000 us per quarter (track 0)|
|0|0|0|program change ch0 program 0 (track 0)|
|0|0|0|note on ch0 key 60 C4 vel 100 (track 0)|
|384|0.4|19200|note off ch0 key 60 C4 vel 64 (track 0)|
|480|0.5|24000|note on ch0 key 64 E4 vel 100 (track 0)|
|864|0.9|43200|note off ch0 key 64 E4 vel 64 (track 0)|
|960|1|48000|note on ch0 key 67 G4 vel 100 (track 0)|
|1344|1.4|67200|note off ch0 key 67 G4 vel 64 (track 0)|
|1440|1.5|72000|end of track (track 0)|
