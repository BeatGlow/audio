package audio

// Block is satisfied by every Buffer[T]. Packet decoders and encoders in the
// media package exchange PCM as blocks.
type Block interface {
	Channels() int
	Frames() int
}

var (
	_ Block = Buffer[int32](nil)
	_ Block = Buffer[float32](nil)
	_ Block = Buffer[float64](nil)
)
