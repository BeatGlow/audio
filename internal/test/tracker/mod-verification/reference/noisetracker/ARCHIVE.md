# Archival NoiseTracker 2 verification

Pex "Mahoney" Tufvesson identifies six tunes from the NoiseTracker 2.0
release and one from its demo on [his download page][author]. His original
[module collection][archive] has SHA-256
`19305d7bc2ac3b780f6ef3bf96e694b09e7d7e7d67a1e2aacdde35158b4b6769`.
All seven files carry `M.K.`. The verifier selects the NoiseTracker 2 dialect
explicitly and plays the archived bytes as published. The registered
decoder's `N.T.` selection was also checked with a scratch copy of
`blue damage.mod` whose signature was changed to `N.T.`. At 48 kHz, `ba info`
reported MOD and `ba transcode` produced the same 2,153,828 frames of stereo
16-bit PCM as the explicit NoiseTracker replay of the archived file.

## Results

All seven songs matched the original NoiseTracker 2.0 NormalReplay V1.1 at
44.1 kHz and 48 kHz. The comparison covered 53,858 musical ticks per rate,
including order, row, tick, speed, and the period and volume registers on
all four Paula channels. BeatGlow's tick frames and EOF positions matched the
PAL field schedule. The original player then returned to the header's restart
order. Rendering in blocks of 113 and 1024 frames produced identical PCM
digests and tick traces. The 68000 reference observes registers.

| Archive member | Restart order | Ticks | EOF frames at 44.1 kHz | EOF frames at 48 kHz |
| --- | ---: | ---: | ---: | ---: |
| `blue damage.mod` | 0 | 2240 | 1978829 | 2153828 |
| `falconstruck.mod` | 1 | 6528 | 5766875 | 6276871 |
| `golvmopp.mod` | 1 | 4704 | 4155542 | 4523039 |
| `gommolassmot iii.mod` | 0 | 7746 | 6842864 | 7448015 |
| `heropop ii.mod` | 6 | 11712 | 10346453 | 11261446 |
| `infinite work.mod` | 0 | 11904 | 10516067 | 11446060 |
| `peggy go home.mod` | 0 | 9024 | 7971857 | 8676851 |

The seven extracted files have these SHA-256 digests.

```text
e250bd643b52f4b163b5303cd45918ec5df42070bc642ff945c14de111eb5ff7  blue damage.mod
06cef677dba489c4673c3eb4da871c298ee367c54a3b43edb31409ea36bd9760  falconstruck.mod
2631b1f6f642338c05ec891855f9e2c62515fcb4e4306eddbd30f4614fd869aa  golvmopp.mod
ab0f0dbc8f075916f352bf52753df6653491579be7695a032e9ee0b258241cfd  gommolassmot iii.mod
5c590f3eb52ef64a4c50f8adc254cffda06d5bf6e3f5557dc59df08b3ce9974b  heropop ii.mod
f14235564b33de1c86a08bc9517d8b0e8da6845d1e06afd109ffdff578e9c875  infinite work.mod
ebc6ec459b2c94fc4a3dbe47bec0f11b6e6bfa3de0b0cb41b44c856f5e56b630  peggy go home.mod
```

## Reproduce the comparison

Extract the matching members from the collection's `NoiseTracker_v20` and
`NoiseTracker_v20demo` directories into the task's scratch directory.
Build the original player and `run-original` using the [reference recipe](README.md).
Then run the following from this directory. The musical tick count comes
from the results table, and the original capture includes the initial five
silent interrupts and the first tick of the restart row.

```sh
TMPDIR=/Volumes/External/tmp CGO_ENABLED=0 go build \
    -o "$scratch/capture-archive" capture-archive.go
song="$scratch/falconstruck.mod"
"$scratch/run-original" "$scratch/trace-original.bin" "$song" 6534 \
    --all-channels > "$scratch/original.csv"
for rate in 44100 48000; do
    for block in 113 1024; do
        "$scratch/capture-archive" -rate "$rate" -block "$block" "$song" \
            > "$scratch/beatglow-$rate-$block.csv" \
            2> "$scratch/beatglow-$rate-$block.log"
    done
    cmp "$scratch/beatglow-$rate-113.csv" "$scratch/beatglow-$rate-1024.csv"
    cmp "$scratch/beatglow-$rate-113.log" "$scratch/beatglow-$rate-1024.log"
    python3 compare-archive.py "$scratch/original.csv" \
        "$scratch/beatglow-$rate-113.csv" "$scratch/beatglow-$rate-113.log" "$rate" 1
done
```

[author]: https://livet.se/mahoney/download.php
[archive]: https://livet.se/mahoney/zip-collections/Mahoney_complete_mod-collection_14thOct2006.zip
