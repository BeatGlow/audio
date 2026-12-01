package tagdata

import (
	"io"
	"slices"

	"github.com/BeatGlow/audio/tag"
)

// PlaybackMetadata tracks metadata at decoded frame boundaries.
type PlaybackMetadata struct {
	metadata Result
	updates  []tag.Update
	icy      *ICYReader
	offset   func() int64
	buffered func() int
	consumed int64
	frames   int64
	icySeen  bool
}

// Metadata returns the current snapshot.
func (d *PlaybackMetadata) Metadata() tag.Metadata { return d.metadata.Metadata() }

// TakeUpdates drains pending presentation-ordered changes.
func (d *PlaybackMetadata) TakeUpdates() []tag.Update {
	updates := d.updates
	d.updates = nil
	return updates
}

// AfterRead updates byte and frame boundaries after a decoded block.
func (d *PlaybackMetadata) AfterRead(block any, err error) {
	if d.icy != nil {
		boundary := d.consumed
		d.consumed = d.offset() - int64(d.buffered())
		if err == io.EOF {
			boundary = d.consumed
		}
		d.publishICY(boundary)
	}
	if counted, ok := block.(interface{ Frames() int }); ok {
		d.frames += int64(counted.Frames())
	}
}

func (d *PlaybackMetadata) publishICY(boundary int64) {
	for {
		title, ok := d.icy.NextTitle(boundary)
		if !ok {
			return
		}
		if d.icySeen && title == d.Metadata().First(tag.NowPlaying) {
			continue
		}
		d.icySeen = true
		texts := slices.DeleteFunc(slices.Clone(d.metadata.Texts), func(field Text) bool {
			return field.Key == tag.NowPlaying && field.Namespace == icyNamespace
		})
		texts = append(texts, Text{
			Key: tag.NowPlaying,
			SourceTag: SourceTag{
				Namespace: icyNamespace,
				Name:      icyStreamTitle,
				Values:    []string{title},
				Scope:     Stream,
			},
		})
		d.metadata.Texts = texts
		d.addUpdate(tag.Update{
			Frame:    d.frames,
			Metadata: d.Metadata(),
		})
	}
}

func (d *PlaybackMetadata) addUpdate(update tag.Update) {
	if len(d.updates) == maxMetadataUpdates {
		d.updates = d.updates[:0]
	}
	d.updates = append(d.updates, update)
}

// NewPlaybackMetadata creates metadata state for a decoder. For ICY streams,
// offset and buffered describe bytes read from the audio stream and bytes
// buffered by the decoder. consumed is the initial playback byte boundary.
func NewPlaybackMetadata(metadata Result, station string, icy *ICYReader, offset func() int64, buffered func() int, consumed int64) *PlaybackMetadata {
	if station != "" {
		metadata.Texts = append(metadata.Texts, Text{
			Key: tag.Station,
			SourceTag: SourceTag{
				Namespace: icyNamespace,
				Name:      icyStationName,
				Values:    []string{station},
				Scope:     Stream,
			},
		})
	}
	return &PlaybackMetadata{metadata: metadata, icy: icy, offset: offset, buffered: buffered, consumed: consumed}
}

// AfterSeek resets pending metadata updates to the new frame position.
func (d *PlaybackMetadata) AfterSeek(frame int64) {
	d.frames = frame
	d.updates = nil
	d.addUpdate(tag.Update{Frame: frame, Exact: true, Metadata: d.Metadata()})
}

const (
	maxMetadataUpdates = 64
	icyStationName     = "icy-name"
	icyNamespace       = "icy"
)
