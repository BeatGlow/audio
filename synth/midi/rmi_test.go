package midi_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"testing"
	"testing/iotest"

	"github.com/BeatGlow/audio/synth/midi"
)

// rmiChunk builds a RIFF chunk with a little-endian size and a pad byte for
// odd sizes.
func rmiChunk(id string, body []byte) []byte {
	b := append([]byte(id), binary.LittleEndian.AppendUint32(nil, uint32(len(body)))...)
	b = append(b, body...)
	if len(body)&1 == 1 {
		b = append(b, 0)
	}
	return b
}

func rmiForm(form string, parts ...[]byte) []byte {
	return rmiChunk("RIFF", append([]byte(form), bytes.Join(parts, nil)...))
}

func rmiList(typ string, parts ...[]byte) []byte {
	return rmiChunk("LIST", append([]byte(typ), bytes.Join(parts, nil)...))
}

// rmiSMF returns a minimal format 0 Standard MIDI File.
func rmiSMF() []byte {
	return cat(header(0, 1, 96), track(0, 0x90, 60, 100, 96, 0x80, 60, 0, 0, 0xFF, 0x2F, 0))
}

func rmiRead(t *testing.T, b []byte) *midi.RMI {
	t.Helper()
	r, err := midi.ReadRMI(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("ReadRMI: %v", err)
	}
	if r.File == nil || len(r.File.Tracks) != 1 || len(r.File.Tracks[0].Events) != 3 {
		t.Fatalf("unexpected MIDI file: %+v", r.File)
	}
	return r
}

func TestIsRMI(t *testing.T) {
	if !midi.IsRMI(rmiForm("RMID")) {
		t.Error("RMID form not detected")
	}
	if midi.IsRMI(rmiForm("WAVE")) || midi.IsRMI([]byte("RIFF")) {
		t.Error("non-RMID accepted")
	}
}

func TestReadRMIInfo(t *testing.T) {
	info := rmiList("INFO",
		rmiChunk("INAM", []byte("Song Name\x00")),
		rmiChunk("ICOP", []byte("(c) Me  \x00\x00")), // padded with spaces and NULs
		rmiChunk("IART", []byte("Caf\xe9\x00")),      // Latin-1
		rmiChunk("ICMT", []byte("café ♪\x00")),
		rmiChunk("IXYZ", []byte("other")), // no terminator, odd size
		rmiChunk("INAM", []byte("second\x00")),
	)
	r := rmiRead(t, rmiForm("RMID", rmiChunk("data", rmiSMF()), info))
	want := map[string]string{
		"INAM": "Song Name",
		"ICOP": "(c) Me",
		"IART": "Café",
		"ICMT": "café ♪",
		"IXYZ": "other",
	}
	for k, v := range want {
		if r.Info[k] != v {
			t.Errorf("Info[%s] = %q, want %q", k, r.Info[k], v)
		}
	}
	if len(r.Info) != len(want) {
		t.Errorf("Info = %v", r.Info)
	}
	if r.DLS != nil {
		t.Error("unexpected DLS")
	}
}

func TestReadRMIDLS(t *testing.T) {
	dls := rmiForm("DLS ", rmiChunk("colh", []byte{1, 0, 0, 0}))
	body := cat(dls[8:])
	t.Run("nested RIFF", func(t *testing.T) {
		r := rmiRead(t, rmiForm("RMID", rmiChunk("data", rmiSMF()), dls))
		if !bytes.Equal(r.DLS, dls) {
			t.Errorf("DLS = %x, want %x", r.DLS, dls)
		}
	})
	t.Run("before data", func(t *testing.T) {
		r := rmiRead(t, rmiForm("RMID", dls, rmiChunk("data", rmiSMF())))
		if !bytes.Equal(r.DLS, dls) {
			t.Errorf("DLS = %x", r.DLS)
		}
	})
	t.Run("LIST", func(t *testing.T) {
		r := rmiRead(t, rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiChunk("LIST", body)))
		if !bytes.Equal(r.DLS, dls) {
			t.Errorf("DLS = %x, want %x", r.DLS, dls)
		}
	})
	t.Run("top-level chunk", func(t *testing.T) {
		r := rmiRead(t, rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiChunk("DLS ", body[4:])))
		if !bytes.Equal(r.DLS, dls) {
			t.Errorf("DLS = %x, want %x", r.DLS, dls)
		}
	})
	t.Run("top-level chunk holding a RIFF form", func(t *testing.T) {
		r := rmiRead(t, rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiChunk("DLS ", dls)))
		if !bytes.Equal(r.DLS, dls) {
			t.Errorf("DLS = %x, want %x", r.DLS, dls)
		}
	})
	t.Run("other RIFF form skipped", func(t *testing.T) {
		r := rmiRead(t, rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiForm("WAVE", rmiChunk("fmt ", []byte{1}))))
		if r.DLS != nil {
			t.Errorf("DLS = %x", r.DLS)
		}
	})
}

func TestReadRMIOddChunkPadding(t *testing.T) {
	// The odd-sized unknown chunk and the odd-sized INFO text must not shift
	// the chunks after them.
	odd := rmiChunk("junk", []byte{1, 2, 3})
	info := rmiList("INFO", rmiChunk("INAM", []byte("abc")), rmiChunk("IART", []byte("z\x00")))
	r := rmiRead(t, rmiForm("RMID", odd, info, odd, rmiChunk("data", rmiSMF())))
	if r.Info["INAM"] != "abc" || r.Info["IART"] != "z" {
		t.Errorf("Info = %v", r.Info)
	}
}

