package alsa

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	devPath     = "/dev"
	procPath    = "/proc"
	cardPath    = devPath + "/snd"
	modulesPath = procPath + "/asound/modules"
)

const (
	pcmPlayback = iota
	pcmCapture
)

// Card is an open handle to the control device of an ALSA sound card. Close it
// when done.
type Card struct {
	Path    string  // Control device node, such as /dev/snd/controlC0.
	ID      string  // Short identifier of the card, such as "PCH".
	Name    string  // Name of the card as the driver reports it.
	Driver  string  // Name of the kernel driver, such as "snd_hda_intel".
	Index   int     // Card number, as in hw:Index.
	Version Version // Version of the ALSA control interface.

	fh   *os.File
	fd   uintptr
	info cardInfo
}

// Open a handle to a card by number.
func Open(index int) (*Card, error) {
	card := &Card{
		Path:  filepath.Join(cardPath, fmt.Sprintf("controlC%d", index)),
		Index: index,
	}

	var err error
	if card.fh, err = os.Open(card.Path); err != nil {
		return nil, err
	}
	card.fd = card.fh.Fd()

	if err = ioctl(card.fd, ioctlPointer(cmdRead, &card.Version, cmdControlVersion), &card.Version); err != nil {
		_ = card.fh.Close()
		return card, err
	}
	if err = ioctl(card.fd, ioctlPointer(cmdRead, &card.info, cmdControlCardInfo), &card.info); err != nil {
		_ = card.fh.Close()
		return card, err
	}

	card.ID = cstr(card.info.ID[:])
	card.Name = cstr(card.info.Name[:])
	card.Driver = cstr(card.info.Driver[:])
	return card, nil
}

// OpenDriver opens a handle to a card by driver name.
func OpenDriver(name string) (*Card, error) {
	f, err := os.Open(modulesPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) < 2 {
			continue
		}
		if index, err := strconv.Atoi(fields[0]); err == nil && strings.EqualFold(fields[1], name) {
			return Open(index)
		}
	}
	if err := s.Err(); err != nil {
		return nil, fmt.Errorf("alsa: scan card modules: %w", err)
	}

	return nil, fmt.Errorf("alsa: no card for driver %q was found", name)
}

// List all available cards.
func List() ([]*Card, error) {
	infos, err := os.ReadDir(cardPath)
	if err != nil {
		return nil, err
	}

	sort.Slice(infos, func(i, j int) bool {
		return strings.Compare(infos[i].Name(), infos[j].Name()) < 0
	})

	var cards []*Card
	for _, info := range infos {
		var index int
		if _, err = fmt.Sscanf(info.Name(), "controlC%d", &index); err != nil {
			continue
		}

		var card *Card
		if card, err = Open(index); err != nil {
			return cards, err
		}

		cards = append(cards, card)
	}

	return cards, nil
}

func (card *Card) Close() error {
	return card.fh.Close()
}

// Devices lists one descriptor per available PCM direction on the open card.
// For an ALSA hardware PCM name, use hw:<card index>,<device index> with
// [OpenPlayback]. Read the negotiated format with [Playback.PCMFormat].
func (card *Card) Devices() ([]*Device, error) {
	return card.devices(ioctl)
}

func (card *Card) devices(control func(uintptr, ioctlCommand, any) error) ([]*Device, error) {
	var devs []*Device
	next := int32(-1)
	for {
		if err := control(card.fd, ioctlPointer(cmdRead, &next, cmdControlPCMNextDevice), &next); err != nil {
			return nil, err
		}
		if next == -1 {
			return devs, nil
		}

		for stream := int32(pcmPlayback); stream <= pcmCapture; stream++ {
			info := pcmInfo{
				Device: uint32(next),
				Card:   int32(card.Index),
				Stream: stream,
			}
			if err := control(card.fd, ioctlPointer(cmdRead|cmdWrite, &info, cmdControlPCMInfo), &info); err != nil {
				continue
			}
			direction := "p"
			if stream == pcmCapture {
				direction = "c"
			}
			devs = append(devs, &Device{
				Type:      PCM,
				Index:     int(next),
				Path:      fmt.Sprintf("%s/pcmC%dD%d%s", cardPath, card.Index, next, direction),
				Name:      cstr(info.Name[:]),
				CanPlay:   stream == pcmPlayback,
				CanRecord: stream == pcmCapture,
			})
		}
	}
}

type cardInfo struct {
	Card       int32
	_          int32
	ID         [16]byte
	Driver     [16]byte
	Name       [32]byte
	LongName   [80]byte
	_          [16]byte
	MixerName  [80]byte
	Components [128]byte
}

type pcmInfo struct {
	Device          uint32   /* RO/WR (control): device number */
	Subdevice       uint32   /* RO/WR (control): subdevice number */
	Stream          int32    /* RO/WR (control): stream direction */
	Card            int32    /* R: card number */
	ID              [64]byte /* ID (user selectable) */
	Name            [80]byte /* name of this device */
	Subname         [32]byte /* subdevice name */
	DevClass        int32    /* SNDRV_PCM_CLASS_* */
	DevSubclass     int32    /* SNDRV_PCM_SUBCLASS_* */
	SubdevicesCount uint32
	SubdevicesAvail uint32
	SyncID          [16]byte /* hardware synchronization ID */
	_               [64]byte /* reserved for future... */
}
