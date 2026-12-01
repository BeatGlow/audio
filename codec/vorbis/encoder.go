package vorbis

import (
	"context"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/BeatGlow/audio"
	matroskastream "github.com/BeatGlow/audio/codec/matroska/bitstream"
	"github.com/BeatGlow/audio/codec/ogg"
	"github.com/BeatGlow/audio/codec/vorbis/bitstream"
	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

const maxChannels = 8

// Ogg encodes planar Float32 PCM as Ogg Vorbis. It accepts the standard Vorbis
// speaker layouts from mono through 7.1, with the input planes in any order.
type Ogg struct {
	// Quality is the VBR quality on a scale from -1 to 10. The zero value
	// selects the default quality of 3.
	Quality float64
}

// Matroska encodes planar Float32 PCM as Vorbis in a single audio track.
// It accepts the same PCM rates and layouts as [Ogg].
type Matroska struct {
	// WebM selects the WebM document profile.
	WebM bool
	// Quality is the VBR quality on a scale from -1 to 10. Zero uses 3.
	Quality float64
}

var (
	_ audio.EncoderSpec           = Ogg{}
	_ audio.EncoderSpec           = Matroska{}
	_ audio.EncodeStream[float32] = (*encoder)(nil)
)

// OpenEncoder implements audio.EncoderSpec.
func (m Matroska) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, err := newEncoder(config, m.Quality)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if frames, known := config.FrameCount(); known {
		// Even an empty stream encodes one audio packet after priming.
		// Account for its full decoded duration before DiscardPadding.
		if frames > math.MaxInt64-blockHop {
			return nil, audio.ErrEncodeFrameCount
		}
		coded := (max(1, frames) + blockHop - 1) / blockHop * blockHop
		if _, ok := audio.TimeAtFrame(coded, e.rate); !ok {
			return nil, audio.ErrEncodeFrameCount
		}
	}
	comments, err := tagdata.BuildVorbisComments(tag.Metadata{}, tagdata.VorbisCommentOptions{})
	if err != nil {
		return nil, err
	}
	headers := vorbisWriteHeaders(e.rate, len(e.order), comments)
	private := []byte{2} // Xiph lacing stores the lengths of the first two headers.
	for _, header := range headers[:2] {
		size := len(header)
		for size >= 255 {
			private = append(private, 255)
			size -= 255
		}
		private = append(private, byte(size))
	}
	for _, header := range headers {
		private = append(private, header...)
	}
	e.matroska, err = matroskastream.NewWriter(w, matroskastream.Track{
		CodecID: "A_VORBIS", CodecPrivate: private, SampleRate: e.rate, Channels: len(e.order),
	}, matroskastream.WriteOptions{
		WebM: m.WebM, Metadata: config.Metadata(), StrictMetadata: config.StrictMetadata(),
	})
	if err != nil {
		return nil, err
	}
	return e, nil
}

