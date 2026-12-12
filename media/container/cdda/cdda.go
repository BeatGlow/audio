package cdda

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media"
)

// Name is the registered container name.
const Name = "cdda"

const (
	// RateHz is the sample rate of audio CDs.
	RateHz = 44100

	// CodecPCM is the codec of the stream.
	CodecPCM media.CodecID = "pcm-s16le"

	nativeID = "CD-DA"
)

// Container reads audio CDs.
type Container struct{}

var (
	_ media.DemuxContainer = Container{}
	_ media.InputContainer = Container{}
)

func init() {
	media.RegisterContainer(Container{})
	media.RegisterMapping(mapping{})
}

// Name implements media.Container.
func (Container) Name() string { return Name }

// Extensions implements media.Container.
func (Container) Extensions() []string { return []string{".cue"} }

// Probe implements media.DemuxContainer. A CUE sheet is plain text without a
// signature and a drive has no bytes to probe, so a disc is recognized by
// its handle only, through MatchInput.
func (Container) Probe(context.Context, io.ReaderAt, int64) (bool, error) { return false, nil }

// MatchInput implements media.InputContainer. It claims a Drive, an optical
// drive opened as a file, and a file with the extension .cue: an *os.File, or
// a regular fs.File, such as one opened from the fs.FS given to
// [media.WithFS], whose Stat names it.
func (Container) MatchInput(r io.Reader) bool {
	if _, ok := r.(Drive); ok {
		return true
	}
	if file, ok := r.(*os.File); ok {
		return file != nil && (isDevice(file) || strings.EqualFold(filepath.Ext(file.Name()), ".cue"))
	}
	file, ok := r.(interface{ Stat() (fs.FileInfo, error) })
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode().IsRegular() && strings.EqualFold(path.Ext(info.Name()), ".cue")
}

func errorf(format string, args ...any) error {
	return fmt.Errorf("cdda: "+format, args...)
}

// Drive is an input that reads the audio tracks of a disc.
type Drive interface {
	io.Reader // Reads nothing: the demuxer takes sectors from Tracks.
	Tracks() ([]Track, error)
}

// Device is an optical drive opened for audio. Use OpenDevice, or
// NewDevice for a file the caller opened with codec/cdda.OpenDrive.
type Device struct{ file *os.File }

var _ Drive = (*Device)(nil)

// OpenDevice opens an optical drive, such as /dev/sr0 on Linux or /dev/rdiskN
// on macOS. The caller closes the device.
func OpenDevice(path string) (*Device, error) {
	file, err := openDrive(path)
	if err != nil {
		return nil, errorf("%w", err)
	}
	return &Device{file}, nil
}

// NewDevice wraps a drive that the caller opened. Close closes the file.
func NewDevice(file *os.File) *Device { return &Device{file} }

// Read implements io.Reader. A device has no bytes of its own.
func (*Device) Read([]byte) (int, error) { return 0, io.EOF }

// Close closes the drive.
func (d *Device) Close() error { return d.file.Close() }

// Tracks reads the table of contents of the disc.
func (d *Device) Tracks() ([]Track, error) {
	tracks, err := deviceTracks(d.file)
	if err != nil {
		return nil, fmt.Errorf("read table of contents from %s: %w", d.file.Name(), err)
	}
	return tracks, nil
}

// mapping identifies the stream as 16-bit stereo PCM.
type mapping struct{}

func (mapping) Container() string    { return Name }
func (mapping) Codec() media.CodecID { return CodecPCM }

// Identify matches the native ID "CD-DA".
func (mapping) Identify(n media.NativeStream) (media.Stream, media.Match) {
	if n.ID != nativeID {
		return media.Stream{}, media.NoMatch
	}
	return media.Stream{
		Codec:    CodecPCM,
		NativeID: n.ID,
		Format:   n.Format,
		TimeBase: n.Format.RateHz,
		Frames:   media.NoTime,
	}, media.Matched
}

// Describe reports that discs are read only.
func (mapping) Describe(media.Stream) (media.NativeStream, []int, error) {
	return media.NativeStream{}, nil, errorf("%w: discs are read only", media.ErrUnsupported)
}

var errNoTracks = errors.New("disc has no stereo audio tracks")

var stereo = audio.Format{
	RateHz:   RateHz,
	Layout:   audio.Layout{audio.FrontLeft, audio.FrontRight},
	Encoding: audio.Encoding{Kind: audio.SignedPCM, Bits: 16},
}
