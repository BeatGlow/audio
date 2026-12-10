# Benchmarks

Each benchmark emulates one PAL second (985248 cycles).

Machines:

- Raspberry Pi 4 (Cortex-A72), linux/arm64, cross-compiled test binary pinned with `taskset -c 3` and `nice -n 19`. Background load was 1 to 2.
- Intel N100 (cida), go1.27.4 in the CI image under Podman, linux/amd64.

Commands, from the repository root. Base is the commit with the golden test and the benchmarks only (cc27bbc1):

```sh
go test -run '^$' -bench . -count=10 ./media/sequencer/sid/internal/sid > bench.txt
go test -run '^$' -bench . -count=10 -tags purego ./media/sequencer/sid/internal/sid > bench-go.txt
benchstat base=bench-base.txt final=bench.txt
```

Pi: `GOOS=linux GOARCH=arm64 go test -c -o sid.test ./media/sequencer/sid/internal/sid`, then `nice -n 19 taskset -c 3 ./sid.test -test.run '^$' -test.bench . -test.count 10`.

All benchmarks report 0 allocs/op. `TestOutputGolden`, `TestJumpEqualsStep` and the other property tests pass with and without `-tags purego`.

## Results

Base against final (benchstat, n=10, all p=0.000).

|Benchmark|Pi base|Pi final|Pi delta|N100 base|N100 final|N100 delta|
|---|---|---|---|---|---|---|
|ClockSecondAllVoices|257.8us|44.6us|-82.7%|100.0us|15.6us|-84.5%|
|ClockSecondNoiseSync|361.9us|326.0us|-9.9%|116.9us|113.6us|-2.8%|
|OutputSecond|157.0ms|4.96ms|-96.8%|51.1ms|1.23ms|-97.6%|
|OutputSecondNoiseSync|192.8ms|6.61ms|-96.6%|62.9ms|1.91ms|-97.0%|
|OutputSecondCombined|276.2ms|12.85ms|-95.4%|93.8ms|3.69ms|-96.1%|

## Assembly against the pure Go build

Same final code, `-tags purego` against the default build.

|Benchmark|Pi|N100|
|---|---|---|
|OutputSecond|-61.2%|-74.8%|
|OutputSecondNoiseSync|-48.7%|-60.9%|
|OutputSecondCombined|-41.9%|-53.6%|
|Clock benchmarks|~|~|

The kernels are faster on both hosts.

## Emulated seconds per wall second

|Benchmark|Pi 4|N100|
|---|---|---|
|Output (base)|6.4|19.6|
|OutputSecond|202|811|
|OutputSecondNoiseSync|151|522|
|OutputSecondCombined|78|271|
|ClockSecondAllVoices|22400|64300|
|ClockSecondNoiseSync|3070|8800|

On the Pi, Output for three voices now costs 0.5% of real time (6% for combined noise), down from 16%.
