package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"time"

	mp4aac "github.com/Eyevinn/mp4ff/aac"
	aac "github.com/arabian9ts/aac-go"
	"github.com/arabian9ts/aac-go/adts"

	"github.com/BeatGlow/audio/internal/m4a"
)

const (
	// An ADTS frame's length is 13 bits, including the header.
	maxADTSFrame = (1 << 13) - 1
	// Bound the work and the size of the compressed packet indexes.
	maxWaveformPackets = 1 << 20
	maxWaveformMP4Box  = 4 << 20
	aacLCADTSProfile   = mp4aac.AAClc - 1
)

var errWaveformPacketLimit = errors.New("waveform exceeds the compressed packet limit")

func measureADTS(ctx context.Context, stream io.Reader, wave *fileWaveform) error {
	decoder, err := aac.NewDecoder()
	if err != nil {
		return err
	}
	var packet [maxADTSFrame]byte
	for range maxWaveformPackets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := io.ReadFull(stream, packet[:adts.HeaderSize]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		frame, err := adts.Parse(packet[:adts.HeaderSize])
		if err != nil {
			return err
		}
		if frame.Profile != aacLCADTSProfile || frame.NumRawDataBlocks != 0 ||
			frame.ChannelConfiguration < 1 || frame.ChannelConfiguration > WaveformChannels ||
			frame.FrameLength <= frame.PayloadOffset() {
			return ErrWaveformFormat
		}
		if _, err := io.ReadFull(stream, packet[adts.HeaderSize:frame.FrameLength]); err != nil {
			return err
		}
		pcm, err := decoder.Decode(packet[:frame.FrameLength])
		if err != nil {
			return err
		}
		addAACPeaks(wave, pcm, decoder.Channels())
	}
	return errWaveformPacketLimit
}

// Bound metadata and sample reads before the MP4 reader can accumulate a
// file-declared payload. The source checks cancellation on each read.
type waveformMP4Input struct {
	*io.SectionReader
	remaining int64
}

func (r *waveformMP4Input) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, errors.New("MP4 waveform read limit exceeded")
	}
	n, err := r.SectionReader.Read(p[:min(int64(len(p)), r.remaining)])
	r.remaining -= int64(n)
	return n, err
}

func measureMP4AAC(ctx context.Context, stream *io.SectionReader, wave *fileWaveform) error {
	if err := validateMP4WaveformPackets(stream); err != nil {
		return err
	}
	input := &waveformMP4Input{SectionReader: stream, remaining: 8 << 20}
	media, err := m4a.NewReader(input, m4a.WithMaxBoxBuffer(maxWaveformMP4Box), m4a.WithMaxSamples(maxWaveformPackets))
	if err != nil {
		return err
	}
	info := media.Info()
	if info.FrameCount > maxWaveformPackets {
		return errWaveformPacketLimit
	}
	header, err := aacLCTransportHeader(info.ASC)
	if err != nil {
		return err
	}
	decoder, err := aac.NewDecoder()
	if err != nil {
		return err
	}

	skip := int64(0)
	remaining := int64(-1)
	if info.Duration > 0 {
		remaining = durationSamples(info.Duration, info.SampleRate)
		frame, firstSample, err := media.SeekTime(0)
		if err != nil {
			return err
		}
		skip = int64(frame)*aac.SamplesPerFrame + firstSample
		if frame != 0 {
			if err := media.SeekSample(0); err != nil {
				return err
			}
		}
	}

	channels := int(header.ChannelConfiguration)
	var packet [maxADTSFrame]byte
	for range maxWaveformPackets {
		if err := ctx.Err(); err != nil {
			return err
		}
		if remaining == 0 {
			return nil
		}
		input.remaining = maxWaveformMP4Box
		n, err := media.ReadFrameInto(packet[adts.HeaderSize:])
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		header.FrameLength = n + adts.HeaderSize
		framing, err := adts.Build(header)
		if err != nil {
			return err
		}
		copy(packet[:], framing)
		pcm, err := decoder.Decode(packet[:header.FrameLength])
		if err != nil {
			return err
		}
		first := min(int64(len(pcm)/channels), skip)
		skip -= first
		stop := int64(len(pcm) / channels)
		if remaining >= 0 {
			stop = first + min(stop-first, remaining)
			remaining -= stop - first
		}
		addAACPeaks(wave, pcm[int(first)*channels:int(stop)*channels], channels)
	}
	return errWaveformPacketLimit
}

