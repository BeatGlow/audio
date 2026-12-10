package asf

import "github.com/BeatGlow/audio/media"

// SetSpacing sets the least distance between checkpoints and returns a
// function that restores it.
func SetSpacing(n int64) func() {
	old := spacing
	spacing = n
	return func() { spacing = old }
}

// Checkpoints counts the checkpoints of a demuxer's index, building it
// first, and reports whether the stream has an index at all.
func Checkpoints(d media.Demuxer) (n int, indexed bool) {
	dm := d.(*demuxer)
	x, err := dm.ensureIndex()
	if err != nil || x == nil {
		return 0, false
	}
	return len(x.points), true
}
