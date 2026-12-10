package mpeg4audio

import "slices"

// escapeFrequencyIndex announces an explicit 24-bit sampling frequency.
const escapeFrequencyIndex = 15

// samplingFrequencies is the sampling_frequency_index table of ISO/IEC
// 14496-3 section 1.6.3.4.
var samplingFrequencies = [...]int{
	96000, 88200, 64000, 48000, 44100, 32000, 24000,
	22050, 16000, 12000, 11025, 8000, 7350,
}

// SamplingFrequency returns the rate of a sampling frequency index, or 0 for
// an index without a table entry.
func SamplingFrequency(index int) int {
	if index < 0 || index >= len(samplingFrequencies) {
		return 0
	}
	return samplingFrequencies[index]
}

// FrequencyIndex returns the sampling frequency index of a rate, or -1 when
// the rate has no table entry.
func FrequencyIndex(rate int) int {
	return slices.Index(samplingFrequencies[:], rate)
}

// BitWriter writes bits most significant first.
type BitWriter struct {
	data []byte
	n    int
}

// Put appends the low count bits of v.
func (w *BitWriter) Put(v uint64, count int) {
	for i := count - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.data = append(w.data, 0)
		}
		w.data[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

// Frequency appends a sampling frequency index, or the escape value and the
// explicit rate when the rate has no index.
func (w *BitWriter) Frequency(rate int) {
	if i := FrequencyIndex(rate); i >= 0 {
		w.Put(uint64(i), 4)
		return
	}
	w.Put(escapeFrequencyIndex, 4)
	w.Put(uint64(rate), 24)
}

// Bytes returns the bits written, padded with zeros to a whole byte.
func (w *BitWriter) Bytes() []byte { return w.data }

// LCConfig builds the two-byte AAC-LC AudioSpecificConfig for a sampling
// frequency index and channel configuration, ISO/IEC 14496-3 section 1.6.2.1.
func LCConfig(frequencyIndex, channelConfiguration uint8) []byte {
	const objectType = 2
	return []byte{
		objectType<<3 | frequencyIndex>>1,
		frequencyIndex&1<<7 | channelConfiguration<<3,
	}
}

// HierarchicalSBR writes an AudioSpecificConfig of object type 5 that names
// the AAC-LC core and the SBR output rate ext.
func HierarchicalSBR(cfg *ASC, ext int) []byte {
	var w BitWriter
	w.Put(5, 5)
	w.Frequency(cfg.SamplingFrequency)
	w.Put(uint64(cfg.ChannelConfiguration), 4)
	w.Frequency(ext)
	w.Put(2, 5)
	w.Put(0, 3) // frameLengthFlag, dependsOnCoreCoder, extensionFlag.
	return w.Bytes()
}

// MonoSBR writes the backward-compatible signalling of an AAC-LC core with
// SBR and explicitly no PS.
func MonoSBR(cfg *ASC) []byte {
	var w BitWriter
	w.Put(2, 5)
	w.Frequency(cfg.SamplingFrequency)
	w.Put(uint64(cfg.ChannelConfiguration), 4)
	flag := uint64(0)
	if cfg.FrameLengthFlag {
		flag = 1
	}
	w.Put(flag, 1)
	w.Put(0, 2) // dependsOnCoreCoder, extensionFlag.
	w.Put(0x2b7, 11)
	w.Put(5, 5)
	w.Put(1, 1)
	w.Frequency(cfg.ExtensionSamplingFrequency)
	w.Put(0x548, 11)
	w.Put(0, 1)
	return w.Bytes()
}
