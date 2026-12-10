package dls

import (
	"github.com/BeatGlow/audio/synth"
)

// poolCues returns the offsets of the waves in the wave pool, relative to the
// first byte after the wvpl list type. Without a pool table the waves are the
// wave lists of the pool in file order.
func poolCues(ptbl []byte, haveTbl bool, wvpl []byte) ([]uint32, error) {
	if !haveTbl {
		var cues []uint32
		for off := 0; len(wvpl)-off >= 8; {
			size := uint64(le32(wvpl[off+4:]))
			if size > uint64(len(wvpl)-off-8) {
				return nil, errf("wave pool chunk %q of %d bytes exceeds the pool", wvpl[off:off+4], size)
			}
			if string(wvpl[off:off+4]) == "LIST" && size >= 4 && string(wvpl[off+8:off+12]) == "wave" {
				cues = append(cues, uint32(off))
			}
			off += int(8 + size + size&1)
		}
		return cues, nil
	}
	if len(ptbl) < 8 {
		return nil, errf("ptbl chunk of %d bytes, want at least 8", len(ptbl))
	}
	hdr, n := uint64(le32(ptbl)), uint64(le32(ptbl[4:]))
	if hdr < 8 || hdr > uint64(len(ptbl)) {
		return nil, errf("ptbl header size %d", hdr)
	}
	if n > (uint64(len(ptbl))-hdr)/4 {
		return nil, errf("ptbl chunk of %d bytes holds fewer than %d cues", len(ptbl), n)
	}
	cues := make([]uint32, n)
	for i := range cues {
		cues[i] = le32(ptbl[int(hdr)+4*i:])
	}
	return cues, nil
}

// loaded is a decoded wave of the pool.
type loaded struct {
	synth.SampleData
	wsmp        *wsmp
	unsupported bool
}

// loadWaves decodes the wave behind every cue; the result has one entry per
// cue so that a wave link index addresses it. A cue that does not lead to a
// readable wave gives an empty sample.
func loadWaves(cues []uint32, wvpl []byte) ([]loaded, error) {
	out := make([]loaded, len(cues))
	seen := map[uint32]int{}
	// A file can point many cues at overlapping ranges. Identical offsets
	// share one wave. The bytes of the distinct waves that are parsed stay
	// within four times the pool and their decoded frames within its byte
	// size, so the float samples take at most four times the pool and a
	// hostile file cannot multiply its own size.
	budget, read := len(wvpl)+1<<16, 4*len(wvpl)+1<<16
	for i, off := range cues {
		if j, ok := seen[off]; ok {
			out[i] = out[j]
			continue
		}
		seen[off] = i
		if uint64(off)+12 > uint64(len(wvpl)) || string(wvpl[off:off+4]) != "LIST" || string(wvpl[off+8:off+12]) != "wave" {
			out[i].unsupported = true
			continue
		}
		size := uint64(le32(wvpl[off+4:]))
		if size < 4 || size > uint64(len(wvpl))-uint64(off)-8 {
			out[i].unsupported = true
			continue
		}
		if read -= int(size); read < 0 {
			return nil, errf("wave pool cues cover more than %d bytes of a %d byte pool", 4*len(wvpl)+1<<16, len(wvpl))
		}
		w, err := parseWave(wvpl[off+12 : uint64(off)+8+size])
		if err != nil {
			out[i].unsupported = true
			continue
		}
		out[i].Name, out[i].wsmp = w.name, w.wsmp
		out[i].RateHz = int(w.rate)
		if w.rate == 0 || w.rate > 1<<30 {
			out[i].RateHz = 44100
		}
		data, ok := decode(w)
		if budget -= len(data); budget < 0 {
			return nil, errf("wave pool cues decode to more than %d frames of a %d byte pool", len(wvpl)+1<<16, len(wvpl))
		}
		out[i].Data, out[i].unsupported = data, !ok
	}
	return out, nil
}

// decode converts 8-bit unsigned or 16-bit signed PCM to float samples. A
// stereo or multichannel wave gives its first channel.
func decode(w *wave) ([]float32, bool) {
	if !w.hasFmt || w.tag != 1 || w.channels == 0 || (w.bits != 8 && w.bits != 16) {
		return nil, false
	}
	step := int(w.channels) * int(w.bits/8)
	n := len(w.data) / step
	d := make([]float32, n)
	if w.bits == 8 {
		for i := range d {
			d[i] = (float32(w.data[i*step]) - 128) / 128
		}
	} else {
		for i := range d {
			d[i] = float32(int16(le16(w.data[i*step:]))) / (1 << 15)
		}
	}
	return d, true
}

