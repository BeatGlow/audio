// Command convert turns the SingleStepTests 6502 JSON files into the compact
// binary files that the mos6510 tests read. See format.go for the layout.
//
//	go run ./sst6502/convert -json /path/to/65x02/6502/v1 -out sst6502
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
)

type jState struct {
	PC  uint16   `json:"pc"`
	S   byte     `json:"s"`
	A   byte     `json:"a"`
	X   byte     `json:"x"`
	Y   byte     `json:"y"`
	P   byte     `json:"p"`
	RAM [][2]int `json:"ram"`
}

type jCycle Cycle

func (c *jCycle) UnmarshalJSON(b []byte) error {
	var raw [3]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	var kind string
	a, err := strconv.ParseUint(string(raw[0]), 10, 16)
	if err != nil {
		return err
	}
	v, err := strconv.ParseUint(string(raw[1]), 10, 8)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw[2], &kind); err != nil {
		return err
	}
	switch kind {
	case "read":
	case "write":
		c.Write = true
	default:
		return fmt.Errorf("unknown cycle type %q", kind)
	}
	c.Addr, c.Val = uint16(a), byte(v)
	return nil
}

type jTest struct {
	Initial jState   `json:"initial"`
	Final   jState   `json:"final"`
	Cycles  []jCycle `json:"cycles"`
}

func (s *jState) state() (State, error) {
	st := State{PC: s.PC, S: s.S, A: s.A, X: s.X, Y: s.Y, P: s.P}
	for _, e := range s.RAM {
		if e[0] < 0 || e[0] > 0xffff || e[1] < 0 || e[1] > 0xff {
			return st, fmt.Errorf("bad RAM pair %v", e)
		}
		st.RAM = append(st.RAM, Entry{uint16(e[0]), byte(e[1])})
	}
	return st, nil
}

// readJSON parses one SingleStepTests file.
func readJSON(path string) ([]Test, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var js []jTest
	if err := json.Unmarshal(data, &js); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	tests := make([]Test, len(js))
	for k := range js {
		t := &tests[k]
		if t.Initial, err = js[k].Initial.state(); err != nil {
			return nil, err
		}
		if t.Final, err = js[k].Final.state(); err != nil {
			return nil, err
		}
		for _, c := range js[k].Cycles {
			t.Cycles = append(t.Cycles, Cycle(c))
		}
	}
	return tests, nil
}

func main() {
	jsonDir := flag.String("json", "", "directory with 00.json to ff.json (SingleStepTests 6502/v1)")
	outDir := flag.String("out", "sst6502", "output directory for the .bin files")
	flag.Parse()
	if *jsonDir == "" {
		log.Fatal("-json is required")
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatal(err)
	}

	var (
		wg           sync.WaitGroup
		mu           sync.Mutex
		failed       bool
		jsonTotal    int64
		binTotal     int64
		sem          = make(chan struct{}, runtime.NumCPU())
		perOpcodeMax int64
	)
	for op := range 256 {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			name := fmt.Sprintf("%02x", op)
			src := filepath.Join(*jsonDir, name+".json")
			err := func() error {
				tests, err := readJSON(src)
				if err != nil {
					return err
				}
				out, err := Encode(byte(op), tests)
				if err != nil {
					return err
				}
				if err := os.WriteFile(filepath.Join(*outDir, name+".bin"), out, 0o644); err != nil {
					return err
				}
				fi, err := os.Stat(src)
				if err != nil {
					return err
				}
				mu.Lock()
				jsonTotal += fi.Size()
				binTotal += int64(len(out))
				perOpcodeMax = max(perOpcodeMax, int64(len(out)))
				mu.Unlock()
				return nil
			}()
			if err != nil {
				mu.Lock()
				failed = true
				mu.Unlock()
				log.Printf("%s: %v", name, err)
			}
		}()
	}
	wg.Wait()
	if failed {
		os.Exit(1)
	}
	fmt.Printf("JSON %d bytes, binary %d bytes (%.1fx smaller), largest file %d bytes\n",
		jsonTotal, binTotal, float64(jsonTotal)/float64(binTotal), perOpcodeMax)
}
