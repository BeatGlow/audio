package m4a

import (
	"bytes"
	"errors"
	"os"
	"testing"
)

func TestAACDemuxerEnforcesItsSampleBudgetDuringOpen(t *testing.T) {
	for _, fixture := range []string{
		"../../testdata/aac-48000-progressive.m4a",
		"../../testdata/aac-48000-fragmented.m4a",
	} {
		t.Run(fixture, func(t *testing.T) {
			data, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			_, err = NewReader(bytes.NewReader(data), WithMaxSamples(1))
			if !errors.Is(err, ErrSampleLimit) {
				t.Fatalf("opening a track that exceeds the sample budget returned %v", err)
			}
		})
	}
}
