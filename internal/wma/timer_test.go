package wma

import (
	"encoding/binary"
	"testing"
)

func TestTimerRejects(t *testing.T) {
	for _, tag := range []uint16{0x000a, 0x0162, 0x0163, 0x0055} {
		config := make([]byte, 18)
		binary.LittleEndian.PutUint16(config, tag)
		if _, ok := NewTimer(config); ok {
			t.Errorf("format 0x%04x has a timer", tag)
		}
		if ColdStart(config) {
			t.Errorf("format 0x%04x starts cold", tag)
		}
	}
	if _, ok := NewTimer(nil); ok {
		t.Error("an empty configuration has a timer")
	}
	if ColdStart([]byte{0x61}) {
		t.Error("a short configuration starts cold")
	}
	// A version 2 format the decoder rejects has no timer.
	config := make([]byte, 18)
	binary.LittleEndian.PutUint16(config, 0x0161)
	if _, ok := NewTimer(config); ok {
		t.Error("an invalid format has a timer")
	}
}

func TestTimerCounts(t *testing.T) {
	// Version 2, 44.1 kHz stereo, no reservoir: one frame of 2048 samples per
	// block, and a decoder started at any block is cold.
	le := binary.LittleEndian
	config := make([]byte, 18+6)
	le.PutUint16(config, 0x0161)
	le.PutUint16(config[2:], 2)
	le.PutUint32(config[4:], 44100)
	le.PutUint32(config[8:], 16000)
	le.PutUint16(config[12:], 4)
	le.PutUint16(config[16:], 6)
	le.PutUint16(config[18+4:], 0x000d&^4|0x0001)
	timer, ok := NewTimer(config)
	if !ok {
		t.Fatal("no timer")
	}
	if _, _, err := timer.Block(make([]byte, 3)); err == nil {
		t.Error("counted a block of the wrong size")
	}
	for i := range 5 {
		start, startable, err := timer.Block(make([]byte, 4))
		if err != nil || start != int64(i)*2048 || !startable {
			t.Fatalf("block %d: start %d, startable %v, %v", i, start, startable, err)
		}
	}
	if got := timer.Frames(); got != 5*2048 {
		t.Errorf("frames = %d", got)
	}
}
