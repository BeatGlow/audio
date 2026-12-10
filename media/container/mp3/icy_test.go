package mp3_test

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/BeatGlow/audio/media"
)

// icyStream interleaves metadata blocks with the audio every interval bytes.
func icyStream(data []byte, interval int) []byte {
	var wrapped []byte
	for i, rest := 0, data; len(rest) != 0; i++ {
		n := min(interval, len(rest))
		wrapped = append(wrapped, rest[:n]...)
		rest = rest[n:]
		if n < interval {
			break
		}
		var text []byte
		if i%3 != 2 {
			text = fmt.Appendf(nil, "StreamTitle='Artist %d - Title %d';StreamUrl='';", i/3, i/3)
		}
		units := (len(text) + 15) / 16
		wrapped = append(wrapped, byte(units))
		wrapped = append(wrapped, text...)
		wrapped = append(wrapped, make([]byte, units*16-len(text))...)
	}
	return wrapped
}

func TestICYUpdates(t *testing.T) {
	for _, f := range append(repoFixtures(t), fixture{"lame", encoded(t, 44100, 2, 128, 30000, media.WithMetadata(titled("Tagged")))}) {
		for _, interval := range []int{500, 700, 900, 1300, 4096} {
			t.Run(fmt.Sprintf("%s/%d", f.name, interval), func(t *testing.T) {
				wrapped := icyStream(f.data, interval)
				plain, err := media.NewReader[float32](t.Context(), bytes.NewReader(f.data))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = plain.Close() }()
				got, err := media.NewReader[float32](t.Context(), bytes.NewReader(wrapped), media.WithICY(interval, "Golden station"))
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = got.Close() }()
				a, ea := drain[float32](plain, len(plain.PCMFormat().Layout))
				b, eb := drain[float32](got, len(got.PCMFormat().Layout))
				if !sameBlocks(a, b) || endClass(ea) != endClass(eb) {
					t.Errorf("PCM differs from the unwrapped stream: %d frames %v, %d frames %v", len(a[0]), ea, len(b[0]), eb)
				}
				updates := got.TakeMetadataUpdates()
				if len(updates) == 0 && len(f.data) > 3*interval {
					t.Fatal("the stream produced no updates")
				}
				var last int64
				for i, u := range updates {
					if u.Frame < last || u.Frame > int64(len(b[0])) {
						t.Errorf("update %d at frame %d, after %d of %d frames", i, u.Frame, last, len(b[0]))
					}
					last = u.Frame
				}
			})
		}
	}
}
