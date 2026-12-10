package mp3

import (
	"fmt"

	"github.com/BeatGlow/audio/internal/bits"
)

// ISO/IEC 13818-3 section 2.4.3.2 gives the number of scalefactors per
// partition. The layouts in each row are long, short, and mixed.
var lsfScalePartitions = [6][3][4]int{
	{{6, 5, 5, 5}, {9, 9, 9, 9}, {6, 9, 9, 9}},
	{{6, 5, 7, 3}, {9, 9, 12, 6}, {6, 9, 12, 6}},
	{{11, 10, 0, 0}, {18, 18, 0, 0}, {15, 18, 0, 0}},
	{{7, 7, 7, 0}, {12, 12, 12, 0}, {6, 15, 12, 0}},
	{{6, 6, 6, 3}, {12, 9, 9, 6}, {6, 12, 9, 6}},
	{{8, 8, 5, 0}, {15, 12, 9, 0}, {6, 18, 9, 0}},
}

func lsfScaleWidths(compress int, intensity bool) (int, [4]int) {
	if intensity {
		// The low bit controls intensity gains instead of scalefactor widths.
		compress >>= 1
		switch {
		case compress < 180:
			return 3, [4]int{compress / 36, compress / 6 % 6, compress % 6}
		case compress < 244:
			compress -= 180
			return 4, [4]int{compress / 16, compress / 4 % 4, compress % 4}
		default:
			compress -= 244
			return 5, [4]int{compress / 3, compress % 3}
		}
	}
	switch {
	case compress < 400:
		return 0, [4]int{compress / 16 / 5, compress / 16 % 5, compress / 4 % 4, compress % 4}
	case compress < 500:
		compress -= 400
		return 1, [4]int{compress / 4 / 5, compress / 4 % 5, compress % 4}
	default:
		compress -= 500
		return 2, [4]int{compress / 3, compress % 3}
	}
}

func decodeLSFScales(b *bits.Reader, g *LayerIIIGranule, intensity bool, s *layerIIIScaleFactors) error {
	kind, widths := lsfScaleWidths(int(g.ScalefacCompress), intensity)
	g.Preflag = kind == 2

	shape := 0
	longCount, shortStart := 21, 12
	if g.BlockType == 2 {
		shape = 1
		longCount, shortStart = 0, 0
		if g.MixedBlock {
			shape = 2
			longCount, shortStart = 6, 3
		}
	}

	var values, positions [36]int
	offset := 0
	for partition, count := range lsfScalePartitions[kind][shape] {
		width := widths[partition]
		for range count {
			value := b.Int(width)
			if b.Err != nil {
				return fmt.Errorf("%w: incomplete LSF scalefactors", ErrCorruptStream)
			}
			values[offset], positions[offset] = value, value
			if intensity && width > 0 && value == (1<<width)-1 {
				positions[offset] = -1
			}
			offset++
		}
	}
	copy(s.long[:longCount], values[:longCount])
	copy(s.longIntensity[:longCount], positions[:longCount])
	offset = longCount
	for band := shortStart; band < 12; band++ {
		for window := range 3 {
			s.short[band][window] = values[offset]
			s.shortIntensity[band][window] = positions[offset]
			offset++
		}
	}
	return nil
}
