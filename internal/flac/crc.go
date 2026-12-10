package flac

// Update8 folds a byte into the header checksum defined by RFC 9639.
func Update8(sum, b uint8) uint8 { return frameCRC8Table[sum^b] }
