package sid

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BeatGlow/audio/media/sequencer/sid/internal/psid"
	chip "github.com/BeatGlow/audio/media/sequencer/sid/internal/sid"
	"github.com/BeatGlow/audio/media/sequencer/sid/internal/songlengths"
)

// models gives each SID the model of its header field, the first SID's
// model when the field is unknown (S: HVSC SID_file_format.txt, flags bits
// 6-7 and 8-9, "00 = Unknown, then the same SID model as the first SID"),
// the 6581 when the first is unknown too (C), and the forced model to every
// chip with WithModel.
func TestModels(t *testing.T) {
	const (
		m6581 = chip.Model6581
		m8580 = chip.Model8580
	)
	two, three := []uint16{0xD420}, []uint16{0xD420, 0xD440}
	for _, tc := range []struct {
		name          string
		first, s2, s3 psid.SIDModel
		addrs         []uint16
		force         Model
		want          []chip.Model
	}{
		{"unknown", psid.SIDModelUnknown, 0, 0, nil, ModelAuto, []chip.Model{m6581}},
		{"8580", psid.SIDModel8580, 0, 0, nil, ModelAuto, []chip.Model{m8580}},
		{"second unknown", psid.SIDModel8580, psid.SIDModelUnknown, 0, two, ModelAuto, []chip.Model{m8580, m8580}},
		{"second own", psid.SIDModel6581, psid.SIDModel8580, 0, two, ModelAuto, []chip.Model{m6581, m8580}},
		{"third own", psid.SIDModel6581, psid.SIDModelUnknown, psid.SIDModel8580, three, ModelAuto, []chip.Model{m6581, m6581, m8580}},
		{"forced", psid.SIDModel6581, psid.SIDModel8580, psid.SIDModel6581, three, Model8580, []chip.Model{m8580, m8580, m8580}},
		{"v5 extra chips", psid.SIDModel8580, psid.SIDModel6581, psid.SIDModel6581, []uint16{0xD420, 0xD440, 0xD460, 0xD480}, ModelAuto, []chip.Model{m8580, m6581, m6581, m8580, m8580}},
	} {
		m := &Module{file: &psid.File{SIDModel: tc.first, SID2Model: tc.s2, SID3Model: tc.s3, SIDAddrs: tc.addrs}, model: tc.force}
		if got := m.models(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: models %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The length comes from a database passed to WithSongLengths, else from
// the song length table of a version 5 file, else from the built-in
// database; WithSongLengths(nil) leaves out the built-in one (C: the order).
func TestLengthLookupOrder(t *testing.T) {
	data := []byte("PSID not in any database")
	sum := md5.Sum(data)
	db, err := songlengths.Parse(bytes.NewReader([]byte("[Database]\n" + hex.EncodeToString(sum[:]) + "=0:03\n")))
	if err != nil {
		t.Fatal(err)
	}
	other, err := songlengths.Parse(bytes.NewReader([]byte("[Database]\n" + "00000000000000000000000000000000=0:09\n")))
	if err != nil {
		t.Fatal(err)
	}
	table := []time.Duration{5 * time.Second}
	for _, tc := range []struct {
		name string
		o    options
		lens []time.Duration
		want time.Duration
	}{
		{"database first", options{lengths: db, lengthsSet: true}, table, 3 * time.Second},
		{"table when the database misses", options{lengths: other, lengthsSet: true}, table, 5 * time.Second},
		{"table without a database", options{lengthsSet: true}, table, 5 * time.Second},
		{"nothing without a database", options{lengthsSet: true}, nil, 0},
		{"table before the built-in database", options{}, table, 5 * time.Second},
		{"built-in database misses", options{}, nil, 0},
	} {
		f := &psid.File{Songs: 1, SongLengths: tc.lens}
		if got := tuneLength(data, f, 1, tc.o); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Pan gains follow the equal-power law g_L = cos(theta), g_R = sin(theta)
// with theta = (pos+1)*pi/4 at full width (C: the law), for the positions
// the v5 layouts give: left, center and right (S: HVSC
// SID_file_format.txt, panning layout). A centered chip is 3 dB down on each
// side, and width 0 is unity on both sides, the mono mix.
func TestPanGains(t *testing.T) {
	h := math.Sqrt2 / 2
	for _, tc := range []struct {
		pos, width, l, r float64
	}{
		{-1, 1, 1, 0},
		{0, 1, h, h},
		{1, 1, 0, 1},
		{-1, 0, 1, 1},
		{0, 0, 1, 1},
		{1, 0, 1, 1},
	} {
		l, r := panGains(tc.pos, tc.width)
		if math.Abs(l-tc.l) > 1e-12 || math.Abs(r-tc.r) > 1e-12 {
			t.Errorf("pos %v width %v: gains %v, %v, want %v, %v", tc.pos, tc.width, l, r, tc.l, tc.r)
		}
	}
	for _, w := range []float64{0.3, 0.7, 1} {
		var power float64
		for i, pos := range []float64{-1, -0.5, 0, 0.5, 1} {
			l, r := panGains(pos, w)
			if l > 1+1e-12 || r > 1+1e-12 {
				t.Errorf("width %v pos %v: gain above 1", w, pos)
			}
			if p := l*l + r*r; i == 0 {
				power = p
			} else if math.Abs(p-power) > 1e-12 {
				t.Errorf("width %v pos %v: power %v, want %v at every position", w, pos, p, power)
			}
		}
	}
}
