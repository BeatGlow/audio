package midi_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"github.com/BeatGlow/audio/media"
	"github.com/BeatGlow/audio/media/sequencer/midi"
)

// chunk returns a RIFF chunk with the pad byte.
func chunk(id string, body []byte) []byte {
	b := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(body)))
	b = append(b, body...)
	if len(body)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// buildRMI wraps an SMF in a RIFF RMID form with INFO strings and an
// optional fake DLS collection.
func buildRMI(smf []byte, info map[string]string, dls []byte) []byte {
	body := []byte("RMID")
	body = append(body, chunk("data", smf)...)
	if len(info) > 0 {
		list := []byte("INFO")
		for _, id := range []string{"INAM", "ICOP", "IART", "ICMT"} {
			if v, ok := info[id]; ok {
				list = append(list, chunk(id, append([]byte(v), 0))...)
			}
		}
		body = append(body, chunk("LIST", list)...)
	}
	if dls != nil {
		body = append(body, dls...)
	}
	return chunk("RIFF", body)
}

func TestRMIProbeAndExtension(t *testing.T) {
	data := buildRMI(buildSMF("Song", "c"), nil, nil)
	ok, err := midi.Sequencer.Probe(context.Background(), bytes.NewReader(data), int64(len(data)))
	if err != nil || !ok {
		t.Fatalf("Probe(RMI) = %v, %v", ok, err)
	}
	wave := append(chunk("RIFF", []byte("WAVEfmt ")), make([]byte, 8)...)
	if ok, _ := midi.Sequencer.Probe(context.Background(), bytes.NewReader(wave), int64(len(wave))); ok {
		t.Error("Probe accepted a RIFF WAVE file")
	}
}

func TestRMILoadMetadataAndPlay(t *testing.T) {
	dls := chunk("RIFF", []byte("DLS 0123"))
	data := buildRMI(buildSMF("Track title", "track copyright"),
		map[string]string{"INAM": "RMI name", "ICOP": "RMI copyright", "IART": "Somebody", "ICMT": "hello"}, dls)
	m, err := midi.Sequencer.Load(context.Background(), bytes.NewReader(data), media.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	mod := m.(*midi.Module)
	if !bytes.Equal(mod.DLS, dls) {
		t.Errorf("DLS = %d bytes, want %d", len(mod.DLS), len(dls))
	}
	meta := mod.Metadata()
	if meta.Title() != "RMI name" {
		t.Errorf("Title = %q, want the INAM string", meta.Title())
	}
	got := map[string]string{}
	for _, f := range meta.SourceTags() {
		if len(f.Values) > 0 {
			got[f.Name] = f.Values[0]
		}
	}
	for name, want := range map[string]string{"copyright": "RMI copyright", "artist": "Somebody", "comment": "hello"} {
		if got[name] != want {
			t.Errorf("tag %s = %q, want %q", name, got[name], want)
		}
	}
	if got["dls"] == "" {
		t.Error("no dls tag for an embedded collection")
	}
	r, err := midi.NewReplay[int32](mod, 8000)
	if err != nil {
		t.Fatal(err)
	}
	loud := false
	for _, v := range readAll(t, r, 1000)[0] {
		loud = loud || v != 0
	}
	if !loud {
		t.Error("RMI rendered only silence")
	}
}

func TestMetadataTrackNamesAndText(t *testing.T) {
	var trk []byte
	meta := func(typ byte, data string) {
		trk = append(trk, 0, 0xFF, typ, byte(len(data)))
		trk = append(trk, data...)
	}
	meta(0x03, "Conductor")
	meta(0x01, "first text")
	meta(0x01, "second text")
	trk = append(trk, 0, 0xFF, 0x2F, 0)
	mk := func(name string) []byte {
		t := append([]byte{0, 0xFF, 3, byte(len(name))}, name...)
		t = append(t, 0, 0xFF, 0x2F, 0)
		return append([]byte{'M', 'T', 'r', 'k', 0, 0, 0, byte(len(t))}, t...)
	}
	var b bytes.Buffer
	b.WriteString("MThd\x00\x00\x00\x06\x00\x01\x00\x02\x01\xE0MTrk")
	b.Write([]byte{0, 0, 0, byte(len(trk))})
	b.Write(trk)
	b.Write(mk("Lead"))
	m, err := midi.Load(&b)
	if err != nil {
		t.Fatal(err)
	}
	md := m.Metadata()
	if md.Title() != "Conductor" {
		t.Errorf("Title = %q", md.Title())
	}
	got := map[string][]string{}
	for _, f := range md.SourceTags() {
		got[f.Name] = f.Values
	}
	if len(got["track-name"]) != 2 || got["track-name"][1] != "Lead" {
		t.Errorf("track-name = %v", got["track-name"])
	}
	if len(got["text"]) != 2 || got["text"][0] != "first text" {
		t.Errorf("text = %v", got["text"])
	}
}
