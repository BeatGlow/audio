// Package asf reads Windows Media Audio streams from ASF containers.
package asf

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/BeatGlow/audio/internal/tagdata"
	"github.com/BeatGlow/audio/tag"
)

// ErrUnsupported indicates a container or packet layout the reader cannot handle.
var ErrUnsupported = errors.New("unsupported ASF format")

// Format identifies the ASF container.
const Format = "ASF"

// Identifier identifies Windows Media Audio.
const Identifier = "WMA"

// Signature is the ASF Header Object identifier in wire order.
const Signature = "\x30\x26\xb2\x75\x8e\x66\xcf\x11\xa6\xd9\x00\xaa\x00\x62\xce\x6c"

// FormatName identifies WMA in an ASF container for codec errors.
const FormatName = Format + "/" + Identifier

// ASF Specification 01.20.05, sections 3, 5, 9.1 and 10.
const (
	asfDataGUID         = "\x36\x26\xb2\x75\x8e\x66\xcf\x11\xa6\xd9\x00\xaa\x00\x62\xce\x6c"
	asfContentGUID      = "\x33\x26\xb2\x75\x8e\x66\xcf\x11\xa6\xd9\x00\xaa\x00\x62\xce\x6c"
	asfFileGUID         = "\xa1\xdc\xab\x8c\x47\xa9\xcf\x11\x8e\xe4\x00\xc0\x0c\x20\x53\x65"
	asfStreamGUID       = "\x91\x07\xdc\xb7\xb7\xa9\xcf\x11\x8e\xe6\x00\xc0\x0c\x20\x53\x65"
	asfAudioGUID        = "\x40\x9e\x69\xf8\x4d\x5b\xcf\x11\xa8\xfd\x00\x80\x5f\x5c\x44\x2b"
	asfAudioSpreadGUID  = "\x50\xcd\xc3\xbf\x8f\x61\xcf\x11\x8b\xb2\x00\xaa\x00\xb4\xe2\x20"
	asfExtendedTagsGUID = "\x40\xa4\xd0\xd2\x07\xe3\xd2\x11\x97\xf0\x00\xa0\xc9\x5e\xa8\x50"
	asfHeaderExtGUID    = "\xb5\x03\xbf\x5f\x2e\xa9\xcf\x11\x8e\xe3\x00\xc0\x0c\x20\x53\x65"
	asfEncryptedGUID    = "\xfb\xb3\x11\x22\x23\xbd\xd2\x11\xb4\xb7\x00\xa0\xc9\x55\xfc\x6e"
	asfExtEncryptedGUID = "\x14\xe6\x8a\x29\x22\x26\x17\x4c\xb9\x35\xda\xe0\x7e\xe9\x28\x9c"
	asfAdvEncryptedGUID = "\x33\x85\x05\x43\x81\x69\xe6\x49\x9b\x74\xad\x12\xcb\x86\xd5\x8c"
	asfMetadataGUID     = "\xea\xcb\xf8\xc5\xaf\x5b\x77\x48\x84\x67\xaa\x8c\x44\xfa\x4c\xca"
	asfMetadataLibGUID  = "\x94\x1c\x31\x44\x98\x94\x4d\x49\xa1\x41\x1d\x13\x4e\x45\x70\x54"

	asfObjectHeader = 24
	asfFileHeader   = 30
	asfDataHeader   = 50
	asfMaxObject    = 4 << 20
	asfMaxPacket    = 1 << 20
	asfMaxObjects   = 4096
	asfMaxTags      = 4096
	asfMaxTagBytes  = 4 << 20
)

// Header contains the information needed to demux a WMA stream.
type Header struct {
	StreamNumber   uint8
	CodecConfig    []byte
	encrypted      bool
	spread         uint8
	fileProperties bool
	broadcast      bool
	minPacketSize  int
	maxPacketSize  int
	dataOffset     int64
	Metadata       tagdata.Result
	tagBytes       int64
}

// ReadHeader scans the ASF header, including tags when withTags is set.
func ReadHeader(src io.ReaderAt, size int64, withTags bool) (Header, error) {
	var info Header
	var header [asfFileHeader]byte
	if err := asfReadAt(src, header[:], 0); err != nil {
		return info, err
	}
	if string(header[:16]) != Signature {
		return info, ErrUnsupported
	}
	end := binary.LittleEndian.Uint64(header[16:])
	count := binary.LittleEndian.Uint32(header[24:])
	if end < asfFileHeader || end > uint64(size) || count > asfMaxObjects {
		return info, fmt.Errorf("invalid ASF Header Object size or object count")
	}
	info.dataOffset = int64(end)
	budget := asfMaxObjects
	err := info.walkObjects(src, asfFileHeader, int64(end), int(count), &budget, withTags, false)
	return info, err
}

