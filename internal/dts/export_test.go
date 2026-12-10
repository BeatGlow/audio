package dts

import "fmt"

// These helpers inspect whole access units for the tests.

// ParsePacket inspects a packet containing exactly one DTS access unit.
func ParsePacket(packet []byte) (Frame, error) {
	frame, size, err := ParseFrame(packet)
	return exactPacket(frame, size, err, len(packet))
}

// ParseFrame inspects the first access unit in data and returns its byte length.
// When a complete Core frame ends at the end of data, it is classified as Core.
func ParseFrame(data []byte) (Frame, int, error) {
	f, size, err := parseAccessUnit(data)
	if err != nil || len(f.XLL) == 0 {
		return f, size, err
	}
	if f.asset.syncAt != 0 || f.asset.delay != 0 {
		return Frame{}, 0, fmt.Errorf("%w: XLL packet requires decoder buffering", ErrUnsupported)
	}
	xll, err := f.parseXLL(f.XLL, false)
	if err != nil {
		return Frame{}, 0, err
	}
	if err := validateXLLPending(f.XLL[len(xll.XLL):]); err != nil {
		return Frame{}, 0, err
	}
	return xll, size, nil
}

// XLLPrecision returns the bit depths declared by an inspected XLL frame.
// The return value is empty for a Core-only frame.
func (f Frame) XLLPrecision() XLLPrecision { return f.lossless.precision.describe() }