// buildPreset converts an instrument.
func buildPreset(ins *instrument, waves []loaded, info *Info) synth.Preset {
	pre := synth.Preset{Name: ins.name, Bank: presetBank(ins.bank), Program: uint8(min(ins.program, 127))}
	var channels []uint32 // the wave link channel of every region.
	for i := range ins.regions {
		r := &ins.regions[i]
		if r.link == nil || uint64(r.link.index) >= uint64(len(waves)) {
			info.SkippedMissing++
			continue
		}
		w := &waves[r.link.index]
		if w.unsupported {
			info.SkippedUnsupported++
			continue
		}
		n := len(w.Data)
		if n == 0 || r.keyLo > r.keyHi || r.velLo > r.velHi {
			info.SkippedEmpty++
			continue
		}
		ws := r.wsmp
		if ws == nil {
			ws = w.wsmp
		}

		a := newAcc()
		conns := merge(ins.conns, r.conns)
		// Constants first, so that the other connections can move them.
		for _, c := range conns {
			if c.src == srcNone && fixed(c) {
				a.add(c)
			}
		}
		for _, c := range conns {
			if c.src != srcNone && fixed(c) {
				a.add(c)
			}
		}
		reg := synth.Region{
			KeyLo: r.keyLo, KeyHi: r.keyHi, VelLo: r.velLo, VelHi: r.velHi,
			Sample: int(r.link.index), RootKey: 60,
			FixedKey: -1, FixedVelocity: -1,
			// DLS has no default velocity to cutoff connection.
			NoDefaultVelocityFilter: true,
			Start:                   0, End: n,
			ExclusiveClass: int(r.group),
		}
		if ws != nil {
			reg.RootKey = ws.unity
			a.pitch += float64(ws.fineTune)
			a.atten -= float64(ws.gain) / 655360
			reg.Loop, reg.LoopStart, reg.LoopEnd = loopOf(ws, n)
		}
		a.fill(&reg)
		for _, c := range conns {
			if fixed(c) {
				continue
			}
			if cv, ok := convert(c); ok {
				reg.Modulators = append(reg.Modulators, cv.mods...)
				reg.NoDefaultVelocity = reg.NoDefaultVelocity || cv.noDefaultVelocity
			}
		}
		reg.Modulators = append(reg.Modulators, impliedMods(conns)...)
		pre.Regions = append(pre.Regions, reg)
		channels = append(channels, r.link.channel)
		info.Regions++
	}
	panPairs(pre.Regions, channels)
	return pre
}

// loopOf converts the loop of a wsmp for a wave of n frames.
func loopOf(ws *wsmp, n int) (synth.RegionLoop, int, int) {
	if !ws.loop {
		return synth.RegionLoopNone, 0, 0
	}
	var kind synth.RegionLoop
	switch ws.loopType {
	case loopForward:
		kind = synth.RegionLoopContinuous
	case loopRelease:
		kind = synth.RegionLoopSustain
	default:
		return synth.RegionLoopNone, 0, 0
	}
	start := min(uint64(ws.loopFrom), uint64(n))
	end := min(uint64(ws.loopFrom)+uint64(ws.loopLen), uint64(n))
	if end <= start {
		return synth.RegionLoopNone, 0, 0
	}
	return kind, int(start), int(end)
}

// panPairs pans regions that are the two halves of a stereo pair, before
// the articulation pan is added to the result.
func panPairs(rs []synth.Region, channels []uint32) {
	type span struct{ keyLo, keyHi, velLo, velHi uint8 }
	var left, right = map[span][]int{}, map[span]bool{}
	for i, r := range rs {
		k := span{r.KeyLo, r.KeyHi, r.VelLo, r.VelHi}
		switch channels[i] & 3 {
		case 1:
			left[k] = append(left[k], i)
		case 2:
			right[k] = true
		}
	}
	for i, r := range rs {
		k := span{r.KeyLo, r.KeyHi, r.VelLo, r.VelHi}
		if !right[k] || len(left[k]) == 0 {
			continue
		}
		switch channels[i] & 3 {
		case 1:
			rs[i].Pan = max(r.Pan-1, -1)
		case 2:
			rs[i].Pan = min(r.Pan+1, 1)
		}
	}
}
