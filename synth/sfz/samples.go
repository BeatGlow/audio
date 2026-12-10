package sfz

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/synth"
)

// sampleEntry is the cached result of one sample file.
type sampleEntry struct {
	index int // into the wavetable; valid when err is nil.
	right int // the right channel of a stereo file, -1 for the others.
	err   error

	// The file's own sampler data, with loops in frames, or nil.
	sampler *media.SamplerInfo
}

// errLimit is a failure that ends the load instead of skipping regions.
var errLimit = errors.New("limit")

// sample decodes the sample file name, once. The entry holds the index of
// the sample, and for a stereo file the index of its right channel (the
// sample is then the left one), otherwise -1. A failure is cached; an error
// that wraps errLimit must end the load.
func (l *loader) sample(name string) sampleEntry {
	if e, ok := l.samples[name]; ok {
		return e
	}
	e := l.decode(name)
	l.samples[name] = e
	return e
}

// resolve finds name in the file system, ignoring case when the exact name
// does not exist. The name must be a clean slash separated path.
func (l *loader) resolve(name string) (string, error) {
	if !fs.ValidPath(name) {
		return "", fs.ErrNotExist
	}
	if _, err := fs.Stat(l.fsys, name); err == nil {
		return name, nil
	}
	dir := "."
	for part := range strings.SplitSeq(name, "/") {
		entries, err := fs.ReadDir(l.fsys, dir)
		if err != nil {
			return "", fs.ErrNotExist
		}
		found := ""
		for _, e := range entries {
			if e.Name() == part {
				found = part
				break
			}
			if found == "" && strings.EqualFold(e.Name(), part) {
				found = e.Name()
			}
		}
		if found == "" {
			return "", fs.ErrNotExist
		}
		dir = path.Join(dir, found)
	}
	return dir, nil
}

// decode reads the audio file as float32: a mono file as one sample, a
// stereo file as two (left and right), and a file with more channels
// averaged to one.
func (l *loader) decode(name string) sampleEntry {
	e := sampleEntry{right: -1}
	e.index, e.right, e.sampler, e.err = l.decodeFile(name)
	return e
}

// fileSampler reads the sampler data, such as a WAVE smpl loop, of a file
// that can seek, and rewinds it. It returns nil for a file that cannot seek.
func fileSampler(ctx context.Context, f fs.File) (*media.SamplerInfo, int) {
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		return nil, 0
	}
	info, err := media.Probe(ctx, rs)
	if _, serr := rs.Seek(0, io.SeekStart); err != nil || serr != nil || len(info.Streams) == 0 {
		return nil, 0
	}
	return info.Streams[0].Sampler, info.Streams[0].TimeBase
}

// framesSampler converts the loops of s from ticks of timeBase to frames at
// rate, keeping those that end after they start.
func framesSampler(s *media.SamplerInfo, timeBase, rate int) *media.SamplerInfo {
	if s == nil {
		return nil
	}
	out := &media.SamplerInfo{UnityNote: s.UnityNote}
	for _, loop := range s.Loops {
		if timeBase > 0 && timeBase != rate {
			loop.Start = loop.Start * int64(rate) / int64(timeBase)
			loop.End = loop.End * int64(rate) / int64(timeBase)
		}
		if loop.Start >= 0 && loop.End > loop.Start {
			out.Loops = append(out.Loops, loop)
		}
	}
	return out
}

func (l *loader) decodeFile(name string) (idx, right int, sampler *media.SamplerInfo, err error) {
	real, err := l.resolve(name)
	if err != nil {
		return 0, -1, nil, err
	}
	f, err := l.fsys.Open(real)
	if err != nil {
		return 0, -1, nil, err
	}
	defer func() { _ = f.Close() }()
	ctx := l.opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	sampler, timeBase := fileSampler(ctx, f)
	rd, err := media.NewReader[float32](ctx, f)
	if err != nil {
		return 0, -1, nil, err
	}
	defer func() { _ = rd.Close() }()

	format := rd.PCMFormat()
	channels := len(format.Layout)
	if channels == 0 || format.RateHz <= 0 {
		return 0, -1, nil, errors.New("no audio format")
	}
	scratch := make(audio.Buffer[float32], channels)
	for i := range scratch {
		scratch[i] = make([]float32, 4096)
	}
	// data[0] is the mono mix or the left channel, data[1] the right one.
	stereo := channels == 2
	var data [2][]float32
	for idle := 0; ; {
		n, err := rd.ReadFrames(scratch)
		if l.frames+len(data[0])+len(data[1])+n*channels > l.opts.MaxSampleFrames {
			return 0, -1, nil, errf("%w: samples exceed %d frames", errLimit, l.opts.MaxSampleFrames)
		}
		for i := range n {
			switch {
			case channels == 1:
				data[0] = append(data[0], scratch[0][i])
			case stereo:
				data[0] = append(data[0], scratch[0][i])
				data[1] = append(data[1], scratch[1][i])
			default:
				var sum float32
				for c := range channels {
					sum += scratch[c][i]
				}
				data[0] = append(data[0], sum/float32(channels))
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, -1, nil, err
		}
		if n == 0 {
			if idle++; idle > 1000 {
				return 0, -1, nil, errors.New("decoder makes no progress")
			}
		} else {
			idle = 0
		}
	}
	l.frames += len(data[0]) + len(data[1])
	sampler = framesSampler(sampler, timeBase, format.RateHz)
	left := synth.SampleData{Name: name, Data: data[0], RateHz: format.RateHz}
	if !stereo {
		l.wt.Samples = append(l.wt.Samples, left)
		return len(l.wt.Samples) - 1, -1, sampler, nil
	}
	left.Name = name + " (left)"
	l.wt.Samples = append(l.wt.Samples, left,
		synth.SampleData{Name: name + " (right)", Data: data[1], RateHz: format.RateHz})
	return len(l.wt.Samples) - 2, len(l.wt.Samples) - 1, sampler, nil
}
