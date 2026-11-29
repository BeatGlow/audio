// Package verify streams tracker renders and produces comparable PCM and tick records.
package verify

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"

	"github.com/BeatGlow/audio/tracker"
)

// Tick is one emitted tick at an absolute output frame.
type Tick struct {
	Frame                      int64
	Order, Pattern, Row, Index int
}

// Replay is a factory for independent deterministic replay passes.
type Replay func() (tracker.Replay, tracker.ReplayConfig[float32], error)

// Locate translates a player's order index to a native order and pattern.
type Locate func(order int) (nativeOrder int, pattern int)

type observer struct {
	tracker.Replay
	locate Locate
	ticks  []Tick
	rows   map[[2]int]struct{}
}

var errLoopBoundary = errors.New("first traversal of song loop ended")

func (r *observer) StepTick(ctx *tracker.TickContext) error {
	pos := ctx.Position()
	order, pattern := r.locate(pos.Order)
	if r.rows != nil && pos.Tick == 0 && ctx.RowRepeat() == 0 {
		row := [2]int{order, pos.Row}
		if _, seen := r.rows[row]; seen {
			return errLoopBoundary
		}
		r.rows[row] = struct{}{}
	}
	r.ticks = append(r.ticks, Tick{
		ctx.Frame(),
		order,
		pattern,
		pos.Row,
		pos.Tick,
	})
	return r.Replay.StepTick(ctx)
}

// Result records a bounded render. End is true when the player reached EOF.
type Result struct {
	Frames int
	End    bool
	Loop   bool
	PCM    [32]byte
	Ticks  []Tick
}

// Same compares both the traced events and the exact PCM sample digest.
func (r Result) Same(other Result) bool {
	return r.Frames == other.Frames && r.End == other.End && r.Loop == other.Loop && r.PCM == other.PCM && slices.Equal(r.Ticks, other.Ticks)
}

// Render plays one pass, stopping at EOF or the explicit output frame bound.
// inspect can compare each rendered block without buffering the entire song.
func Render(factory Replay, locate Locate, rate, readSize, limit int, inspect func(audio.Buffer[float32]) error) (Result, error) {
	return render(factory, locate, rate, readSize, limit, false, inspect)
}

// RenderFirstPass stops at EOF or after one traversal of a song loop.
// Use it for formats without finite loops that revisit the same order and row.
func RenderFirstPass(factory Replay, locate Locate, rate, readSize, limit int, inspect func(audio.Buffer[float32]) error) (Result, error) {
	return render(factory, locate, rate, readSize, limit, true, inspect)
}

func render(factory Replay, locate Locate, rate, readSize, limit int, stopAtLoop bool, inspect func(audio.Buffer[float32]) error) (Result, error) {
	replay, config, err := factory()
	if err != nil {
		return Result{}, err
	}
	r := &observer{
		Replay: replay,
		locate: locate,
	}
	if stopAtLoop {
		r.rows = make(map[[2]int]struct{})
	}
	player, err := tracker.NewReplayPlayer(audio.Format{
		RateHz: rate,
		Layout: audio.Layout{
			audio.FrontLeft,
			audio.FrontRight,
		},
		Encoding: audio.Encoding{
			Kind: audio.FloatPCM,
			Bits: 32,
		},
	}, r, config)
	if err != nil {
		return Result{}, err
	}
	left, right := make([]float32, readSize), make([]float32, readSize)
	encoded := make([]byte, readSize*8)
	digest := sha256.New()
	result := Result{}
	for result.Frames < limit {
		size := min(readSize, limit-result.Frames)
		block := audio.Buffer[float32]{left[:size], right[:size]}
		n, readErr := player.ReadFrames(block)
		if inspect != nil && n > 0 {
			if err := inspect(audio.Buffer[float32]{left[:n], right[:n]}); err != nil {
				return Result{}, err
			}
		}
		for i := range n {
			binary.LittleEndian.PutUint32(encoded[8*i:], math.Float32bits(left[i]))
			binary.LittleEndian.PutUint32(encoded[8*i+4:], math.Float32bits(right[i]))
		}
		_, _ = digest.Write(encoded[:n*8])
		result.Frames += n
		if readErr != nil {
			switch {
			case errors.Is(readErr, io.EOF):
				result.End = true
			case errors.Is(readErr, errLoopBoundary):
				result.Loop = true
			default:
				return Result{}, readErr
			}
			break
		}
		if n == 0 {
			return Result{}, fmt.Errorf("tracker returned no frames at frame %d", result.Frames)
		}
	}
	result.Ticks, result.PCM = r.ticks, [32]byte(digest.Sum(nil))
	return result, nil
}
