package opl

import "testing"

func benchChip(panned bool) *Chip {
	c := New(YM3812)
	c.Write(0xbd, 0xc0)
	for i := range 9 {
		slot := uint16(i/3*8 + i%3)
		c.Write(0x20+slot, 0xa1)
		c.Write(0x23+slot, 0x21)
		c.Write(0x40+slot, 0x10)
		c.Write(0x43+slot, 0x00)
		c.Write(0x60+slot, 0xc4)
		c.Write(0x63+slot, 0xa3)
		c.Write(0x80+slot, 0x74)
		c.Write(0x83+slot, 0x65)
		c.Write(0xc0+uint16(i), uint8(i&1)|0x0a)
		c.Write(0xa0+uint16(i), uint8(0x41+i*13))
		c.Write(0xb0+uint16(i), 0x20|uint8(1+i%4)<<2)
	}
	if panned {
		c.SetPan(0, 0.5, 1)
	}
	return c
}

func BenchmarkChipSample(b *testing.B) {
	for _, panned := range []bool{false, true} {
		name := "mono"
		if panned {
			name = "panned"
		}
		b.Run(name, func(b *testing.B) {
			c := benchChip(panned)
			var sum float32
			for range b.N {
				l, r := c.Sample()
				sum += l + r
			}
			_ = sum
		})
	}
}

func BenchmarkChipSampleSparse(b *testing.B) {
	c := benchChip(false)
	for i := 3; i < 9; i++ {
		c.Write(0xb0+uint16(i), 0)
	}
	// Let the released channels reach silence.
	for range 400000 {
		c.Sample()
	}
	for i := range 3 {
		c.Write(0xb0+uint16(i), 0x30)
	}
	var sum float32
	for range b.N {
		l, r := c.Sample()
		sum += l + r
	}
	_ = sum
}

func BenchmarkOutputRenderFrame(b *testing.B) {
	o := NewOutput(YM3812, 44100)
	o.chip = benchChip(false)
	var sum float32
	for range b.N {
		l, r := o.RenderFrame()
		sum += l + r
	}
	_ = sum
}

// BenchmarkChipSampleRhythm plays all five rhythm instruments over six
// melodic channels.
func BenchmarkChipSampleRhythm(b *testing.B) {
	c := benchChip(false)
	c.Write(0xbd, 0xff)
	var sum float32
	for range b.N {
		l, r := c.Sample()
		sum += l + r
	}
	_ = sum
}

// BenchmarkChipSampleADPCM plays Y8950 ADPCM at 16 kHz over nine melodic
// channels.
func BenchmarkChipSampleADPCM(b *testing.B) {
	c := New(Y8950)
	ref := benchChip(false)
	for i := range 9 {
		c.channels[i] = ref.channels[i]
	}
	data := make([]byte, 4096)
	for i := range data {
		data[i] = byte(i*37 + i>>3)
	}
	loadRAM(c, 0, data)
	playRAM(c, 0, uint16(len(data)/4-1), 20972, 0xff, true)
	var sum float32
	for range b.N {
		l, r := c.Sample()
		sum += l + r
	}
	_ = sum
}