func TestReadRMIWrongRIFFSize(t *testing.T) {
	good := rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiList("INFO", rmiChunk("INAM", []byte("x\x00"))))
	for name, size := range map[string]uint32{"zero": 0, "short": 20, "huge": 0xFFFFFFF0} {
		t.Run(name, func(t *testing.T) {
			b := bytes.Clone(good)
			binary.LittleEndian.PutUint32(b[4:], size)
			r := rmiRead(t, b)
			if r.Info["INAM"] != "x" {
				t.Errorf("Info = %v", r.Info)
			}
		})
	}
}

func TestReadRMIEndsAfterData(t *testing.T) {
	smf := rmiSMF()
	b := rmiForm("RMID", rmiChunk("data", smf))
	rmiRead(t, b)
	rmiRead(t, append(bytes.Clone(b), 'L', 'I', 'S')) // partial chunk header
	rmiRead(t, b[:len(b)-len(smf)%2])                 // missing final pad byte
}

func TestReadRMIErrors(t *testing.T) {
	smf := rmiSMF()
	valid := rmiForm("RMID", rmiChunk("data", smf))
	tests := map[string][]byte{
		"empty":                      nil,
		"short header":               valid[:10],
		"not RIFF":                   append([]byte("RIFX"), valid[4:]...),
		"not RMID":                   rmiForm("WAVE", rmiChunk("data", smf)),
		"missing data":               rmiForm("RMID", rmiList("INFO", rmiChunk("INAM", []byte("x\x00")))),
		"no chunks":                  rmiForm("RMID"),
		"data not SMF":               rmiForm("RMID", rmiChunk("data", []byte("not a midi file"))),
		"empty data":                 rmiForm("RMID", rmiChunk("data", nil)),
		"truncated before data body": valid[:12+8+4],
		"truncated chunk header":     valid[:12+5],
	}
	for name, b := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := midi.ReadRMI(bytes.NewReader(b))
			if !errors.Is(err, midi.ErrFormat) {
				t.Errorf("err = %v, want ErrFormat", err)
			}
		})
	}
}

func TestReadRMITruncatedLaterChunk(t *testing.T) {
	// Cutting the file inside the INFO list keeps the MIDI data.
	b := rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiList("INFO", rmiChunk("INAM", []byte("name\x00"))))
	r := rmiRead(t, b[:len(b)-3])
	if r.Info != nil {
		t.Errorf("Info = %v, want none from the cut list", r.Info)
	}
}

func TestReadRMIBogusSizeDoesNotAllocate(t *testing.T) {
	b := append([]byte("RIFF\x00\x00\x00\x00RMIDdata\xff\xff\xff\xff"), rmiSMF()...)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 20 {
		if _, err := midi.ReadRMI(bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / 20; per > 1<<20 {
		t.Errorf("allocated %d bytes per call for a 4 GiB size field", per)
	}
}

func FuzzReadRMI(f *testing.F) {
	smf := rmiSMF()
	dls := rmiForm("DLS ", rmiChunk("colh", []byte{1, 0, 0, 0}))
	f.Add(rmiForm("RMID", rmiChunk("data", smf), rmiList("INFO", rmiChunk("INAM", []byte("x\x00"))), dls))
	f.Add(rmiForm("RMID", dls, rmiChunk("LIST", dls[8:]), rmiChunk("DLS ", dls[12:]), rmiChunk("data", smf)))
	f.Add([]byte("RIFF\xff\xff\xff\xffRMIDdata\xff\xff\xff\xff"))
	f.Add([]byte("RIFF\x00\x00\x00\x00RMIDLIST\xff\xff\xff\xffINFO"))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := midi.ReadRMI(bytes.NewReader(b))
		if err != nil {
			if !errors.Is(err, midi.ErrFormat) {
				t.Fatalf("error %v does not wrap ErrFormat", err)
			}
			return
		}
		if r.File == nil {
			t.Fatal("nil File without error")
		}
		if len(r.DLS) > len(b)+8 {
			t.Fatalf("DLS of %d bytes from %d input bytes", len(r.DLS), len(b))
		}
	})
}

// TestReadRMIReturnsReadErrors checks that a failing reader is reported, not
// taken for the end of the input: only io.EOF and io.ErrUnexpectedEOF end a
// lenient read.
func TestReadRMIReturnsReadErrors(t *testing.T) {
	errDisk := errors.New("disk failure")
	file := rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiList("INFO", rmiChunk("INAM", []byte("Name\x00"))))
	dataEnd := 12 + 8 + len(rmiSMF())
	for _, cut := range []int{
		dataEnd,      // at a chunk header
		dataEnd + 4,  // inside a chunk header
		dataEnd + 12, // inside a chunk body
	} {
		r := io.MultiReader(bytes.NewReader(file[:cut]), iotest.ErrReader(errDisk))
		if _, err := midi.ReadRMI(r); !errors.Is(err, errDisk) {
			t.Errorf("cut at %d: ReadRMI error = %v, want %v", cut, err, errDisk)
		}
	}
	// A pad byte after an odd-sized chunk.
	odd := rmiForm("RMID", rmiChunk("data", rmiSMF()), rmiChunk("JUNK", []byte{1}))
	r := io.MultiReader(bytes.NewReader(odd[:len(odd)-1]), iotest.ErrReader(errDisk))
	if _, err := midi.ReadRMI(r); !errors.Is(err, errDisk) {
		t.Errorf("pad byte: ReadRMI error = %v, want %v", err, errDisk)
	}
}
