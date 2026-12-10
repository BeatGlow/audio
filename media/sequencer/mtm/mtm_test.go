package mtm_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/BeatGlow/audio"
	"github.com/BeatGlow/audio/media/sequencer"
	"github.com/BeatGlow/audio/media/sequencer/mtm"
)

func TestLoadReusedTracksAndPCM(t *testing.T) {
	file, _, _ := testModule()
	m, err := mtm.Load(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "MTM fixture" || m.Rows != 8 || m.Channels != 3 || !slices.Equal(m.Orders, []uint8{0, 1}) {
		t.Fatalf(
			"unexpected header: title %q, rows %d, channels %d, orders %v",
			m.Title,
			m.Rows,
			m.Channels,
			m.Orders,
		)
	}
	if got := m.Pan[:3]; !slices.Equal(got, []uint8{0, 7, 15}) {
		t.Fatalf("panning = %v", got)
	}
	if m.Patterns[0][0] != 1 || m.Patterns[0][1] != 1 || m.Patterns[0][2] != 0 || m.Patterns[1][2] != 1 || len(m.Tracks) != 1 {
		t.Fatalf("unexpected reusable tracks: %v", m.Patterns)
	}
	wantCell := mtm.Cell{
		Note:   25,
		Sample: 2,
		Effect: 9,
		Param:  1,
	}
	if m.Tracks[0][0] != wantCell || m.Tracks[0][63] != (mtm.Cell{
		Effect: 15,
		Param:  42,
	}) {
		t.Fatalf("unexpected track endpoints: %v %v", m.Tracks[0][0], m.Tracks[0][63])
	}
	a, b := m.Samples[0], m.Samples[1]
	if a.Bits != 8 || a.FineTune != -12 || a.LoopStart != 1 || a.LoopEnd != 5 ||
		!slices.Equal(a.PCM[0], []float64{-1, -.5, 0, .5, 127.0 / 128}) {
		t.Fatalf("unexpected 8-bit sample: %+v", a)
	}
	if b.Bits != 16 || b.FineTune != 16 || !slices.Equal(b.PCM[0], []float64{-1, 0, 32767.0 / 32768}) {
		t.Fatalf("unexpected 16-bit sample: %+v", b)
	}
	if m.Comments != "abc" {
		t.Fatalf("comments = %q", m.Comments)
	}
}

func TestShortPatternsDefaultToOpenMPTUnlessRenaissanceIsRequested(t *testing.T) {
	file, orderStart, _ := testModule()
	// Play sample 1 at note 25 without the fixture's sample offset.
	copy(file[orderStart+128:], []byte{25 << 2, 1 << 4, 0})
	m, err := mtm.Parse(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := mtm.NewReplay[float32](m, mtm.WithProfile(mtm.RenaissanceGUS)); !errors.Is(err, mtm.ErrRenaissanceRows) {
		t.Fatalf("Renaissance accepted an eight-row pattern, error = %v", err)
	}
	got := renderModule(t, m)
	want := renderModule(t, m, mtm.WithProfile(mtm.OpenMPT))
	if !slices.Equal(got, want) {
		t.Fatal("default replay of an eight-row module differs from the OpenMPT profile")
	}
	if !slices.ContainsFunc(got, func(v float32) bool { return v != 0 }) {
		t.Fatal("default replay of an eight-row module is silent")
	}
}

func renderModule(t *testing.T, m *mtm.Module, opts ...mtm.Option) []float32 {
	t.Helper()
	replay, config, err := mtm.NewReplay[float32](m, opts...)
	if err != nil {
		t.Fatal(err)
	}
	player, err := sequencer.NewReplayPlayer(audio.Format{
		RateHz:   48000,
		Layout:   audio.Layout{audio.FrontLeft},
		Encoding: audio.Encoding{Kind: audio.FloatPCM, Bits: 32},
	}, replay, config)
	if err != nil {
		t.Fatal(err)
	}
	pcm := audio.Buffer[float32]{make([]float32, 48000)}
	n, err := player.ReadFrames(pcm)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return pcm[0][:n]
}

func TestParseRejectsMissingTrackAndTruncation(t *testing.T) {
	file, orderStart, sequenceStart := testModule()
	for _, tc := range []struct {
		name  string
		limit int
		want  string
	}{
		{
			"header",
			65,
			"out of bounds",
		},
		{
			"tracks",
			sequenceStart - 1,
			"metadata",
		},
		{
			"sequence",
			sequenceStart + 1,
			"metadata",
		},
		{
			"sample",
			len(file) - 1,
			"sample 2",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mtm.Parse(file[:tc.limit])
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want %q", err, tc.want)
			}
		})
	}

	missingTrack := slices.Clone(file)
	binary.LittleEndian.PutUint16(missingTrack[sequenceStart:], 2)
	_, err := mtm.Parse(missingTrack)
	if err == nil || !strings.Contains(err.Error(), "pattern 0 channel 0 refers to missing track 2") {
		t.Fatalf("Parse error = %v", err)
	}

	missingPattern := slices.Clone(file)
	missingPattern[orderStart] = 2
	_, err = mtm.Parse(missingPattern)
	if err == nil || !strings.Contains(err.Error(), "order 0 refers to missing pattern 2") {
		t.Fatalf("Parse error = %v", err)
	}
}

func testModule() (file []byte, orderStart, sequenceStart int) {
	orderStart = 66 + 2*37
	trackStart := orderStart + 128
	sequenceStart = trackStart + 192
	commentStart := sequenceStart + 2*64
	file = make([]byte, commentStart+3+11)
	copy(file, "MTM\x10MTM fixture")
	file[24], file[26], file[27], file[28], file[30] = 1, 1, 1, 3, 2
	file[32], file[33], file[34], file[35], file[36] = 8, 3, 0, 7, 15
	first, second := file[66:103], file[103:140]
	first[22], first[26], first[30], first[34], first[35] = 5, 1, 5, 244, 64
	second[22], second[34], second[35], second[36] = 6, 16, 48, 1
	file[orderStart+1] = 1
	copy(file[trackStart:], []byte{25 << 2, 2<<4 | 9, 1})
	copy(file[trackStart+63*3:], []byte{0, 15, 42})
	file[sequenceStart], file[sequenceStart+2], file[sequenceStart+64+4] = 1, 1, 1
	copy(file[commentStart:], "abc")
	copy(file[commentStart+3:], []byte{0, 64, 128, 192, 255, 0, 0, 0, 128, 255, 255})
	return file, orderStart, sequenceStart
}
