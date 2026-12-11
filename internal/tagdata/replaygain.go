package tagdata

import (
	"math"
	"strconv"
	"strings"

	"github.com/BeatGlow/audio/tag"
)

// Field names of ReplayGain 2.0 and of RFC 7845 section 5.2.1.
const (
	ReplayGainTrackGainName = "REPLAYGAIN_TRACK_GAIN"
	ReplayGainTrackPeakName = "REPLAYGAIN_TRACK_PEAK"
	ReplayGainAlbumGainName = "REPLAYGAIN_ALBUM_GAIN"
	ReplayGainAlbumPeakName = "REPLAYGAIN_ALBUM_PEAK"
	R128TrackGainName       = "R128_TRACK_GAIN"
	R128AlbumGainName       = "R128_ALBUM_GAIN"
)

// ReplayGainKey maps a ReplayGain 2.0 field name, in any case, to its key. It
// returns tag.Unknown for other names.
func ReplayGainKey(name string) tag.Key {
	switch strings.ToUpper(name) {
	case ReplayGainTrackGainName:
		return tag.ReplayGainTrackGain
	case ReplayGainTrackPeakName:
		return tag.ReplayGainTrackPeak
	case ReplayGainAlbumGainName:
		return tag.ReplayGainAlbumGain
	case ReplayGainAlbumPeakName:
		return tag.ReplayGainAlbumPeak
	}
	return tag.Unknown
}

// R128Key maps an R128 gain field name, in any case, to its key. It returns
// tag.Unknown for other names.
func R128Key(name string) tag.Key {
	switch strings.ToUpper(name) {
	case R128TrackGainName:
		return tag.R128TrackGain
	case R128AlbumGainName:
		return tag.R128AlbumGain
	}
	return tag.Unknown
}

// IsReplayGainKey reports whether key is one of the ReplayGain or R128 keys.
func IsReplayGainKey(key tag.Key) bool {
	return key >= tag.ReplayGainTrackGain && key <= tag.R128AlbumGain
}

// ReplayGainField is a name and text value of a gain or peak.
type ReplayGainField struct {
	Name, Value string
}

// ReplayGainFields formats the present gains and peaks as ReplayGain 2.0
// fields: gain as "%.2f dB" and peak as "%.6f", in the order track gain,
// track peak, album gain, album peak.
func ReplayGainFields(rg tag.ReplayGain) []ReplayGainField {
	var out []ReplayGainField
	add := func(g tag.Gain, gain, peak string) {
		if g.HasDB && !math.IsNaN(g.DB) && !math.IsInf(g.DB, 0) {
			out = append(out, ReplayGainField{gain, strconv.FormatFloat(g.DB, 'f', 2, 64) + " dB"})
		}
		if g.HasPeak && g.Peak >= 0 && !math.IsInf(g.Peak, 0) && !math.IsNaN(g.Peak) {
			out = append(out, ReplayGainField{peak, strconv.FormatFloat(g.Peak, 'f', 6, 64)})
		}
	}
	add(rg.Track, ReplayGainTrackGainName, ReplayGainTrackPeakName)
	add(rg.Album, ReplayGainAlbumGainName, ReplayGainAlbumPeakName)
	return out
}

// HasReplayGainPeak reports whether the gain has a peak, which Opus cannot
// store.
func HasReplayGainPeak(rg tag.ReplayGain) bool {
	return rg.Track.HasPeak || rg.Album.HasPeak
}

// R128Fields formats the present gains as R128_TRACK_GAIN and
// R128_ALBUM_GAIN: round((DB - 5) * 256) clamped to int16, because the
// RFC 7845 value is relative to -23 LUFS and DB to -18 LUFS.
func R128Fields(rg tag.ReplayGain) []ReplayGainField {
	var out []ReplayGainField
	add := func(g tag.Gain, name string) {
		if !g.HasDB || math.IsNaN(g.DB) {
			return
		}
		q := math.Round((g.DB - 5) * 256)
		q = max(math.MinInt16, min(math.MaxInt16, q))
		out = append(out, ReplayGainField{name, strconv.Itoa(int(q))})
	}
	add(rg.Track, R128TrackGainName)
	add(rg.Album, R128AlbumGainName)
	return out
}
