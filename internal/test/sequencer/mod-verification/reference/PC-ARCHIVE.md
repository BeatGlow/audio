# PC MOD archive verification

The PC profile is compared with libopenmpt 0.8.10 (release r25841) using its
linear software mixer and automatic MOD detection. [Build the pinned reference
renderer](README.md) before generating the captures.

| Song | Source file in the local corpus | Reference stem | Signature |
| --- | --- | --- | --- |
| [Orkidea][orkidea] | modarchive-200783.mod | modarchive-200783 | 4CHN |
| [Serenity][serenity] | modarchive-184754.mod | 184754 | 6CHN |
| [Forever Young][forever-young] | modarchive-42764.mod | modarchive-42764 | 8CHN |
| [Moon Trip][moon-trip] | st3-Moon Trip.mod | moon | 8CHN |
| [Demian][demian] | modarchive-171872.mod | modarchive-171872 | 12CH |
| [DREAMS_.MOD][dreams] | tt-dreams.mod | dreams | 16CH |
| [Thrones][thrones] | 32ch-modarchive-172293.mod | thrones | 32CH |

Download the five Mod Archive files from their entries and save them under the
names shown above. Extract `Scream Tracker 3 MOD/Moon Trip.mod` from the linked
Scream Tracker 3 MOD collection. The module credits MooG/InFiNy and is dated
1995. Extract `DREAMS_.MOD` from the original TakeTracker 0.72 beta
distribution. The verifier checks the SHA-256 of every module against
[the corpus pins](../pc_archive.go). Keep the source files and captures local.

Set `corpus`, `captures`, and `openmpt_bin` to the input directory, capture
directory, and pinned renderer. Use 600 seconds as an upper bound so every
reference render can reach EOF.

```sh
mkdir -p "$captures"
while IFS='|' read -r file stem; do
    for rate in 44100 48000; do
        "$openmpt_bin" "$rate" 600 linear 0 "$corpus/$file" \
            "$captures/$stem-$rate.csv" "$captures/$stem-$rate.raw" || exit
    done
done <<'FILES'
modarchive-200783.mod|modarchive-200783
modarchive-184754.mod|184754
modarchive-42764.mod|modarchive-42764
st3-Moon Trip.mod|moon
modarchive-171872.mod|modarchive-171872
tt-dreams.mod|dreams
32ch-modarchive-172293.mod|thrones
FILES

CGO_ENABLED=0 go run ./internal/test/sequencer/mod-verification \
    -pc-archive -corpus "$corpus" -openmpt-linear "$captures" -seconds 600
```

The check requires EOF at the exact reference frame and every row anchor to
match in order, row, and output frame. It compares raw stereo PCM at the same
frame indices, with no delay correction or per-window alignment. Each
quarter-second window must have RMS error at most 0.025 and peak error at most
0.30. Windows with reference RMS of at least 0.01 also require correlation of
at least 0.94. These are the existing MOD verification tolerances. The report
includes whole-song metrics and the highest-RMS window. If EOF differs, it
still measures the shared PCM prefix for diagnosis and exits with an error.

All seven songs passed through EOF at both rates, with the same 10,382
row boundaries per rate. The largest window RMS error was 0.01246 in
Forever Young at 38.750 seconds, with a window correlation of 0.9941.

The software profile uses the classic MOD tempo clock, an extended note
range, LRRL stereo panning and linear software mixing. It recognizes the
7-bit `8xx` convention and `E8x` panning. Decoder fixtures exercise `xxCN`
as an alternate signature for the same interleaved pattern layout. The
archival corpus uses `xCHN` and `xxCH` files. Changing only the four
signature bytes in a local copy of Thrones from `32CH` to `32CN` produced
byte-identical full-song WAVs through the CLI at both rates. Amiga LED
filtering and loop-byte inversion are outside the PC software profile.

Original DOS Scream Tracker 3.21 loaded Moon Trip as `MOD8` and reached
the first loop after the same 320 displayed rows as the software comparison.
DOSBox's host-clock audio tap gave different capture durations on repeated
runs. OpenMPT supplies the deterministic 38.400-second stereo reference at
both rates. The original TakeTracker 0.72 beta program sets the Gravis
UltraSound mixer to 16 voices and centers voices 5 through 16 in DREAMS_.MOD.
Its hardware output also follows a different timer. These original player
observations document why the software profile has its own comparison.

[orkidea]: https://modarchive.org/index.php?request=view_by_moduleid&query=200783
[serenity]: https://modarchive.org/index.php?request=view_by_moduleid&query=184754
[forever-young]: https://modarchive.org/index.php?request=view_by_moduleid&query=42764
[moon-trip]: https://files.nostalgicplayer.dk/format/screamtracker3mod/ScreamTracker3MOD.zip
[demian]: https://modarchive.org/index.php?request=view_by_moduleid&query=171872
[dreams]: https://ftp.modland.com/pub/software/trackers/DOS/TakeTracker/Taketracker%20v0.72%20beta.rar
[thrones]: https://modarchive.org/index.php?request=view_by_moduleid&query=172293