func (info *Header) walkObjects(src io.ReaderAt, off, end int64, count int, budget *int, tags, extension bool) error {
	var header [asfObjectHeader]byte
	for count != 0 && off < end {
		if *budget == 0 || end-off < asfObjectHeader {
			return fmt.Errorf("invalid ASF object list at %d", off)
		}
		*budget--
		count--
		if err := asfReadAt(src, header[:], off); err != nil {
			return err
		}
		size := binary.LittleEndian.Uint64(header[16:])
		if size < asfObjectHeader || size > uint64(end-off) {
			return fmt.Errorf("invalid ASF object length %d at %d", size, off)
		}
		id := string(header[:16])
		body, length := off+asfObjectHeader, int64(size)-asfObjectHeader
		off += int64(size)
		switch id {
		case asfFileGUID:
			if info.fileProperties || extension || length < 80 {
				return fmt.Errorf("invalid ASF File Properties Object")
			}
			var fields [80]byte
			if err := asfReadAt(src, fields[:], body); err != nil {
				return err
			}
			info.fileProperties = true
			info.broadcast = binary.LittleEndian.Uint32(fields[64:])&1 != 0
			minPacket := binary.LittleEndian.Uint32(fields[68:])
			maxPacket := binary.LittleEndian.Uint32(fields[72:])
			if minPacket == 0 || minPacket > maxPacket || maxPacket > asfMaxPacket {
				return fmt.Errorf("invalid ASF data packet size range %d to %d", minPacket, maxPacket)
			}
			info.minPacketSize, info.maxPacketSize = int(minPacket), int(maxPacket)
		case asfStreamGUID:
			if info.StreamNumber == 0 {
				if err := info.readStream(src, body, length); err != nil {
					return err
				}
			}
		case asfEncryptedGUID, asfExtEncryptedGUID, asfAdvEncryptedGUID:
			info.encrypted = true
		case asfHeaderExtGUID:
			if extension || length < 22 {
				return fmt.Errorf("invalid ASF Header Extension Object")
			}
			var fields [22]byte
			if err := asfReadAt(src, fields[:], body); err != nil {
				return err
			}
			bytes := int64(binary.LittleEndian.Uint32(fields[18:]))
			if bytes > length-22 {
				return fmt.Errorf("invalid ASF Header Extension size")
			}
			if err := info.walkObjects(src, body+22, body+22+bytes, -1, budget, tags, true); err != nil {
				return err
			}
		case asfContentGUID, asfExtendedTagsGUID, asfMetadataGUID, asfMetadataLibGUID:
			if tags && length <= asfMaxTagBytes-info.tagBytes && len(info.Metadata.Texts) < asfMaxTags {
				info.tagBytes += length
				fields := make([]byte, int(length))
				if err := asfReadAt(src, fields, body); err != nil {
					return err
				}
				info.readTags(id, fields)
			}
		}
	}
	if count > 0 || off != end {
		return fmt.Errorf("ASF object count does not match the header size")
	}
	return nil
}

func (info *Header) readStream(src io.ReaderAt, offset, length int64) error {
	var fields [54]byte
	if length < int64(len(fields)) {
		return fmt.Errorf("short ASF Stream Properties Object")
	}
	if err := asfReadAt(src, fields[:], offset); err != nil {
		return err
	}
	if string(fields[:16]) != asfAudioGUID {
		return nil
	}
	formatSize := int64(binary.LittleEndian.Uint32(fields[40:]))
	correctionSize := int64(binary.LittleEndian.Uint32(fields[44:]))
	flags := binary.LittleEndian.Uint16(fields[48:])
	if formatSize < 18 || formatSize+correctionSize > length-int64(len(fields)) || flags&127 == 0 {
		return fmt.Errorf("invalid ASF audio stream properties")
	}
	formatOffset := offset + int64(len(fields))
	var formatTag [2]byte
	if err := asfReadAt(src, formatTag[:], formatOffset); err != nil {
		return err
	}
	switch binary.LittleEndian.Uint16(formatTag[:]) {
	case 0x000a, 0x0160, 0x0161, 0x0162, 0x0163:
	default:
		return nil
	}
	if formatSize > 18+65535 {
		return fmt.Errorf("ASF audio format is too large")
	}
	info.CodecConfig = make([]byte, int(formatSize))
	if err := asfReadAt(src, info.CodecConfig, formatOffset); err != nil {
		return err
	}
	info.StreamNumber = uint8(flags & 127)
	info.encrypted = info.encrypted || flags&0x8000 != 0
	if string(fields[16:32]) == asfAudioSpreadGUID && correctionSize != 0 {
		var spread [1]byte
		if err := asfReadAt(src, spread[:], formatOffset+formatSize); err != nil {
			return err
		}
		info.spread = spread[0]
	}
	return nil
}

