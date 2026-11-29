package codec

import (
	"bytes"
	"context"
	"io"

	"github.com/BeatGlow/audio/internal/tagdata"
)

type oggAudioState struct {
	ctx      context.Context
	packets  *oggPackets
	tags     tagdata.Result
	terminal error
}

func (d *oggAudioState) MetadataTags() tagdata.Result { return d.tags }

func (d *oggAudioState) BufferedInput() int { return len(d.packets.page.body) - d.packets.offset }

func (d *oggAudioState) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func newOggPackets(source io.Reader) *oggPackets {
	return &oggPackets{source: &io.LimitedReader{R: source, N: oggMaxHeaderBytes}}
}

func openOggAudio(ctx context.Context, source io.Reader, registered func(string) bool) (streamAudio, error) {
	packets := newOggPackets(source)
	format, err := packets.selectAudio(registered)
	if err != nil {
		return streamAudio{format: "Ogg"}, err
	}
	var decoder interface {
		nativeBlockDecoder
		MetadataTags() tagdata.Result
		BufferedInput() int
	}
	switch format.Codec {
	case CodecOpus:
		decoder, err = openOggOpus(ctx, packets)
	case CodecFLAC:
		decoder, err = openOggFLAC(ctx, packets)
	case CodecVorbis:
		decoder, err = openOggVorbis(ctx, packets)
	}
	name := "Ogg/" + format.Codec
	if err != nil {
		return streamAudio{format: name}, err
	}
	packets.source = source
	if file, ok := source.(*io.SectionReader); ok {
		switch d := decoder.(type) {
		case *oggOpusDecoder:
			decoder = &seekableOggOpus{oggOpusDecoder: d, index: newOggSeekIndex(file, packets)}
		case *oggFLACDecoder:
			decoder = &seekableOggFLAC{oggFLACDecoder: d, index: newOggSeekIndex(file, packets)}
		}
	}
	return streamAudio{decoder: decoder, tags: decoder.MetadataTags(), buffered: decoder.BufferedInput, format: name}, nil
}

func readOggAudioTags(source io.Reader) (tagdata.Result, string, error) {
	packets := newOggPackets(source)
	format, err := packets.selectAudio(nil)
	if err != nil {
		return tagdata.Result{}, "Ogg", err
	}
	var tags tagdata.Result
	switch format.Codec {
	case CodecOpus:
		tags, err = readOggOpusTags(packets)
	case CodecFLAC:
		tags, err = readOggFLACTags(packets)
	case CodecVorbis:
		tags, err = readOggVorbisTags(packets)
	}
	return tags, "Ogg/" + format.Codec, err
}

func readOggHeaderPacket(packets *oggPackets) ([]byte, error) {
	packet, err := packets.next()
	if err != nil {
		return nil, oggRequired(err)
	}
	return packet.data, nil
}

func readOggComments(payload []byte) (tagdata.Result, error) {
	var tags tagdata.Result
	err := tagdata.ReadVorbisComments(io.NewSectionReader(bytes.NewReader(payload), 0, int64(len(payload))), &tags)
	return tags, err
}
