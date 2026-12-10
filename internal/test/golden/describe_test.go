package golden_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
)

const (
	// readChunk is deliberately unrelated to any codec block size.
	readChunk = 1021
	// frameCap stops a decoder that never ends.
	frameCap = 40 << 20
	// Streams longer than longStream frames, in practice tracker modules, are
	// decoded in full only once. Converted, resampled and damaged variants
	// stop after longStream frames, and seek tails after longTail frames.
	// Such results end in "limit".
	longStream = 1 << 19
	longTail   = 1 << 16
)

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// pcm accumulates decoded audio until the first error.
type pcm struct {
	frames int
	data   []byte
	values [][]float64
	end    string
}

func (p *pcm) add(b block) {
	p.frames += b.frames
	p.data = append(p.data, b.data...)
	if b.values != nil {
		if p.values == nil {
			p.values = make([][]float64, len(b.values))
		}
		for ch := range b.values {
			p.values[ch] = append(p.values[ch], b.values[ch]...)
		}
	}
}

func drain(s stream) pcm { return drainUpTo(s, frameCap) }

// drainUpTo decodes until the first error or until limit frames arrived.
func drainUpTo(s stream, limit int) pcm {
	var out pcm
	for {
		b, err := s.read(min(readChunk, limit-out.frames))
		out.add(b)
		switch {
		case err != nil:
			out.end = api.errorClasses(err)
			return out
		case b.frames == 0:
			out.end = "stalled"
			return out
		case out.frames >= limit:
			out.end = "limit"
			return out
		}
	}
}

func drainBlocks(s stream) pcm {
	var out pcm
	for {
		b, err := s.next()
		out.add(b)
		switch {
		case err != nil:
			out.end = api.errorClasses(err)
			return out
		case b.frames == 0:
			out.end = "stalled"
			return out
		case out.frames > frameCap:
			out.end = "frame-cap"
			return out
		}
	}
}

func (p pcm) summary() string {
	return fmt.Sprintf("frames=%d end=%s sha256=%s", p.frames, p.end, digest(p.data))
}

func recordPCM(r *record, prefix string, p pcm) {
	r.set(prefix+".frames", p.frames)
	r.set(prefix+".end", p.end)
	r.set(prefix+".sha256", digest(p.data))
	for ch, plane := range p.values {
		var square, peak, sum float64
		var special int
		for _, v := range plane {
			if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e6 {
				special++
				continue
			}
			square += v * v
			sum += v
			peak = max(peak, math.Abs(v))
		}
		n := float64(max(1, len(plane)))
		r.set(fmt.Sprintf("%s.ch%d.stats", prefix, ch),
			fmt.Sprintf("%.7f %.7f %.7f %d", math.Sqrt(square/n), peak, sum/n, special))
	}
}

func formatString(f pcmFormat) string {
	return fmt.Sprintf("rate=%d channels=%d layout=%s encoding=%s%d",
		f.rate, f.channels, strings.Join(f.layout, ","), f.kind, f.bits)
}

func recordDescription(r *record, prefix string, d description) {
	r.set(prefix+".decoder", fmt.Sprintf("%q", d.decoder))
	r.set(prefix+".format", formatString(d.format))
	r.set(prefix+".can-seek", d.canSeek)
	frames, duration := "unavailable", "unavailable"
	if d.canCount {
		frames = "unknown"
		if d.hasCount {
			frames = fmt.Sprint(d.frameCount)
		}
	}
	if d.hasDuration {
		duration = fmt.Sprintf("%dns", d.durationNS)
	}
	r.set(prefix+".frame-count", frames)
	r.set(prefix+".duration", duration)
}

func recordMetadata(r *record, prefix string, m metadata) {
	r.set(prefix+".tags", len(m.tags))
	for i, f := range m.tags {
		normalized := "none"
		if f.hasNormalized {
			normalized = fmt.Sprintf("%q", f.normalized)
		}
		r.set(fmt.Sprintf("%s.tag%03d", prefix, i), fmt.Sprintf(
			"namespace=%q name=%q qualifier=%q values=%s normalized=%s language=%q locale=%d scope=%s key=%s",
			f.namespace, f.name, f.qualifier, clip(fmt.Sprintf("%q", f.values)), clip(normalized),
			f.language, f.locale, f.scope, f.key))
	}
	for _, c := range m.canonical {
		r.set(prefix+".key."+c[0], clip(c[1]))
	}
	r.set(prefix+".artwork", len(m.artwork))
	for i, a := range m.artwork {
		r.set(fmt.Sprintf("%s.art%02d", prefix, i), fmt.Sprintf(
			"mime=%q role=%s description=%q size=%d bytes=%d sha256=%s error=%q",
			a.mime, a.role, a.description, a.size, len(a.content), digest(a.content), a.err))
	}
}

// clip keeps long tag values readable while still pinning their content.
func clip(text string) string {
	if len(text) <= 200 {
		return text
	}
	return fmt.Sprintf("long(bytes=%d sha256=%s)", len(text), digest([]byte(text)))
}

func recordUpdates(r *record, prefix string, updates []update) {
	r.set(prefix+".count", len(updates))
	for i, u := range updates {
		key := fmt.Sprintf("%s.%02d", prefix, i)
		r.set(key+".at", fmt.Sprintf("frame=%d exact=%t", u.frame, u.exact))
		recordMetadata(r, key, u.metadata)
	}
}

// openOutcome decodes everything and returns a one line result.
func openOutcome(ctx context.Context, in source, options openOptions) string {
	s, err := api.open(ctx, in, options)
	if err != nil {
		return "open-error=" + api.errorClasses(err)
	}
	d := s.describe()
	p := drainUpTo(s, longStream)
	closed := api.errorClasses(s.close())
	return fmt.Sprintf("decoder=%q rate=%d channels=%d %s%d count=%s %s close=%s",
		d.decoder, d.format.rate, d.format.channels, d.format.kind, d.format.bits,
		countString(d), p.summary(), closed)
}

func countString(d description) string {
	switch {
	case !d.canCount:
		return "unavailable"
	case !d.hasCount:
		return "unknown"
	default:
		return fmt.Sprint(d.frameCount)
	}
}

// readOnce reports the result of one more read.
func readOnce(s stream) string {
	b, err := s.read(16)
	return fmt.Sprintf("frames=%d error=%s", b.frames, api.errorClasses(err))
}
