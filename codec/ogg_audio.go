package codec

import (
	"bytes"
	"context"
	"io"

	"github.com/BeatGlow/audio/codec/ogg"

	"github.com/BeatGlow/audio/internal/tagdata"
)

type oggAudioState struct {
	ctx      context.Context
	packets  *ogg.Reader
	tags     tagdata.Result
	terminal error
}

func (d *oggAudioState) MetadataTags() tagdata.Result { return d.tags }

func (d *oggAudioState) BufferedInput() int { return d.packets.Buffered() }

func (d *oggAudioState) Close() error {
	d.terminal = io.ErrClosedPipe
	return nil
}

func newOggPackets(source io.Reader) *ogg.Reader {
	return ogg.NewReader(&io.LimitedReader{R: source, N: oggMaxHeaderBytes})
}

func openOggAudio(ctx context.Context, source io.Reader, registered func(string) bool) (streamAudio, error) {
	packets := newOggPackets(source)
	format, err := selectOggAudio(packets, registered)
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
	packets.SetSource(source)
	if file, ok := source.(*io.SectionReader); ok {
		switch d := decoder.(type) {
		case *oggOpusDecoder:
			decoder = &seekableOggOpus{oggOpusDecoder: d, index: ogg.NewSeekIndex(file, packets)}
		case *oggFLACDecoder:
			decoder = &seekableOggFLAC{oggFLACDecoder: d, index: ogg.NewSeekIndex(file, packets)}
		}
	}
	return streamAudio{decoder: decoder, tags: decoder.MetadataTags(), buffered: decoder.BufferedInput, format: name}, nil
}

func readOggAudioTags(source io.Reader) (tagdata.Result, string, error) {
	packets := newOggPackets(source)
	format, err := selectOggAudio(packets, nil)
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

func readOggHeaderPacket(packets *ogg.Reader) ([]byte, error) {
	packet, err := packets.Next()
	if err != nil {
		return nil, oggRequired(err)
	}
	return packet.Data, nil
}

func readOggComments(payload []byte) (tagdata.Result, error) {
	var tags tagdata.Result
	err := tagdata.ReadVorbisComments(io.NewSectionReader(bytes.NewReader(payload), 0, int64(len(payload))), &tags)
	return tags, err
}
