package alac_test

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/BeatGlow/audio"
	_ "github.com/BeatGlow/audio/codec/alac"
)

func TestImportingALACDoesNotEnableAACInMP4(t *testing.T) {
	data, err := os.ReadFile("../../testdata/aac-48000-progressive.m4a")
	if err != nil {
		t.Fatal(err)
	}
	d, err := audio.NewDecoder[int32](t.Context(), bytes.NewReader(data))
	if d != nil {
		_ = d.Close()
		t.Fatal("an AAC stream opened with only ALAC registered")
	}
	if !errors.Is(err, audio.ErrUnsupportedFormat) {
		t.Fatalf("unregistered AAC returned %v", err)
	}
}