// Bound sample counts before the MP4 reader validates classic tables or
// expands fragmented runs.
func validateMP4WaveformPackets(stream *io.SectionReader) error {
	budget := 65_536
	var samples uint64
	paths := [...][]string{
		{"moov", "trak", "mdia", "minf", "stbl", "stsz"},
		{"moof", "traf", "trun"},
	}
	var scan func(int64, int64, []string) error
	scan = func(begin, end int64, path []string) error {
		next := begin
		var failure error
		walkMediaAtoms(stream, begin, end, &budget, func(atom mediaAtom) bool {
			next = atom.end
			if len(path) == 0 {
				for _, candidate := range paths {
					if atom.name == candidate[0] {
						failure = scan(atom.body, atom.end, candidate[1:])
						break
					}
				}
			} else if atom.name == path[0] {
				if len(path) > 1 {
					failure = scan(atom.body, atom.end, path[1:])
				} else {
					count, err := mp4WaveformSampleCount(stream, atom)
					samples += uint64(count)
					failure = err
					if samples > maxWaveformPackets {
						failure = errWaveformPacketLimit
					}
				}
			}
			return failure != nil
		})
		if failure != nil {
			return failure
		}
		if end-next >= 8 {
			return errors.New("could not validate MP4 waveform box bounds")
		}
		return nil
	}
	return scan(0, stream.Size(), nil)
}

func mp4WaveformSampleCount(stream io.ReaderAt, atom mediaAtom) (uint32, error) {
	var header [12]byte
	// Both boxes begin with version and flags. stsz then has sample_size.
	size := 8
	if atom.name == "stsz" {
		size = 12
	}
	if atom.end-atom.body < int64(size) {
		return 0, io.ErrUnexpectedEOF
	}
	if _, err := stream.ReadAt(header[:size], atom.body); err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(header[size-4 : size]), nil
}

func aacLCTransportHeader(asc []byte) (adts.Header, error) {
	if len(asc) < 2 {
		return adts.Header{}, io.ErrUnexpectedEOF
	}
	// GASpecificConfig begins after the channel configuration. An explicit
	// sampling frequency adds three bytes before it. Refuse non-1024-sample
	// frames and streams that depend on a separate core coder.
	flagsByte := 1
	if (asc[0]&7)<<1|asc[1]>>7 == 15 {
		flagsByte += 3
	}
	if len(asc) <= flagsByte || asc[flagsByte]&0x06 != 0 {
		return adts.Header{}, ErrWaveformFormat
	}
	config, err := mp4aac.DecodeAudioSpecificConfig(bytes.NewReader(asc))
	if err != nil {
		return adts.Header{}, err
	}
	rate, known := mp4aac.ReverseFrequencies[config.SamplingFrequency]
	if !known || config.ObjectType != mp4aac.AAClc ||
		config.ChannelConfiguration < 1 || config.ChannelConfiguration > WaveformChannels {
		return adts.Header{}, ErrWaveformFormat
	}
	return adts.Header{
		Profile: aacLCADTSProfile, SamplingFrequencyIndex: rate,
		ChannelConfiguration: config.ChannelConfiguration, BufferFullness: 0x7ff,
	}, nil
}

func durationSamples(d time.Duration, rate int) int64 {
	seconds, fraction := d/time.Second, d%time.Second
	return int64(seconds)*int64(rate) + (int64(fraction)*int64(rate)+int64(time.Second)/2)/int64(time.Second)
}

func addAACPeaks(wave *fileWaveform, pcm []int16, channels int) {
	for i := 0; i < len(pcm); i += channels {
		wave.add(waveformStereoMagnitude(StereoSample{
			Left: float32(pcm[i]) / 32768, Right: float32(pcm[i+channels-1]) / 32768,
		}))
	}
}
