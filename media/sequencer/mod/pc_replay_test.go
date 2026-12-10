package mod_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

func TestRegisteredPCMODMixesTheLastChannelAndFollowsTheRestartOrder(t *testing.T) {
	for _, profile := range []struct {
		signature string
		channels  int
	}{
		{signature: "2CHN", channels: 2},
		{signature: "3CHN", channels: 3},
		{signature: "4CHN", channels: 4},
		{signature: "6CHN", channels: 6},
		{signature: "8CHN", channels: 8},
		{signature: "12CH", channels: 12},
		{signature: "16CN", channels: 16},
		{signature: "32CN", channels: 32},
	} {
		t.Run(profile.signature, func(t *testing.T) {
			data := pcMODStereoRestartFixture(profile.signature, profile.channels)
			dec, err := media.NewReader[int32](t.Context(), bytes.NewReader(data), media.WithRateHz(48000))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dec.Close() })
			const tickFrames = 960
			pcm := audio.Buffer[int32]{make([]int32, 4*tickFrames+1), make([]int32, 4*tickFrames+1)}
			n, err := readToEnd(dec, pcm)
			if n != 4*tickFrames || !errors.Is(err, io.EOF) {
				t.Fatalf("restart pass ended at %d frames with %v, want EOF at %d", n, err, 4*tickFrames)
			}
			// B02 skips order 1, order 2 reaches the restart, and B02 then
			// returns to a visited row. The last channel pans left, right, right, left.
			for tick, side := range []int{0, 1, 1, 0} {
				frame := tick*tickFrames + tickFrames/2
				near, far := pcm[side][frame], pcm[1-side][frame]
				if near < 100 || far < 0 || near < 100*far {
					t.Errorf("tick %d left/right PCM = %d/%d, expected channel %d to dominate", tick, pcm[0][frame], pcm[1][frame], side)
				}
			}
		})
	}
}

func pcMODStereoRestartFixture(signature string, channels int) []byte {
	const header, sampleFrames = 1084, 8
	patternBytes := 64 * channels * 4
	pcmStart := header + 3*patternBytes
	data := make([]byte, pcmStart+sampleFrames)
	copy(data[1080:header], signature)
	copy(data[950:955], []byte{3, 1, 0, 1, 2})
	binary.BigEndian.PutUint16(data[42:44], sampleFrames/2)
	data[45] = 64
	binary.BigEndian.PutUint16(data[48:50], sampleFrames/2)
	copy(data[pcmStart:], bytes.Repeat([]byte{64}, sampleFrames))
	put := func(order, row, ch int, cell [4]byte) {
		pos := header + order*patternBytes + (row*channels+ch)*4
		copy(data[pos:], cell[:])
	}
	put(0, 0, 0, [4]byte{0, 0, 0xf, 1})
	put(0, 0, channels-1, [4]byte{0x01, 0xac, 0x1e, 0x80})
	put(0, 1, 0, [4]byte{0, 0, 0xb, 2})
	put(0, 1, channels-1, [4]byte{0, 0, 8, 0xff})
	put(2, 0, 0, [4]byte{0, 0, 0xd, 0})
	put(2, 0, channels-1, [4]byte{0, 0, 0xe, 0x8f})
	put(1, 0, 0, [4]byte{0, 0, 0xb, 2})
	put(1, 0, channels-1, [4]byte{0, 0, 0xe, 0x80})
	return data
}

// readToEnd reads until the source reports an error. The source returns the
// final frames with a nil error and the end of the stream on the next read.
func readToEnd(r audio.Source[int32], pcm audio.Buffer[int32]) (int, error) {
	n, err := r.ReadFrames(pcm)
	if err != nil {
		return n, err
	}
	_, err = r.ReadFrames(audio.Buffer[int32]{make([]int32, 1), make([]int32, 1)})
	return n, err
}
