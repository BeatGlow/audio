package audio_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"

	"github.com/BeatGlow/audio"
)

func ExampleConvertLayout() {
	format := audio.Format{
		RateHz:   48000,
		Layout:   audio.Surround51Layout,
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}

	// Two interleaved 5.1 frames in layout order: FL, FR, FC, LFE, BL, BR.
	frames := [][]float32{
		{0.5, 0.25, 0.4, 0.9, 0.2, 0.1},
		{-0.5, 0.0, 0.2, 0.9, 0.0, 0.3},
	}
	var pcm []byte
	for _, frame := range frames {
		for _, sample := range frame {
			pcm = binary.LittleEndian.AppendUint32(pcm, math.Float32bits(sample))
		}
	}
	source, err := audio.NewRawSource[float32](bytes.NewReader(pcm), format, binary.LittleEndian)
	if err != nil {
		fmt.Println(err)
		return
	}

	stereo, err := audio.ConvertLayout(source, audio.StereoLayout)
	if err != nil {
		fmt.Println(err)
		return
	}
	dst := audio.Buffer[float32]{make([]float32, 2), make([]float32, 2)}
	n, err := stereo.ReadFrames(dst)
	if err != nil && n == 0 {
		fmt.Println(err)
		return
	}
	for i := range n {
		fmt.Printf("frame %d: L=%.4f R=%.4f\n", i, dst[0][i], dst[1][i])
	}
	// Output:
	// frame 0: L=0.3828 R=0.2500
	// frame 1: L=-0.1485 R=0.1464
}
