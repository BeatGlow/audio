package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

type audioInputFile struct {
	*os.File
	stdin bool
}

func openAudioInput(ctx context.Context, stdin io.Reader, filename string) (*audioInputFile, error) {
	if filename != "-" {
		file, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		return &audioInputFile{File: file}, nil
	}

	// Some containers need a size and random access to their headers,
	// seek tables and tags. Stage stdin in a file so those inputs can be
	// opened through the same decoders without buffering them in memory.
	file, err := os.CreateTemp("", "ba-input-*")
	if err != nil {
		return nil, err
	}
	input := &audioInputFile{File: file, stdin: true}
	if _, err := io.Copy(file, stdinReader{ctx: ctx, input: stdin}); err != nil {
		return nil, errors.Join(fmt.Errorf("read standard input: %w", err), input.Close())
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, errors.Join(err, input.Close())
	}
	return input, nil
}

func (f *audioInputFile) Name() string {
	if f.stdin {
		return "-"
	}
	return f.File.Name()
}

func (f *audioInputFile) Close() error {
	err := f.File.Close()
	if f.stdin {
		return errors.Join(err, os.Remove(f.File.Name()))
	}
	return err
}

type stdinReader struct {
	ctx   context.Context
	input io.Reader
}

func (r stdinReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}
