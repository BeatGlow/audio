package synth

// Stereo regions: a region with Region.Stereo plays two mono voices, the
// left and the right channel of a stereo sample, mixed by Region.Width.
// With the width w, the left voice (spread -w) plays (1+w)/2 into the left
// output and (1-w)/2 into the right one, and the right voice (spread w) the
// reverse, so 1 keeps the channels apart, 0 is the mono mix in both and -1
// swaps them. The pan, with CC 10 and its modulators, then scales the left
// and right outputs by the gains of a mono voice at that pan, as a balance:
// at the centre each channel plays at the level of a centred mono sample.
//
// The two voices share the note on: one wtDraw (so one set of random draws,
// one delay and one start offset), one stamp (which also seeds the sample
// and hold LFOs of their modulators alike), and so the same release, cut
// and modulation. Each has its own filter and equalizer state.
//
// Polyphony: each voice takes a slot. When a stolen voice has a mate (the
// other voice of its pair) the mate is stolen with it, so a pair never
// plays with one half. When the second slot of a new pair cannot be
// had, which happens only when every voice belongs to the running note on,
// the pair does not play.

// rightSample returns the right channel sample of a stereo region, or nil
// when the region plays as it is.
func (e *wtEngine) rightSample(r *Region) *SampleData {
	if !r.Stereo || r.SampleRight < 0 || r.SampleRight >= len(e.wt.Samples) {
		return nil
	}
	if s := &e.wt.Samples[r.SampleRight]; len(s.Data) > 0 {
		return s
	}
	return nil
}

// startVoices starts the voice of region r with the sample s, and for a
// stereo region the voice of its right channel. fresh is as for allocVoice.
// extra is the extraAtten of the voices. It returns the voices started:
// both nil when none could start, mate nil for a region that is not stereo.
func (e *wtEngine) startVoices(r *Region, s *SampleData, channel, key, velocity uint8, d wtDraw, fresh uint64, extra float64) (v, mate *wtVoice) {
	right := e.rightSample(r)
	v = e.allocVoice(fresh)
	if v == nil {
		return nil, nil
	}
	e.stamp++
	v.draw, v.extraAtten = d, extra
	if right != nil {
		v.draw.spread, v.draw.paired = -r.Width, true
	}
	v.start(r, s, channel, key, velocity, e.rate, e.pos, e.stamp, &e.params[channel])
	if right == nil {
		return v, nil
	}
	if mate = e.allocVoice(fresh); mate == nil {
		v.used = false
		return nil, nil
	}
	mate.draw, mate.extraAtten = d, extra
	mate.draw.spread, mate.draw.paired = r.Width, true
	mate.start(r, right, channel, key, velocity, e.rate, e.pos, e.stamp, &e.params[channel])
	return v, mate
}

// stealMate moves the other voice of the pair of e.voices[i] to a fade slot,
// as the stolen voice itself.
func (e *wtEngine) stealMate(i int) {
	v := &e.voices[i]
	if !v.paired {
		return
	}
	for j := range e.voices {
		w := &e.voices[j]
		if j == i || !w.used || !w.paired || w.stamp != v.stamp {
			continue
		}
		f := &e.fades[e.nextFade]
		e.nextFade = (e.nextFade + 1) % wtFadeSlots
		*f = *w
		f.release(e.pos, wtStealFade)
		w.used = false
		return
	}
}
