package fourier

func ExampleLog2Types() {
	// A 1024-frame FFT uses ten radix-2 stages.
	if stages := Log2(uint32(1024)); stages != 10 {
		panic("expected ten radix-2 stages")
	}

	// Output:
}

func ExampleRevBitsTypes() {
	// Reverse the four bits of an index in a 16-slot FFT.
	if index := ReverseFirstBits(uint16(0b0011), 4); index != 0b1100 {
		panic("expected the reversed index")
	}

	// Output:
}
