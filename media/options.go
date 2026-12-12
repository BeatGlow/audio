package media

import (
	"errors"
	"fmt"
	"io"

	"github.com/BeatGlow/audio"
)

// readerConfig holds the settings collected from ReaderOptions.
type readerConfig struct {
	sampleRate     int
	track          int
	trackSelected  bool
	stream         int
	streamSelected bool
	icyInterval    int
	icyStation     string
	packetLimit    int
	openFile       func(name string) (io.ReadSeeker, error)
	inputName      string
	output         audio.Encoding
	readLimit      int64
	metadata       MetadataMode
	noFullScan     bool

	// describe asks for stream descriptions only, which lets a container
	// answer forward-only input that it could not decode.
	describe bool

	// cacheReads caches small reads of a random-access input, for Probe.
	cacheReads bool
}

// ReaderOption configures NewReader.
type ReaderOption func(*readerConfig) error

// WithRateHz requests output at rateHz. The reader resamples when the
// decoder's rate differs. For a tracker module, the rate goes to the
// renderer and the reader resamples only if it renders at another rate.
func WithRateHz(rateHz int) ReaderOption {
	return func(c *readerConfig) error {
		if rateHz <= 0 {
			return fmt.Errorf("%w: %d Hz", audio.ErrUnsupportedSampleRate, rateHz)
		}
		c.sampleRate = rateHz
		return nil
	}
}

// WithOutputEncoding tells the reader the encoding the caller stores the
// output in. A rendered module that ends once its output falls silent
// measures silence against one least significant bit of it. Decoders ignore
// it, and the reader still delivers samples of its own type.
func WithOutputEncoding(e audio.Encoding) ReaderOption {
	return func(c *readerConfig) error {
		switch {
		case e.Kind == audio.FloatPCM && (e.Bits == 32 || e.Bits == 64),
			(e.Kind == audio.SignedPCM || e.Kind == audio.UnsignedPCM) && e.Bits >= 1 && e.Bits <= 64:
			c.output = e
			return nil
		}
		return fmt.Errorf("%w: output encoding %+v", audio.ErrFormat, e)
	}
}

// WithTrack selects one program by its source number, such as a disc track.
// A container without programs fails with ErrTrackSelectionUnsupported.
func WithTrack(number int) ReaderOption {
	return func(c *readerConfig) error {
		if number < 0 {
			return fmt.Errorf("%w: %d", audio.ErrInvalidTrack, number)
		}
		c.track, c.trackSelected = number, true
		return nil
	}
}

// WithStream chooses a stream by its index among the demuxer's streams. The
// default is the first stream a registered codec can decode. An explicit
// choice also keeps the reader on that stream when a chained file starts a
// new link.
func WithStream(index int) ReaderOption {
	return func(c *readerConfig) error {
		if index < 0 {
			return fmt.Errorf("%w: stream %d", ErrUnsupported, index)
		}
		c.stream, c.streamSelected = index, true
		return nil
	}
}

// WithICY sets the audio byte interval and station name of an ICY stream.
// The input is then forward-only.
func WithICY(interval int, station string) ReaderOption {
	return func(c *readerConfig) error {
		if interval <= 0 {
			return errors.New("media: ICY metadata interval must be positive")
		}
		c.icyInterval, c.icyStation = interval, station
		return nil
	}
}

// WithPacketLimit bounds the number of packets the reader takes from the
// demuxer. Reading past it fails with ErrPacketLimit. Zero means no limit.
// The limit also goes to the demuxer through DemuxOptions.
func WithPacketLimit(n int) ReaderOption {
	return func(c *readerConfig) error {
		if n < 0 {
			return fmt.Errorf("%w: negative limit %d", ErrPacketLimit, n)
		}
		c.packetLimit = n
		return nil
	}
}

// WithOpenFile sets how containers open files next to the input, such as the
// correction file of a hybrid WavPack file. Without it, an input that is a
// file, an *os.File or a type that wraps one and has a Name method, opens
// siblings in the file's own directory. The reader that open returns is
// closed by the demuxer if it is an io.Closer. A missing file must return an
// error that matches fs.ErrNotExist.
func WithOpenFile(open func(name string) (io.ReadSeeker, error)) ReaderOption {
	return func(c *readerConfig) error {
		if open == nil {
			return errors.New("media: nil open function")
		}
		c.openFile = open
		return nil
	}
}

// WithInputName gives the base name of the input, such as "album.wv", so a
// container can look for sibling files by name through WithOpenFile. An
// *os.File input is named by its file.
func WithInputName(name string) ReaderOption {
	return func(c *readerConfig) error {
		c.inputName = name
		return nil
	}
}

// WithReadLimit bounds the bytes read from the input. A read that would pass
// it fails with an error that wraps ErrReadLimit. Zero means no limit. The
// limit applies to Probe, ProbeReader and NewReader. Files opened through
// WithOpenFile, and the handle that an input container such as an optical
// drive reads itself, are not counted.
func WithReadLimit(n int64) ReaderOption {
	return func(c *readerConfig) error {
		if n < 0 {
			return fmt.Errorf("%w: negative limit %d", ErrReadLimit, n)
		}
		c.readLimit = n
		return nil
	}
}

// WithMetadataMode selects how much metadata containers read. The default is
// MetadataAll. MetadataTextOnly skips artwork, so a seekable input does not
// read it and a forward-only input does not keep it in memory.
func WithMetadataMode(mode MetadataMode) ReaderOption {
	return func(c *readerConfig) error {
		if mode > MetadataNone {
			return fmt.Errorf("media: unknown metadata mode %d", mode)
		}
		c.metadata = mode
		return nil
	}
}

// WithoutFullScan keeps the reader from reading the whole input to find a
// length or a seek point. Probe then reports a length only when the header
// gives one or a container can estimate it, and a seek in a container that
// would otherwise index the file may land near the requested time instead
// of on it. It reaches demuxers as DemuxOptions.NoFullScan.
func WithoutFullScan() ReaderOption {
	return func(c *readerConfig) error {
		c.noFullScan = true
		return nil
	}
}

func newReaderConfig(options []ReaderOption) (readerConfig, error) {
	var c readerConfig
	for _, option := range options {
		if option == nil {
			return c, errors.New("media: nil reader option")
		}
		if err := option(&c); err != nil {
			return c, err
		}
	}
	return c, nil
}
