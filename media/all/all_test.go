package all_test

import (
	"testing"

	"github.com/BeatGlow/audio/media"
	_ "github.com/BeatGlow/audio/media/all"
)

func TestRegistersEveryKind(t *testing.T) {
	containers, codecs, sequencers := len(media.Containers()), len(media.Codecs()), len(media.Sequencers())
	if containers == 0 || codecs == 0 || sequencers == 0 {
		t.Fatalf("registered %d containers, %d codecs and %d sequencers; want each above zero",
			containers, codecs, sequencers)
	}
}
