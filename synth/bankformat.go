package synth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
)

// bankProbeSize is the number of leading bytes [BankFormat.Probe] gets.
const bankProbeSize = 64

// ErrUnknownBank is returned, wrapped, by [LoadBank] when no registered
// format recognizes the file.
var ErrUnknownBank = errors.New("synth: unknown bank format")

// BankFormat loads one kind of instrument bank file into a [Wavetable].
// The loader packages register their formats with [RegisterBank].
type BankFormat interface {
	// Name is the unique name of the format.
	Name() string
	// Extensions lists the file name extensions of the format, with the
	// dot and in lower case.
	Extensions() []string
	// Probe reports whether head, the first bytes of a file (up to 64),
	// carry the signature of the format. Text formats without a signature
	// return false and are found by extension.
	Probe(head []byte) bool
	// Load reads the bank called name from fsys, with the files it refers
	// to, if any, from the same file system.
	Load(ctx context.Context, fsys fs.FS, name string) (*Wavetable, error)
}

var bankRegistry struct {
	sync.RWMutex
	formats []BankFormat
}

// RegisterBank adds a bank format. It panics on a duplicate name.
func RegisterBank(f BankFormat) {
	bankRegistry.Lock()
	defer bankRegistry.Unlock()
	for _, old := range bankRegistry.formats {
		if old.Name() == f.Name() {
			panic("synth: duplicate bank format " + f.Name())
		}
	}
	bankRegistry.formats = append(bankRegistry.formats, f)
}

// BankFormats returns the registered bank formats in registration order.
func BankFormats() []BankFormat {
	bankRegistry.RLock()
	defer bankRegistry.RUnlock()
	return slices.Clone(bankRegistry.formats)
}

// LoadBank loads the bank file name from fsys with a registered format. The
// first format, in registration order, whose Probe accepts the start of the
// file wins; otherwise the first whose extensions include that of name,
// compared without case. A file no format claims fails with an error that
// wraps [ErrUnknownBank].
//
// The formats register themselves when their packages are imported: import
// synth/all for every built-in format, or the loader packages one by one.
func LoadBank(ctx context.Context, fsys fs.FS, name string) (*Wavetable, error) {
	head, err := readBankHead(fsys, name)
	if err != nil {
		return nil, wrapf(err, "open bank")
	}
	formats := BankFormats()
	for _, f := range formats {
		if f.Probe(head) {
			return f.Load(ctx, fsys, name)
		}
	}
	ext := strings.ToLower(path.Ext(name))
	if ext != "" {
		for _, f := range formats {
			if slices.Contains(f.Extensions(), ext) {
				return f.Load(ctx, fsys, name)
			}
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrUnknownBank, name)
}

func readBankHead(fsys fs.FS, name string) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, bankProbeSize)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return bytes.Clone(head[:n]), nil
}