func asfReadAt(src io.ReaderAt, data []byte, off int64) error {
	n, err := src.ReadAt(data, off)
	if n == len(data) {
		return nil
	}
	if err == nil || err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

func (info *Header) readTags(id string, body []byte) {
	cursor := asfBytes{remaining: body}
	if id == asfContentGUID {
		sizes := [5]uint16{}
		for i := range sizes {
			sizes[i] = cursor.word()
		}
		for i, name := range [...]string{"Title", "Author", "Copyright", "Description", "Rating"} {
			info.addTag(name, 0, cursor.take(uint32(sizes[i])))
		}
		return
	}
	for count := min(int(cursor.word()), asfMaxTags-len(info.Metadata.Texts)); count > 0 && !cursor.short; count-- {
		if id == asfExtendedTagsGUID {
			name := asfString(cursor.take(uint32(cursor.word())))
			kind := cursor.word()
			info.addTag(name, kind, cursor.take(uint32(cursor.word())))
			continue
		}
		cursor.word() // Reserved or language index.
		stream := cursor.word()
		nameSize, kind, valueSize := cursor.word(), cursor.word(), cursor.dword()
		name := asfString(cursor.take(uint32(nameSize)))
		value := cursor.take(valueSize)
		if stream == 0 {
			info.addTag(name, kind, value)
		}
	}
}

func (info *Header) addTag(name string, kind uint16, data []byte) {
	var value string
	switch {
	case kind == 0:
		value = asfString(data)
	case kind == 3 && len(data) == 4:
		value = strconv.FormatUint(uint64(binary.LittleEndian.Uint32(data)), 10)
	case kind == 4 && len(data) == 8:
		value = strconv.FormatUint(binary.LittleEndian.Uint64(data), 10)
	case kind == 5 && len(data) == 2:
		value = strconv.FormatUint(uint64(binary.LittleEndian.Uint16(data)), 10)
	}
	if name == "" || value == "" || len(info.Metadata.Texts) == asfMaxTags {
		return
	}
	var key tag.Key
	switch strings.ToLower(name) {
	case "title":
		key = tag.Title
	case "author", "artist":
		key = tag.Artists
	case "wm/albumtitle", "album":
		key = tag.Album
	case "wm/albumartist":
		key = tag.AlbumArtists
	case "wm/genre", "genre":
		key = tag.Genres
	case "wm/year", "date":
		key = tag.Date
	case "wm/tracknumber", "track":
		key = tag.TrackNumber
	case "wm/partofset":
		key = tag.DiscNumber
	}
	info.Metadata.Texts = append(info.Metadata.Texts, tagdata.Text{
		SourceTag: tagdata.SourceTag{Namespace: "asf", Name: name, Values: []string{value}},
		Key:       key,
	})
}

func asfString(data []byte) string {
	if len(data)%2 != 0 {
		return ""
	}
	words := make([]uint16, 0, len(data)/2)
	for len(data) >= 2 {
		word := binary.LittleEndian.Uint16(data)
		if word == 0 {
			break
		}
		words = append(words, word)
		data = data[2:]
	}
	return string(utf16.Decode(words))
}

// SampleRate reads the encoded rate from the ASF stream header.
func SampleRate(src io.ReaderAt, size int64) int {
	info, err := ReadHeader(src, size, false)
	if err != nil || len(info.CodecConfig) < 8 {
		return 0
	}
	return int(binary.LittleEndian.Uint32(info.CodecConfig[4:]))
}

// ReadTags reads ASF header tags and preserves fields collected before an error.
func ReadTags(src io.ReaderAt, size int64) (tagdata.Result, error) {
	info, err := ReadHeader(src, size, true)
	return info.Metadata, err
}
