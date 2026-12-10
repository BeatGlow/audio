package m4a

import "errors"

const (
	boxFileType          = "ftyp"
	boxMovie             = "moov"
	boxMediaData         = "mdat"
	boxTrack             = "trak"
	boxMedia             = "mdia"
	boxMediaInfo         = "minf"
	boxSampleTable       = "stbl"
	boxSampleDescription = "stsd"
	boxSampleSize        = "stsz"
	boxSampleToChunk     = "stsc"
	boxChunkOffset       = "stco"
	boxALAC              = "alac"
	boxFLAC              = "fLaC"
	boxFLACConfig        = "dfLa"
)

const (
	boxAAC             = "mp4a"
	boxESDescriptor    = "esds"
	boxEdit            = "edts"
	boxEditList        = "elst"
	boxSampleGroupDesc = "sgpd"
	boxSampleGroup     = "sbgp"
	rollGroupType      = "roll"

	esDescriptorTag        = 0x03
	decoderConfigTag       = 0x04
	decoderSpecificInfoTag = 0x05
	slConfigTag            = 0x06
	mpeg4AudioObjectType   = 0x40
	audioStreamType        = 0x05
	maxAudioConfig         = 4096
)

// MaxPacketSize and MaxPackets bound the packets one track can hold.
const (
	MaxPacketSize = 4 << 20
	MaxPackets    = 1 << 20
)

var errLayout = errors.New("mp4: invalid audio sample table")
