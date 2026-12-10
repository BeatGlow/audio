package sf2

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/codec/vorbis"  // Registers the Vorbis decoder.
	_ "github.com/BeatGlow/audio/media/container/ogg" // Registers the Ogg demuxer.
)

const (
	// sampleTypeCompressed marks an SF3 sample whose smpl bytes are a
	// complete Ogg Vorbis stream.
	sampleTypeCompressed = 0x10

	// framesPerByte caps the decoded frames of one compressed sample by its
	// compressed size. Real material takes 4 to 5 frames per byte on
	// average, and the quietest sample of MS General 0.1 reaches 109, so
	// this leaves a margin.
	framesPerByte = 512
	// compressedBudgetPerByte caps the decoded frames of all compressed
	// samples together by the size of the smpl chunk. FluidR3Mono_GM.sf3
	// decodes to about four frames per smpl byte and MS General 0.1 to 4.6.
	compressedBudgetPerByte = 8
	// maxEmptyReads ends a stream whose decoder keeps returning no frames.
	maxEmptyReads = 1024
	// minSampleFrames lets a tiny stream, which still carries its headers,
	// decode to something.
	minSampleFrames = 1 << 16
)

// errBudget marks a decode that exceeded the budget of the whole bank. It
// fails Load; any other decode error leaves only its sample empty.
var errBudget = errors.New("budget exceeded")

// oggJob is one compressed sample range to decode.
type oggJob struct {
	data     []byte
	frames   []float32
	rate     int
	err      error
	maxFrame int
}

// decodeOggJobs decodes the jobs with a bounded worker pool. The decoded
// frames of all jobs together stay within budget, so a hostile file cannot
// multiply its size. A job that fails keeps its error and no frames; only
// exceeding the budget stops the others and is returned.
func decodeOggJobs(jobs []*oggJob, budget int64) error {
	if len(jobs) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var total atomic.Int64
	next := make(chan *oggJob)
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				j.frames, j.rate, j.err = decodeOgg(ctx, j.data, j.maxFrame, &total, budget)
				if errors.Is(j.err, errBudget) {
					cancel()
				}
			}
		}()
	}
	for _, j := range jobs {
		next <- j
	}
	close(next)
	wg.Wait()
	for _, j := range jobs {
		if errors.Is(j.err, errBudget) {
			return j.err
		}
	}
	return nil
}

// decodeOgg decodes the first channel of an Ogg Vorbis stream to float32.
// It stops with an error once the sample exceeds maxFrames or the shared
// total exceeds budget.
func decodeOgg(ctx context.Context, data []byte, maxFrames int, total *atomic.Int64, budget int64) (out []float32, rate int, err error) {
	defer func() {
		// The decoder reads untrusted data; a bug there must not take down
		// the loader.
		if r := recover(); r != nil {
			out, rate, err = nil, 0, errf("Ogg Vorbis decoder failed: %v", r)
		}
	}()
	if !isVorbis(data) {
		return nil, 0, errf("compressed sample is not an Ogg Vorbis stream")
	}
	rd, err := media.NewReader[float32](ctx, bytes.NewReader(data))
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, errf("compressed sample: %v", err)
	}
	defer func() { _ = rd.Close() }()
	f := rd.PCMFormat()
	if len(f.Layout) == 0 {
		return nil, 0, errf("compressed sample has no channels")
	}
	scratch := make(audio.Buffer[float32], len(f.Layout))
	for i := range scratch {
		scratch[i] = make([]float32, 4096)
	}
	empty := 0
	for {
		n, err := rd.ReadFrames(scratch)
		if n > 0 {
			if len(out)+n > maxFrames {
				return nil, 0, errf("compressed sample decodes to more than %d frames", maxFrames)
			}
			if total.Add(int64(n)) > budget {
				return nil, 0, fmt.Errorf("%w: %w: compressed samples decode to more than %d frames", ErrFormat, errBudget, budget)
			}
			for _, v := range scratch[0][:n] {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					v = 0
				}
				out = append(out, v)
			}
		}
		if errors.Is(err, io.EOF) {
			return out, f.RateHz, nil
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			return nil, 0, errf("compressed sample: %v", err)
		}
		if n == 0 {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			if empty++; empty > maxEmptyReads {
				return nil, 0, errf("compressed sample makes no progress")
			}
		} else {
			empty = 0
		}
	}
}

// isVorbis reports whether data starts with an Ogg page whose first packet
// is a Vorbis identification header.
func isVorbis(data []byte) bool {
	if len(data) < 27 || string(data[:4]) != "OggS" {
		return false
	}
	off := 27 + int(data[26])
	return len(data) >= off+7 && string(data[off:off+7]) == "\x01vorbis"
}
