package golden_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// recordTracks selects disc tracks by number.
func recordTracks(t *testing.T, r *record, in source) {
	t.Helper()
	for _, track := range []int{-1, 0, 1, 2, 3, 99} {
		key := fmt.Sprintf("track.%d", track)
		s, err := api.open(context.Background(), in, openOptions{track: &track})
		if err != nil {
			r.set(key+".open.error", api.errorClasses(err))
			continue
		}
		d := s.describe()
		recordDescription(r, key, d)
		recordMetadata(r, key+".metadata", s.metadata())
		p := drain(s)
		_ = s.close()
		recordPCM(r, key+".decode", p)
		recordSeeks(t, r, key+".seek", in, openOptions{track: &track}, d, p)
	}
}

// TestInputs covers decoder behavior that no stored fixture exercises.
func TestInputs(t *testing.T) {
	skipUnderRace(t)
	t.Run("unsupported", func(t *testing.T) {
		r := newRecord()
		noise := make([]byte, 70000)
		for i, plane := 0, signal(1, len(noise)/4)[0]; i < len(plane); i++ {
			binary.LittleEndian.PutUint32(noise[4*i:], uint32(plane[i]))
		}
		inputs := []struct {
			name string
			data []byte
		}{
			{"empty", nil},
			{"one-byte", []byte{0}},
			{"three-bytes", []byte("abc")},
			{"four-bytes", []byte("abcd")},
			{"text", bytes.Repeat([]byte("not audio\n"), 100)},
			{"zeros", make([]byte, 70000)},
			{"noise", noise},
			{"id3-only", leadingID3},
			{"id3-then-text", append(bytes.Clone(leadingID3), "not audio"...)},
			{"png", sampleMetadata().artwork[0].content},
		}
		// Bare signatures reach the format opener with nothing behind them.
		for _, signature := range []struct{ name, magic string }{
			{"flac", "fLaC"}, {"ogg", "OggS"}, {"wave", "RIFF\x04\x00\x00\x00WAVE"},
			{"aiff", "FORM\x00\x00\x00\x04AIFF"}, {"aifc", "FORM\x00\x00\x00\x04AIFC"},
			{"mp4", "\x00\x00\x00\x0cftypM4A "}, {"matroska", "\x1a\x45\xdf\xa3"},
			{"ape", "MAC \x96\x0f\x00\x00"}, {"dsf", "DSD "},
			{"dsdiff", "FRM8\x00\x00\x00\x00\x00\x00\x00\x04DSD "}, {"wavpack", "wvpk"},
			{"asf", "\x30\x26\xb2\x75\x8e\x66\xcf\x11\xa6\xd9\x00\xaa\x00\x62\xce\x6c"},
			{"adts", "\xff\xf1\x4c\x80"}, {"mp3", "\xff\xfb\x90\x00"},
			{"ac3", "\x0b\x77"}, {"truehd", "\x00\x00\x00\x00\xf8\x72\x6f\xba"},
			{"it", "IMPM"}, {"xm", "Extended Module: "},
		} {
			inputs = append(inputs, struct {
				name string
				data []byte
			}{"signature-" + signature.name, []byte(signature.magic)})
			padded := append([]byte(signature.magic), make([]byte, 4096)...)
			inputs = append(inputs, struct {
				name string
				data []byte
			}{"signature-" + signature.name + "-zeros", padded})
		}
		ctx := context.Background()
		for _, in := range inputs {
			r.set(in.name+".open", openOutcome(ctx, source{data: in.data}, openOptions{}))
			r.set(in.name+".forward", openOutcome(ctx, source{data: in.data, forwardOnly: true}, openOptions{}))
			codec, rate := api.inspect(source{data: in.data})
			meta, err := api.readMetadata(ctx, in.data)
			r.set(in.name+".inspect", fmt.Sprintf("codec=%q rate=%d metadata-error=%s tags=%d",
				codec, rate, api.errorClasses(err), len(meta.tags)))
		}
		check(t, "inputs/unsupported", r)
	})

	t.Run("options", func(t *testing.T) {
		r := newRecord()
		ctx := context.Background()
		in := source{data: readFixture(t, "testdata/mp3-left-44100.mp3")}
		for _, c := range []struct {
			name    string
			options openOptions
		}{
			{"nil-context", openOptions{nilContext: true}},
			{"rate-zero", openOptions{rate: new(0)}},
			{"rate-negative", openOptions{rate: new(-1)}},
			{"rate-native", openOptions{rate: new(44100)}},
			{"rate-1", openOptions{rate: new(1)}},
			{"rate-8000", openOptions{rate: new(8000)}},
			{"rate-192000", openOptions{rate: new(192000)}},
			{"track-negative", openOptions{track: new(-1)}},
			{"track-zero", openOptions{track: new(0)}},
			{"icy-zero", openOptions{icyInterval: new(0)}},
			{"icy-negative", openOptions{icyInterval: new(-1)}},
			{"packet-limit-negative", openOptions{packetLimit: new(-1)}},
			{"packet-limit-zero", openOptions{packetLimit: new(0)}},
		} {
			r.set(c.name, openOutcome(ctx, in, c.options))
		}
		// A very high rate is accepted. Only look at its first block.
		huge, err := api.open(ctx, in, openOptions{rate: new(1 << 30)})
		r.set("rate-huge.open", api.errorClasses(err))
		if err == nil {
			recordDescription(r, "rate-huge", huge.describe())
			r.set("rate-huge.read", readOnce(huge))
			_ = huge.close()
		}
		check(t, "inputs/options", r)
	})

	t.Run("icy", func(t *testing.T) {
		for _, path := range []string{"testdata/mp3-left-44100.mp3", "testdata/aac-48000.adts"} {
			r := newRecord()
			const interval = 700
			var wrapped []byte
			for i, rest := 0, readFixture(t, path); len(rest) != 0; i++ {
				n := min(interval, len(rest))
				wrapped = append(wrapped, rest[:n]...)
				rest = rest[n:]
				if n < interval {
					break
				}
				var text []byte
				if i%3 != 2 {
					text = fmt.Appendf(nil, "StreamTitle='Artist %d - Title %d';StreamUrl='';", i/3, i/3)
				}
				units := (len(text) + 15) / 16
				wrapped = append(wrapped, byte(units))
				wrapped = append(wrapped, text...)
				wrapped = append(wrapped, make([]byte, units*16-len(text))...)
			}
			for _, forward := range []bool{false, true} {
				prefix := "seekable"
				if forward {
					prefix = "forward"
				}
				s, err := api.open(context.Background(), source{data: wrapped, forwardOnly: forward},
					openOptions{icyInterval: new(interval), icyStation: "Golden station"})
				if err != nil {
					r.set(prefix+".open.error", api.errorClasses(err))
					continue
				}
				recordDescription(r, prefix, s.describe())
				recordMetadata(r, prefix+".metadata.open", s.metadata())
				recordPCM(r, prefix+".decode", drain(s))
				recordMetadata(r, prefix+".metadata.end", s.metadata())
				recordUpdates(r, prefix+".updates", s.updates())
				_ = s.close()
			}
			check(t, "inputs/icy-"+filepath.Base(path), r)
		}
	})

	// BIN/CUE is chosen by file name, so it needs real files.
	t.Run("cue", func(t *testing.T) {
		const framesPerSector = 588
		dir := t.TempDir()
		planes := signal(2, 30*framesPerSector)
		image := make([]byte, 0, len(planes[0])*4)
		for i := range planes[0] {
			for ch := range planes {
				image = binary.LittleEndian.AppendUint16(image, uint16(planes[ch][i]>>16))
			}
		}
		sheet := "TITLE \"Golden disc\"\nPERFORMER \"Golden performer\"\n" +
			"FILE \"disc.bin\" BINARY\n" +
			"  TRACK 01 AUDIO\n    TITLE \"One\"\n    INDEX 00 00:00:00\n    INDEX 01 00:00:02\n" +
			"  TRACK 02 AUDIO\n    TITLE \"Two\"\n    PERFORMER \"Second\"\n    INDEX 01 00:00:14\n"
		cue := filepath.Join(dir, "disc.cue")
		for name, data := range map[string][]byte{"disc.bin": image, "disc.cue": []byte(sheet)} {
			if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		r := newRecord()
		in := source{file: cue}
		r.set("open", openOutcome(context.Background(), in, openOptions{}))
		r.set("from-bytes", openOutcome(context.Background(), source{data: []byte(sheet)}, openOptions{}))
		recordTracks(t, r, in)
		check(t, "inputs/cue", r)
	})

	if !t.Failed() && !filtered() {
		checkStrayRecords(t, "inputs")
	}
}
