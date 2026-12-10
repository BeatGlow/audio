package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestEncodeDecode(t *testing.T) {
	tests := []Test{
		{ // sorted final RAM, a write that changes a value, stack and vector addresses
			Initial: State{PC: 0x1000, S: 0xf0, A: 1, P: 0x20, RAM: []Entry{{0x1000, 0x48}, {0x01f0, 7}, {0xfffe, 3}}},
			Final:   State{PC: 0x1001, S: 0xef, A: 1, P: 0x20, RAM: []Entry{{0x00ff, 9}, {0x01ef, 1}, {0x01f0, 7}, {0x1000, 0x48}, {0xfffe, 3}}},
			Cycles:  []Cycle{{0x1000, 0x48, false}, {0x01f0, 7, true}, {0x00ff, 9, true}, {0x01ef, 1, true}, {0xfffe, 3, false}},
		},
		{ // initial order then extras, no change
			Initial: State{PC: 0xfffe, RAM: []Entry{{0x9000, 1}, {0x2000, 2}}},
			Final:   State{PC: 0xfffe, RAM: []Entry{{0x9000, 1}, {0x2000, 2}, {0x3000, 5}}},
			Cycles:  []Cycle{{0x9000, 1, false}, {0x3000, 5, true}},
		},
		{ // arbitrary final order and a final value that no cycle explains
			Initial: State{PC: 5, RAM: []Entry{{0x8000, 1}, {0x4000, 2}}},
			Final:   State{PC: 6, RAM: []Entry{{0x4000, 2}, {0x7000, 1}, {0x8000, 3}}},
			Cycles:  []Cycle{{0x8000, 1, false}},
		},
	}
	enc, err := Encode(0x42, tests)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := Encode(0x42, tests)
	if !bytes.Equal(enc, again) {
		t.Fatal("encoding is not deterministic")
	}
	op, got, err := Decode(enc)
	if err != nil {
		t.Fatal(err)
	}
	if op != 0x42 || !reflect.DeepEqual(got, tests) {
		t.Fatalf("round trip differs:\n got %+v\nwant %+v", got, tests)
	}
}

// TestRoundTrip compares every written file with its JSON source. Set
// SST6502_JSON to the directory with 00.json to ff.json.
func TestRoundTrip(t *testing.T) {
	dir := os.Getenv("SST6502_JSON")
	if dir == "" {
		t.Skip("SST6502_JSON not set")
	}
	for op := range 256 {
		name := fmt.Sprintf("%02x", op)
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			data, err := os.ReadFile(filepath.Join("..", name+".bin"))
			if os.IsNotExist(err) {
				t.Skip("not converted")
			}
			if err != nil {
				t.Fatal(err)
			}
			gotOp, got, err := Decode(data)
			if err != nil {
				t.Fatal(err)
			}
			if int(gotOp) != op {
				t.Fatalf("opcode = %#02x", gotOp)
			}
			want, err := readJSON(filepath.Join(dir, name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) {
				t.Fatalf("%d tests, want %d", len(got), len(want))
			}
			for k := range want {
				if !reflect.DeepEqual(got[k], want[k]) {
					t.Fatalf("test %d differs:\n got %+v\nwant %+v", k, got[k], want[k])
				}
			}
		})
	}
}
