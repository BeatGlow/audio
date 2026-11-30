package flac

// Update8 folds a byte into the header checksum defined by RFC 9639.
func Update8(sum, b uint8) uint8 { return frameCRC8Table[sum^b] }

// Update16 folds a byte into the frame checksum defined by RFC 9639.
func Update16(sum uint16, b byte) uint16 {
	return sum<<8 ^ frameCRC16Table[byte(sum>>8)^b]
}
