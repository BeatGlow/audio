package tag

import (
	"math"
	"strconv"
	"strings"
)

// r128ToReplayGainDB is the offset in dB from an Opus R128 gain, which is
// relative to -23 LUFS, to a ReplayGain 2.0 gain, which is relative to
// -18 LUFS.
const r128ToReplayGainDB = 5

// Gain is the ReplayGain of one level, a track or an album.
type Gain struct {
	DB      float64 // Gain in dB to the ReplayGain 2.0 reference of -18 LUFS.
	Peak    float64 // Peak magnitude, where 1.0 is full scale.
	HasDB   bool    // DB is present.
	HasPeak bool    // Peak is present.
}

// ReplayGain holds the track and album gains of a recording.
type ReplayGain struct {
	Track, Album Gain
}

// ReplayGain returns the gains and peaks tagged on the recording. Values
// that do not parse are treated as absent.
//
// An R128 gain (R128_TRACK_GAIN, R128_ALBUM_GAIN) wins over a REPLAYGAIN
// gain of the same level. Opus applies the R128 gain on top of the header
// output gain, and RFC 7845 section 5.2.1 says Opus comments should not
// carry REPLAYGAIN tags, so a REPLAYGAIN gain in an Opus file is a leftover
// of another tagger. An R128 gain is converted from -23 LUFS to the -18 LUFS
// reference by adding 5 dB.
func (m Metadata) ReplayGain() ReplayGain {
	return ReplayGain{
		Track: m.gain(R128TrackGain, ReplayGainTrackGain, ReplayGainTrackPeak),
		Album: m.gain(R128AlbumGain, ReplayGainAlbumGain, ReplayGainAlbumPeak),
	}
}

func (m Metadata) gain(r128, gain, peak Key) Gain {
	var g Gain
	if db, ok := parseR128Gain(m.First(r128)); ok {
		g.DB, g.HasDB = db, true
	} else if db, ok := parseGainDB(m.First(gain)); ok {
		g.DB, g.HasDB = db, true
	}
	g.Peak, g.HasPeak = parsePeak(m.First(peak))
	return g
}

// parseGainDB parses a ReplayGain gain: an optional sign, a decimal, optional
// white space and an optional case-insensitive "dB" suffix. NaN and
// infinities are rejected.
func parseGainDB(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && strings.EqualFold(s[len(s)-2:], "db") {
		s = strings.TrimSpace(s[:len(s)-2])
	}
	return parseDecimal(s, true)
}

// parsePeak parses a ReplayGain peak, a nonnegative decimal.
func parsePeak(s string) (float64, bool) {
	v, ok := parseDecimal(strings.TrimSpace(s), true)
	if !ok || v < 0 {
		return 0, false
	}
	return v, true
}

// parseDecimal accepts digits with an optional sign and fraction. It rejects
// exponents, hexadecimal, NaN and infinities, which ParseFloat would take.
func parseDecimal(s string, signed bool) (float64, bool) {
	if s == "" {
		return 0, false
	}
	body := s
	if body[0] == '+' || body[0] == '-' {
		if !signed {
			return 0, false
		}
		body = body[1:]
	}
	digits := 0
	dots := 0
	for i := range len(body) {
		switch c := body[i]; {
		case c >= '0' && c <= '9':
			digits++
		case c == '.':
			dots++
		default:
			return 0, false
		}
	}
	if digits == 0 || dots > 1 {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// parseR128Gain parses an Opus R128 gain as RFC 7845 section 5.2.1 defines
// it: a base-10 ASCII integer from -32768 to 32767 with an optional leading
// plus or minus sign, in Q7.8 fixed point relative to -23 LUFS. Leading
// zeros are allowed. It returns the gain in dB relative to the ReplayGain 2.0
// reference of -18 LUFS, which is the Q7.8 value divided by 256 plus 5 dB.
func parseR128Gain(s string) (float64, bool) {
	body := s
	if body != "" && (body[0] == '+' || body[0] == '-') {
		body = body[1:]
	}
	if body == "" {
		return 0, false
	}
	for i := range len(body) {
		if body[i] < '0' || body[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 16)
	if err != nil {
		return 0, false
	}
	return float64(n)/256 + r128ToReplayGainDB, true
}