// OpenEncoder implements audio.EncoderSpec.
func (o Ogg) OpenEncoder(ctx context.Context, w io.Writer, config audio.EncodeConfig) (audio.EncodeBackend, error) {
	e, err := newEncoder(config, o.Quality)
	if err != nil {
		return nil, err
	}
	metadata := config.Metadata()
	if config.StrictMetadata() && len(metadata.Artwork()) != 0 {
		return nil, fmt.Errorf("%w: Vorbis artwork", audio.ErrUnsupportedEncodeOption)
	}
	comments, err := tagdata.BuildVorbisComments(metadata, tagdata.VorbisCommentOptions{
		Strict:   config.StrictMetadata(),
		Reserved: []tagdata.ReservedVorbisField{{Name: "METADATA_BLOCK_PICTURE"}},
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	e.out = ogg.NewWriter(w)
	for _, packet := range vorbisWriteHeaders(e.rate, len(e.order), comments) {
		if err := e.out.WriteHeaderPacket(packet); err != nil {
			return nil, err
		}
	}
	if err := e.out.Flush(); err != nil {
		return nil, err
	}
	return e, nil
}

func vorbisWriteHeaders(rate, channels int, comments tagdata.VorbisComments) [3][]byte {
	const commentPrefix = "\x03vorbis"
	comment := make([]byte, 0, len(commentPrefix)+comments.Size+1)
	comment = comments.AppendTo(append(comment, commentPrefix...))
	comment = append(comment, 1) // Vorbis comment framing bit.
	return [3][]byte{identificationPacket(rate, channels), comment, setupPacket()}
}

func newEncoder(config audio.EncodeConfig, quality float64) (*encoder, error) {
	pcm := config.PCMFormat()
	if pcm.Encoding.Kind != audio.FloatPCM || pcm.Encoding.Bits != 32 {
		return nil, fmt.Errorf("%w: Vorbis encoder requires Float32 PCM", audio.ErrFormat)
	}
	if pcm.RateHz <= 0 || uint64(pcm.RateHz) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: unsupported Vorbis input sample rate %d", audio.ErrFormat, pcm.RateHz)
	}
	channels := len(pcm.Layout)
	if channels < 1 || channels > maxChannels {
		return nil, fmt.Errorf("%w: Vorbis encoder requires 1 to 8 channels", audio.ErrFormat)
	}
	order := make([]int, channels)
	for i, speaker := range bitstream.Layout(channels) {
		order[i] = slices.Index(pcm.Layout, speaker)
		if order[i] < 0 {
			return nil, fmt.Errorf("%w: unsupported Vorbis speaker layout %v", audio.ErrFormat, pcm.Layout)
		}
	}
	if !(quality >= -1 && quality <= 10) {
		return nil, fmt.Errorf("%w: Vorbis quality %g is outside -1 to 10", audio.ErrUnsupportedEncodeOption, quality)
	}

	if quality == 0 {
		quality = 3
	}
	return &encoder{
		rate: pcm.RateHz, order: order, pcm: make([][blockSize]float32, channels),
		packet: packetEncoder{
			channels: make([]channelSpectrum, channels),
			target:   32 * math.Exp2(quality/4),
		},
		used: blockHop, // The first block is centered on input frame zero.
	}, nil
}

type encoder struct {
	out      *ogg.Writer
	matroska *matroskastream.Writer
	rate     int
	order    []int
	pcm      [][blockSize]float32
	packet   packetEncoder
	used     int
	primed   bool
	frames   int64
	granule  int64
}

func (e *encoder) WriteFrames(src audio.Buffer[float32]) (int, error) {
	frames := src.Frames()
	if int64(frames) > math.MaxInt64-e.frames {
		return 0, fmt.Errorf("%w: Vorbis granule exceeds 63 bits", audio.ErrEncodeFrameCount)
	}
	written := 0
	for written < frames {
		count := min(frames-written, blockSize-e.used)
		for ch, input := range e.order {
			for i, sample := range src[input][written : written+count] {
				if math.IsNaN(float64(sample)) {
					sample = 0
				}
				e.pcm[ch][e.used+i] = min(max(sample, -1), 1)
			}
		}
		e.used += count
		if e.used == blockSize {
			granule := e.granule
			if e.primed {
				granule += blockHop
			}
			if err := e.writePacket(granule); err != nil {
				return written, err
			}
		}
		written += count
		e.frames += int64(count)
	}
	return written, nil
}

func (e *encoder) Finish() error {
	// The first packet establishes the overlap and produces no PCM. Even
	// an empty stream gets a priming packet followed by an EOS packet.
	if !e.primed {
		e.padBlock()
		if err := e.writePacket(0); err != nil {
			return err
		}
	}
	for e.frames-e.granule > blockHop {
		e.padBlock()
		if err := e.writePacket(e.granule + blockHop); err != nil {
			return err
		}
	}

	// Give the final packet its own EOS page so readers can apply its trim
	// against a preceding granule, including when the stream is very short.
	if e.out != nil {
		if err := e.out.Flush(); err != nil {
			return err
		}
	}
	e.padBlock()
	if err := e.writePacket(e.frames); err != nil {
		return err
	}
	if e.matroska != nil {
		return e.matroska.Finish()
	}
	return e.out.Finish()
}

func (e *encoder) Release() error {
	*e = encoder{}
	return nil
}

func (e *encoder) padBlock() {
	for ch := range e.pcm {
		clear(e.pcm[ch][e.used:])
	}
}

func (e *encoder) writePacket(granule int64) error {
	data := e.packet.encode(e.pcm)
	var err error
	if e.matroska == nil {
		err = e.out.WritePacket(data, granule)
	} else {
		err = e.writeMatroskaPacket(data, granule)
	}
	if err != nil {
		return err
	}
	for ch := range e.pcm {
		copy(e.pcm[ch][:blockHop], e.pcm[ch][blockHop:])
	}
	e.used, e.primed, e.granule = blockHop, true, granule
	return nil
}

func (e *encoder) writeMatroskaPacket(data []byte, granule int64) error {
	packet := matroskastream.AudioPacket{Data: data}
	if e.primed {
		if e.granule > math.MaxInt64-blockHop {
			return audio.ErrEncodeFrameCount
		}
		start, _ := audio.TimeAtFrame(e.granule, e.rate)
		end, ok := audio.TimeAtFrame(e.granule+blockHop, e.rate)
		if !ok {
			return audio.ErrEncodeFrameCount
		}
		presentedEnd, _ := audio.TimeAtFrame(granule, e.rate)
		packet.Timestamp = start
		packet.Duration = end - start
		packet.DiscardPadding = end - presentedEnd
	}
	return e.matroska.WritePacket(packet)
}
