package codec

import "github.com/BeatGlow/audio/internal/audiocodec"

type nativeDecoder struct {
	audiocodec.Decoder
}

func (d nativeDecoder) NextBlock() (Block, error) {
	block, err := d.Decoder.NextBlock()
	return Block(block), err
}

func (d nativeDecoder) Metadata() Metadata {
	return Metadata{d.Decoder.Metadata()}
}

func (d nativeDecoder) TakeMetadataUpdates() []MetadataUpdate {
	native := d.Decoder.TakeMetadataUpdates()
	if len(native) == 0 {
		return nil
	}
	updates := make([]MetadataUpdate, len(native))
	for i, update := range native {
		updates[i] = MetadataUpdate{Frame: update.Frame, Exact: update.Exact, Metadata: Metadata{update.Metadata}}
	}
	return updates
}

func wrapNativeDecoder(native audiocodec.Decoder) Decoder {
	decoder := nativeDecoder{native}
	counter, counted := native.(FrameCounter)
	seeker, seekable := native.(FrameSeeker)
	switch {
	case counted && seekable:
		return struct {
			Decoder
			FrameCounter
			FrameSeeker
		}{decoder, counter, seeker}
	case counted:
		return struct {
			Decoder
			FrameCounter
		}{decoder, counter}
	case seekable:
		return struct {
			Decoder
			FrameSeeker
		}{decoder, seeker}
	default:
		return decoder
	}
}
