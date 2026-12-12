package latm

import (
	"fmt"

	"github.com/BeatGlow/audio/internal/bits"
	"github.com/BeatGlow/audio/media"
)

// Audio object types with a GASpecificConfig, ISO/IEC 14496-3 1.6.2.1.
func hasGASpecificConfig(aot int) bool {
	switch aot {
	case 1, 2, 3, 4, 6, 7, 17, 19, 20, 21, 22, 23:
		return true
	}
	return false
}

// Audio object types followed by an epConfig field, ISO/IEC 14496-3 1.6.2.1.
func hasEPConfig(aot int) bool {
	switch aot {
	case 17, 19, 20, 21, 22, 23, 24, 25, 26, 27, 39:
		return true
	}
	return false
}

func audioObjectType(r *bits.Reader) int {
	v := r.Int(5)
	if v == 31 {
		v = 32 + r.Int(6)
	}
	return v
}

func frequency(r *bits.Reader) {
	if r.Int(4) == 15 {
		r.Skip(24)
	}
}

// skipASC reads an AudioSpecificConfig from r and leaves r after its last
// bit. ISO/IEC 14496-3 1.6.2.1 and 4.4.1 define the syntax.
//
// The backward compatible SBR and PS extension has no length field. It is
// read when implicit is true, which is only sound when r ends at the end of
// the configuration, as with audioMuxVersion 1. Explicit hierarchical
// signalling, object type 5 or 29, is always read.
func skipASC(r *bits.Reader, implicit bool) error {
	start := r.Pos
	aot := audioObjectType(r)
	frequency(r)
	channelConfiguration := r.Int(4)
	extension := 0
	if aot == 5 || aot == 29 {
		extension = 5
		frequency(r)
		aot = audioObjectType(r)
		if aot == 22 {
			r.Skip(4) // extensionChannelConfiguration.
		}
	}
	if r.Err != nil {
		return fmt.Errorf("latm: AudioSpecificConfig: %w", r.Err)
	}
	if !hasGASpecificConfig(aot) {
		return fmt.Errorf("latm: %w: audio object type %d", media.ErrUnsupported, aot)
	}
	skipGASpecificConfig(r, aot, channelConfiguration, start)
	if hasEPConfig(aot) {
		if r.Int(2) >= 2 {
			return fmt.Errorf("latm: %w: error protection configuration", media.ErrUnsupported)
		}
	}
	if implicit && extension != 5 && r.Remaining() >= 16 {
		if v, _ := r.Peek(11); v == 0x2b7 {
			r.Skip(11)
			ext := audioObjectType(r)
			switch ext {
			case 5:
				if r.Flag() {
					frequency(r)
					if v, ok := r.Peek(11); ok && r.Remaining() >= 12 && v == 0x548 {
						r.Skip(12) // syncExtensionType and psPresentFlag.
					}
				}
			case 22:
				if r.Flag() {
					frequency(r)
				}
				r.Skip(4) // extensionChannelConfiguration.
			}
		}
	}
	if r.Err != nil {
		return fmt.Errorf("latm: AudioSpecificConfig: %w", r.Err)
	}
	return nil
}

// skipGASpecificConfig reads GASpecificConfig, ISO/IEC 14496-3 4.4.1. start
// is the bit offset of the AudioSpecificConfig, which anchors the byte
// alignment inside program_config_element.
func skipGASpecificConfig(r *bits.Reader, aot, channelConfiguration, start int) {
	r.Skip(1) // frameLengthFlag.
	if r.Flag() {
		r.Skip(14) // coreCoderDelay.
	}
	extension := r.Flag()
	if channelConfiguration == 0 {
		skipProgramConfig(r, start)
	}
	if aot == 6 || aot == 20 {
		r.Skip(3) // layerNr.
	}
	if extension {
		switch aot {
		case 22:
			r.Skip(5 + 11) // numOfSubFrame and layer_length.
		case 17, 19, 20, 23:
			r.Skip(3) // The three resilience flags.
		}
		r.Skip(1) // extensionFlag3.
	}
}

// skipProgramConfig reads program_config_element, ISO/IEC 14496-3 4.4.1.1.
func skipProgramConfig(r *bits.Reader, start int) {
	r.Skip(4 + 2 + 4) // element_instance_tag, object_type, sampling_frequency_index.
	front, side, back := r.Int(4), r.Int(4), r.Int(4)
	lfe, data, coupling := r.Int(2), r.Int(3), r.Int(4)
	for _, width := range [...]int{4, 4, 3} { // Mono, stereo and matrix mixdown.
		if r.Flag() {
			r.Skip(width)
		}
	}
	r.Skip(5*(front+side+back) + 4*lfe + 4*data + 5*coupling)
	r.Skip(-(r.Pos - start) & 7)
	r.Skip(8 * r.Int(8)) // comment_field_bytes and the comment.
}

// copyBits returns the n bits of data at bit offset pos, padded with zero
// bits to a whole number of bytes.
func copyBits(data []byte, pos, n int) []byte {
	r := bits.Reader{Data: data, Pos: pos, End: pos + n}
	out := make([]byte, 0, (n+7)/8)
	for r.Remaining() >= 8 {
		out = append(out, byte(r.Read(8)))
	}
	if rest := r.Remaining(); rest > 0 {
		out = append(out, byte(r.Read(rest))<<(8-rest))
	}
	return out
}
