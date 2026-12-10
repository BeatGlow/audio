// Package psid parses PSID and RSID tune files (SID file format versions 1
// to 5) as described in the HVSC SID file format document.
package psid

import (
	"errors"
	"fmt"
	"time"
)

// Sentinel errors returned (wrapped) by Parse and Timing.
var (
	// ErrBadMagic means the file does not start with "PSID" or "RSID".
	ErrBadMagic = errors.New("psid: bad magic")
	// ErrUnsupportedVersion means the version is not 1 to 5, or an RSID file uses version 1.
	ErrUnsupportedVersion = errors.New("psid: unsupported version")
	// ErrTruncated means the header or the C64 data is shorter than the format requires.
	ErrTruncated = errors.New("psid: truncated")
	// ErrInvalidHeader means a header field holds a value the format does not allow.
	ErrInvalidHeader = errors.New("psid: invalid header field")
	// ErrDataRange means the C64 data would run past $FFFF.
	ErrDataRange = errors.New("psid: data runs past $FFFF")
	// ErrStartSong means the start song is outside 1 to the song count.
	ErrStartSong = errors.New("psid: start song out of range")
	// ErrRSID means an RSID file breaks one of the constraints the format lists.
	ErrRSID = errors.New("psid: RSID constraint violated")
	// ErrSubtune means a subtune number is outside 1 to the song count.
	ErrSubtune = errors.New("psid: subtune out of range")
)

// Clock is the video standard a tune was written for (flags bits 2-3).
type Clock uint8

// Clock values.
const (
	ClockUnknown Clock = iota
	ClockPAL
	ClockNTSC
	ClockPALNTSC
)

// SIDModel is the chip model a tune was written for (flags bits 4-9).
// For the second and third SID, SIDModelUnknown means the same model as the first.
type SIDModel uint8

// SIDModel values.
const (
	SIDModelUnknown SIDModel = iota
	SIDModel6581
	SIDModel8580
	SIDModelBoth
)

// Timing is what drives a subtune: the vertical blank or a CIA 1 timer interrupt.
type Timing uint8

// Timing values.
const (
	TimingVBlank Timing = iota
	TimingCIA
)

// File is a parsed PSID or RSID tune. Fields hold the header values after
// validation; Body aliases the input slice passed to Parse.
type File struct {
	// RSID is true for RSID files and false for PSID files.
	RSID bool
	// Version is the header version, 1 to 5.
	Version uint16
	// LoadAddress is the effective load address, taken from the first two
	// data bytes when the header load address is 0.
	LoadAddress uint16
	// LoadInData reports that LoadAddress came from the first two data bytes.
	LoadInData bool
	// InitAddress is the raw header init address. 0 means LoadAddress.
	InitAddress uint16
	// PlayAddress is the raw header play address. 0 means the init routine installs the interrupt.
	PlayAddress uint16
	// Songs is the number of subtunes, 1 to 256.
	Songs int
	// StartSong is the default subtune, 1 to Songs.
	StartSong int
	// Speed holds one timing bit per subtune (see Timing).
	Speed uint32
	// Name, Author and Released are the header strings, trimmed at the first NUL.
	Name     string
	Author   string
	Released string

	// MUS is true when the data is in Compute!'s Sidplayer MUS format (flags bit 0).
	MUS bool
	// PlaySIDSpecific is true for PSID files that need PlaySID samples (flags bit 1).
	PlaySIDSpecific bool
	// C64BASIC is true for RSID files with a BASIC portion to run (flags bit 1).
	C64BASIC bool
	// Clock is the video standard (flags bits 2-3, version 2 and later).
	Clock Clock
	// SIDModel is the model of the first SID (flags bits 4-5, version 2 and later).
	SIDModel SIDModel
	// SID2Model is the model of the second SID (flags bits 6-7, version 3 and later).
	SID2Model SIDModel
	// SID3Model is the model of the third SID (flags bits 8-9, version 4).
	SID3Model SIDModel

	// StartPage and PageLength give the largest free page range for relocation (version 2 and later).
	StartPage  uint8
	PageLength uint8

	// SIDAddrs lists the addresses of the SID chips after the first, in
	// chip order: the second and third SID of version 3 and 4 headers, up to
	// 14 chips generated from the multi-SID configuration of version 5.
	// It is empty for a tune with one SID. The first chip is at $D400.
	SIDAddrs []uint16
	// SecondSID is the address of the second SID chip, or 0 when none is used
	// (version 3 and later). ThirdSID is the third (version 4 and later). Both
	// are the decoded header values; use SIDAddrs for the chips in use.
	SecondSID uint16
	ThirdSID  uint16

	// PanLayout and PanMode are the stereo hint of a version 5 header (flags
	// bits 6-9). Earlier versions leave them zero; see [File.Pan].
	PanLayout PanLayout
	PanMode   PanMode
	// FMOPL is true when the tune needs an FM OPL chip (version 5, flags bit 11).
	FMOPL bool
	// SongLengths holds the song lengths appended to a version 5 file (flags
	// bit 10), one per subtune, or nil when the file has none.
	SongLengths []time.Duration

	// Body is the C64 program data that follows the load address bytes. For a
	// version 5 file with embedded song lengths it ends before the table.
	Body []byte

	embedded bool // Flags bit 10: a song length table ends the file.
}

// Header field offsets and sizes from the format description.
const (
	offVersion    = 0x04
	offDataOffset = 0x06
	offLoad       = 0x08
	offInit       = 0x0a
	offPlay       = 0x0c
	offSongs      = 0x0e
	offStartSong  = 0x10
	offSpeed      = 0x12
	offName       = 0x16
	offAuthor     = 0x36
	offReleased   = 0x56
	offFlags      = 0x76
	offStartPage  = 0x78
	offPageLength = 0x79
	offSecondSID  = 0x7a
	offThirdSID   = 0x7b
	offMultiSID   = 0x7a // Version 5: count and address configuration.
	offSIDStart   = 0x7b // Version 5: address of the second SID.

	stringLen    = 32
	headerV1Size = 0x76
	headerV2Size = 0x7c
	rsidMinLoad  = 0x07e8
	maxSongs     = 256
	addrSIDBase  = 0xd000
	rsidRAMHigh1 = 0x9fff
	rsidRAMLow2  = 0xc000
	rsidRAMHigh2 = 0xcfff
)

// Parse validates a PSID or RSID file and returns its header fields and C64 data.
// Body aliases data, so the caller must not modify data while the File is in use.
func Parse(data []byte) (*File, error) {
	if len(data) < 4 {
		return nil, fmt.Errorf("%w: %d bytes, need a magic number", ErrTruncated, len(data))
	}
	f := &File{}
	switch string(data[:4]) {
	case "PSID":
	case "RSID":
		f.RSID = true
	default:
		return nil, fmt.Errorf("%w: %q", ErrBadMagic, data[:4])
	}
	if len(data) < offVersion+2 {
		return nil, fmt.Errorf("%w: no version field", ErrTruncated)
	}
	f.Version = be16(data[offVersion:])
	hdr := headerV2Size
	switch f.Version {
	case 1:
		hdr = headerV1Size
	case 2, 3, 4, 5:
	default:
		return nil, fmt.Errorf("%w: %d", ErrUnsupportedVersion, f.Version)
	}
	if f.RSID && f.Version == 1 {
		return nil, fmt.Errorf("%w: RSID needs version 2 to 5, got %d", ErrUnsupportedVersion, f.Version)
	}
	if len(data) < hdr {
		return nil, fmt.Errorf("%w: %d bytes, version %d header needs %d", ErrTruncated, len(data), f.Version, hdr)
	}
	if off := be16(data[offDataOffset:]); int(off) != hdr {
		return nil, fmt.Errorf("%w: data offset $%04X, want $%04X", ErrInvalidHeader, off, hdr)
	}

	loadField := be16(data[offLoad:])
	initField := be16(data[offInit:])
	playField := be16(data[offPlay:])
	songs := int(be16(data[offSongs:]))
	start := int(be16(data[offStartSong:]))
	if songs < 1 || songs > maxSongs {
		return nil, fmt.Errorf("%w: %d songs", ErrInvalidHeader, songs)
	}
	if start < 1 || start > songs {
		return nil, fmt.Errorf("%w: start song %d of %d", ErrStartSong, start, songs)
	}
	f.Songs = songs
	f.StartSong = start
	f.InitAddress = initField
	f.PlayAddress = playField
	f.Speed = be32(data[offSpeed:])
	if f.Version >= 5 {
		var ok bool
		if f.Name, f.Author, f.Released, ok = headerStringsV5(data); !ok {
			f.Name, f.Author, f.Released = headerStrings(data)
		}
	} else {
		f.Name, f.Author, f.Released = headerStrings(data)
	}

	if f.Version >= 2 {
		if err := f.parseV2(data); err != nil {
			return nil, err
		}
	}
	if f.RSID && (loadField != 0 || playField != 0 || f.Speed != 0) {
		return nil, fmt.Errorf("%w: load, play and speed must be 0, got $%04X $%04X $%08X",
			ErrRSID, loadField, playField, f.Speed)
	}

	rest := data[hdr:]
	body := rest
	if loadField == 0 {
		if len(rest) < 2 {
			return nil, fmt.Errorf("%w: no load address in data", ErrTruncated)
		}
		f.LoadAddress = le16(rest)
		f.LoadInData = true
		body = rest[2:]
	} else {
		f.LoadAddress = loadField
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("%w: no C64 data", ErrTruncated)
	}
	if int(f.LoadAddress)+len(body) > 0x10000 {
		return nil, fmt.Errorf("%w: load $%04X, %d bytes", ErrDataRange, f.LoadAddress, len(body))
	}
	f.Body = body
	if err := f.splitSongLengths(); err != nil {
		return nil, err
	}

	if f.RSID {
		if err := f.checkRSID(); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// parseV2 reads the version 2 to 4 fields: flags, relocation and extra SID addresses.
func (f *File) parseV2(data []byte) error {
	flags := be16(data[offFlags:])
	f.MUS = flags&1 != 0
	if f.RSID {
		f.C64BASIC = flags&2 != 0
	} else {
		f.PlaySIDSpecific = flags&2 != 0
	}
	f.Clock = Clock(flags >> 2 & 3)
	f.SIDModel = SIDModel(flags >> 4 & 3)
	switch f.Version {
	case 3, 4:
		f.SID2Model = SIDModel(flags >> 6 & 3)
		if f.Version == 4 {
			f.SID3Model = SIDModel(flags >> 8 & 3)
		}
	case 5:
		// All chips use the model of the first; bits 6-9 are the panning hint.
		f.PanLayout = PanLayout(flags >> 6 & 3)
		f.PanMode = PanMode(flags >> 8 & 3)
		f.FMOPL = flags&(1<<11) != 0
		f.embedded = flags&(1<<10) != 0
	}

	f.StartPage = data[offStartPage]
	f.PageLength = data[offPageLength]
	if (f.StartPage == 0 || f.StartPage == 0xff) && f.PageLength != 0 {
		return fmt.Errorf("%w: page length %d with start page $%02X", ErrInvalidHeader, f.PageLength, f.StartPage)
	}

	switch f.Version {
	case 3, 4:
		f.SecondSID = sidAddress(data[offSecondSID])
		if f.SecondSID != 0 {
			f.SIDAddrs = append(f.SIDAddrs, f.SecondSID)
		}
		if f.Version == 4 {
			f.ThirdSID = sidAddress(data[offThirdSID])
			if f.ThirdSID == f.SecondSID {
				f.ThirdSID = 0
			}
			if f.ThirdSID != 0 && f.SecondSID != 0 {
				f.SIDAddrs = append(f.SIDAddrs, f.ThirdSID)
			}
		}
	case 5:
		addrs, err := multiSIDAddrs(data[offMultiSID], data[offSIDStart])
		if err != nil {
			return err
		}
		if f.FMOPL {
			for _, a := range addrs {
				if a >= 0xdf00 {
					return fmt.Errorf("%w: SID at $%04X overlaps the FM OPL range $DF00-$DFFF", ErrInvalidHeader, a)
				}
			}
		}
		f.SIDAddrs = addrs
		if len(addrs) > 0 {
			f.SecondSID = addrs[0]
		}
		if len(addrs) > 1 {
			f.ThirdSID = addrs[1]
		}
	}
	return nil
}

// checkRSID applies the RSID rules that depend on the effective load and init addresses.
func (f *File) checkRSID() error {
	if f.LoadAddress < rsidMinLoad {
		return fmt.Errorf("%w: load address $%04X below $07E8", ErrRSID, f.LoadAddress)
	}
	if f.C64BASIC {
		if f.InitAddress != 0 {
			return fmt.Errorf("%w: init $%04X must be 0 with the C64 BASIC flag", ErrRSID, f.InitAddress)
		}
		return nil
	}
	initAddr := f.InitAddress
	if initAddr == 0 {
		initAddr = f.LoadAddress
	}
	if !rsidInitOK(initAddr) {
		return fmt.Errorf("%w: init address $%04X is in ROM or below $07E8", ErrRSID, initAddr)
	}
	return nil
}

// rsidInitOK reports whether addr is in the RSID init ranges $07E8-$9FFF or $C000-$CFFF.
func rsidInitOK(addr uint16) bool {
	return addr >= rsidMinLoad && addr <= rsidRAMHigh1 || addr >= rsidRAMLow2 && addr <= rsidRAMHigh2
}

// sidAddress decodes a second or third SID byte to $Dxx0. Invalid bytes give 0 (no SID).
func sidAddress(b byte) uint16 {
	inRange := b >= 0x42 && b <= 0x7f || b >= 0xe0 && b <= 0xfe
	if b&1 != 0 || !inRange {
		return 0
	}
	return addrSIDBase | uint16(b)<<4
}

// Timing reports whether subtune song (1-based) is driven by the vertical blank
// or by the CIA 1 timer. Version 1 files and PlaySID-specific files wrap
// the speed bits every 32 subtunes. Other files use bit 31 for every subtune
// above 32. Version 2 files are read as version 2NG, the form HVSC uses. RSID files always give TimingCIA: their speed bits are 0
// and the tune installs its own interrupt on the default CIA 1 timer.
func (f *File) Timing(song int) (Timing, error) {
	if song < 1 || song > f.Songs {
		return 0, fmt.Errorf("%w: %d of %d", ErrSubtune, song, f.Songs)
	}
	if f.RSID {
		return TimingCIA, nil
	}
	bit := min(song-1, 31)
	if f.Version == 1 || f.PlaySIDSpecific {
		bit = (song - 1) % 32
	}
	if f.Speed>>bit&1 != 0 {
		return TimingCIA, nil
	}
	return TimingVBlank, nil
}

func be16(b []byte) uint16 { return uint16(b[0])<<8 | uint16(b[1]) }

func le16(b []byte) uint16 { return uint16(b[0]) | uint16(b[1])<<8 }

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
